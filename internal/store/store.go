// Package store merges collector patches and the role map into the Snapshot.
// The signatures below are the contract with the collectors and the server.
package store

import (
	"fmt"
	"reflect"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/xphox2/orca-mission-control/internal/model"
)

const (
	// staleFactor: a source is stale when its last success is older than
	// this many of its intervals, or when it never succeeded.
	staleFactor = 3
	// finishedWindow: finished agents (done or failed) stay on the roster,
	// on the floor and — for failures — in the attention list this long
	// after they finish, and are then cleared.
	finishedWindow = 30 * time.Second
	// idleWindow: an idle or unknown agent stays this long after its last
	// event. It must be longer than idleAfter, or an agent that Orca stops
	// listing is gone before it can be reported.
	idleWindow = 30 * time.Minute
	// silentAfter: a working agent whose last step known to Orca (and latest
	// event) is older than this is stuck as silent.
	silentAfter = 10 * time.Minute
	// notStartedAfter: a live worker that has not been seen at work this long
	// after its job began is stuck as "not started". Until then it is
	// starting: a first turn can take minutes to show.
	notStartedAfter = 10 * time.Minute
	// eventsOnlyAfter: an agent that Orca does not list is taken to be at
	// work this long after its last event, and is idle from then on. The
	// longest silence of a lead agent at work that was measured is nine minutes.
	eventsOnlyAfter = 30 * time.Minute
	// noNewsAfter: a worker that no other rule finds, because Orca says nothing
	// about its terminal or never anything new, is stuck after this long. It may
	// be at work all the same, so the limit is long.
	noNewsAfter = time.Hour
	// idleAfter: a live worker that was at work, whose task is not over and
	// whose agent Orca reports as idle (its turn has ended) for longer than
	// this is stuck as "stopped without reporting".
	idleAfter = 2 * time.Minute
	// lockWindow: an editor lock held longer than this needs attention.
	lockWindow = 30 * time.Minute
	// commandletLockWindow: a commandlet lock held longer than this needs
	// attention. Headless runs may legitimately go quiet while they bake,
	// so the limit is three times the editor's.
	commandletLockWindow = 90 * time.Minute
	// outputKeep: agent.output lines keep their last this many characters.
	outputKeep = 200
	// reviewKeep: the pipeline shows this many newest review texts.
	reviewKeep = 10
	// maxRetainedEvents is how many events the store keeps in memory. The
	// feed shows the newest model.FeedLimit (300) of them; the reviews, the
	// build line and the unanswered questions are kept in their own small
	// structures, so a longer window would only grow the heap.
	maxRetainedEvents = 2000
	// maxSeenIDs bounds the set of event keys the store remembers to reject a
	// re-delivered log. It is far above what a working day produces, so the
	// bound is not reached in practice; when it is, the oldest keys are
	// forgotten first.
	maxSeenIDs = 100000
	// maxCleared bounds the agents the store remembers after they left the
	// snapshot, so follow-up work finds their role and title again.
	maxCleared = 10000
	// maxDropped bounds the unfinished workers that stay on screen after Orca
	// has dropped them. Nothing more is ever heard of such a worker, so without
	// a bound each one would stay for the life of the server.
	maxDropped = 100
	// orcaDonePrefix starts the ID of a completion line the store wrote
	// itself because only Orca reported the end of the job.
	orcaDonePrefix = "orca-done-"
	// dispatchPrefix starts the ID of every Orca worker. Other agents, such
	// as the lead's own session, are never in Orca's worker list.
	dispatchPrefix = "ctx_"
	// activityRef marks the attention line about the terminal activity;
	// scripts/mc-stuck.sh looks for it.
	activityRef = "orca-activity"
	// countWindow is the span of the "finished in the last hour" counter.
	countWindow = time.Hour
	// maxFinished bounds the finished jobs remembered for that counter. It is
	// far above what an hour produces.
	maxFinished = 10000
	// maxScopes bounds the scopes of the Orca listings the store remembers. Each
	// run is one, and a server that runs for long sees many.
	maxScopes = 100
	// maxQuestions bounds the unanswered questions the store keeps.
	maxQuestions = 500
	// defaultInterval is the interval a source gets when the caller does not
	// say how often it runs. A zero interval would make every source stale
	// from its first success onwards, because a source is stale when its
	// last success is older than three intervals.
	defaultInterval = 10 * time.Second
)

// idSet is a set of strings with a bounded size: the oldest entries are
// forgotten first, so the memory it uses cannot grow without limit.
type idSet struct {
	ids   map[string]struct{}
	order []string
	limit int
}

func newIDSet(limit int) *idSet {
	return &idSet{ids: map[string]struct{}{}, limit: limit}
}

// has reports whether id is in the set.
func (s *idSet) has(id string) bool {
	_, ok := s.ids[id]
	return ok
}

// remove forgets id, if it is in the set.
func (s *idSet) remove(id string) {
	if _, ok := s.ids[id]; !ok {
		return
	}
	delete(s.ids, id)
	for i, v := range s.order {
		if v == id {
			s.order = append(s.order[:i], s.order[i+1:]...)
			break
		}
	}
}

// add puts id in the set and forgets the oldest entry when the set is full.
func (s *idSet) add(id string) {
	if _, ok := s.ids[id]; ok {
		return
	}
	s.ids[id] = struct{}{}
	s.order = append(s.order, id)
	for len(s.order) > s.limit {
		delete(s.ids, s.order[0])
		s.order = s.order[1:]
	}
}

// len is the number of entries in the set.
func (s *idSet) len() int { return len(s.ids) }

// clearedAgent is an agent that left the snapshot, with everything needed to
// put it back when it gets follow-up work.
type clearedAgent struct {
	agent   *model.Agent
	memo    *orcaMemo // what Orca last said; nil when Orca never listed it
	stateAt time.Time
	seenAt  time.Time
}

// clearedSet holds the agents that left the snapshot, by ID. Its size is
// bounded: the ones that left first are forgotten first.
type clearedSet struct {
	agents map[string]*clearedAgent
	order  []string
	limit  int
}

// add remembers an agent. One that is there already moves to the end: a second
// entry in order would later push out the live one.
func (c *clearedSet) add(id string, ca *clearedAgent) {
	if _, ok := c.agents[id]; ok {
		c.remove(id)
	}
	c.agents[id] = ca
	c.order = append(c.order, id)
	for len(c.order) > c.limit {
		delete(c.agents, c.order[0])
		c.order = c.order[1:]
	}
}

func (c *clearedSet) remove(id string) {
	delete(c.agents, id)
	for i, v := range c.order {
		if v == id {
			c.order = append(c.order[:i], c.order[i+1:]...)
			return
		}
	}
}

// finishedJob is one job that ended, for the counter of the last hour. The feed
// cannot serve for that: a snapshot carries only its newest lines.
type finishedJob struct {
	id       string // the agent
	state    string // done or failed
	at       time.Time
	reopened bool // the agent has begun another job since
}

// sourceState is what Apply remembers about one collector.
type sourceState struct {
	lastOK   time.Time
	lastErr  string
	note     string // what the source leaves out; empty when nothing
	interval time.Duration
	stale    bool // staleness as last computed, for change detection
	seen     bool // at least one Apply has happened for this source
}

// orcaMemo is what Orca last said about one agent. Orca's worker-list rows
// carry no timestamp of their own, so the moment the store first saw the
// current verdict stands in for it: an event newer than that moment wins over
// the verdict, an older one does not. Per-terminal activity and agent state
// come from `orca worktree ps --agent-wait --json`.
type orcaMemo struct {
	verdict              string    // orcaState of the newest row that had one; empty again when a new job begins
	oldVerdict           string    // how the job before ended, until a row shows the new one unfinished
	since                time.Time // when the verdict, or the worker's exit, was first seen
	exited               bool      // the newest row said the worker's terminal is gone
	exitOnly             bool      // the verdict rests on that alone: Orca's state did not say that the task was over
	settled              bool      // the agent's state came from Orca, not from an event
	needsAttention       bool      // Orca's Attention contains input or approval
	attentionSince       time.Time // when Orca first reported needsAttention
	jobSince             time.Time // when Orca showed the current job begin; zero when it was there before
	activityRead         time.Time // when the terminal activity below was last read; zero when never
	activityOld          bool      // the newest listing came without it, or could not be read
	terminal             string    // the terminal the worker runs in
	terminalSeen         bool      // that terminal was in the activity listing before
	terminalGone         time.Time // when an activity listing first lacked it; zero while it is there
	terminalMissed       time.Time // the newest listing that lacked it; zero while it is there
	workedAt             time.Time // when the agent was last seen in a turn of this job
	turnSince            time.Time // when the turn it was last seen in began
	oldTurn              time.Time // the turn an earlier job on this terminal was last seen in
	oldEnd               time.Time // when that turn ended; zero when not known yet
	lastActivity         time.Time // the agent's last step, from `orca worktree ps`
	agentState           string    // normalized Orca agent state ("working", "idle", ...)
	idleSince            time.Time // when Orca reports the agent became idle
	waitingForPermission bool      // Orca reports the agent is at a permission prompt
	permissionSince      time.Time // when Orca first reported waitingForPermission
	missedFirst          time.Time // the first of the complete listings in a row that lacked the worker; zero while listed
	missedLast           time.Time // the newest of them
	missingSince         time.Time // missedFirst, once a second listing has confirmed it
	scope                string    // scopeKey of the newest listing that had the worker; empty when none had
	heard                time.Time // when a row last said something new about the terminal, or was the first
}

// take merges what a row says about the worker's terminal and its open needs,
// and reports whether anything changed. A row whose activity was not read
// changes none of it: "not known" is not "nothing there".
func (m *orcaMemo) take(row model.OrcaWorker, now time.Time) bool {
	was := *m
	m.missingSince, m.missedFirst, m.missedLast = time.Time{}, time.Time{}, time.Time{}
	if needs := orcaNeedsAttention(row.Attention); needs != m.needsAttention {
		m.needsAttention, m.attentionSince = needs, time.Time{}
		if needs {
			m.attentionSince = now
		}
	}
	m.activityOld = !row.ActivityRead
	if row.ActivityRead {
		m.activityRead = now
		m.lastActivity = row.LastActivity
		state := normalizeOrcaAgentState(row.AgentState)
		if row.TerminalListed {
			m.terminalSeen, m.terminalGone, m.terminalMissed = true, time.Time{}, time.Time{}
		} else {
			if m.terminalGone.IsZero() {
				m.terminalGone = now
			}
			m.terminalMissed = now
		}
		switch {
		case state != "idle":
			m.idleSince = time.Time{}
			if state != "" {
				m.workedAt = now
				if !isFinished(orcaState(row)) && !m.stillOver(row) { // else it may be the next job's turn
					m.turnSince = row.AgentStateSince
				}
			}
		case !row.AgentStateSince.IsZero():
			m.idleSince = row.AgentStateSince
			if !m.oldTurn.IsZero() && m.oldEnd.IsZero() && (m.turnSince.IsZero() || m.turnSince.Equal(m.oldTurn)) {
				// What ended is the turn of the job before, not one of this job.
				m.oldEnd, m.workedAt = m.idleSince, time.Time{}
			}
			if row.TurnSeen && m.idleSince.After(m.workedAt) && m.idleSince.After(m.oldEnd) {
				m.workedAt = m.idleSince // the turn ended then
			}
		case m.agentState != "idle" || m.idleSince.IsZero():
			m.idleSince = now
		}
		m.agentState = state
		if row.WaitingForPermission != m.waitingForPermission {
			m.waitingForPermission, m.permissionSince = row.WaitingForPermission, time.Time{}
			if row.WaitingForPermission {
				m.permissionSince = now
			}
		}
	}
	// When it was read, that it is still at work, and that one listing had
	// lacked it, is no news by itself.
	was.activityRead, was.workedAt, was.terminalMissed = m.activityRead, m.workedAt, m.terminalMissed
	was.missedFirst, was.missedLast = m.missedFirst, m.missedLast
	changed := was != *m
	was.activityOld = m.activityOld // whether it could be read says nothing about the worker
	if was != *m || m.heard.IsZero() {
		m.heard = now
	}
	return changed
}

// stillOver reports whether the worker's task was over and a row does not say
// otherwise because it has no state. Whether the terminal is there tells nothing
// about the task: that of a finished worker stays open until it is released.
func (m *orcaMemo) stillOver(row model.OrcaWorker) bool {
	return row.State == "" && isFinished(m.verdict)
}

// reopenedBy reports whether a row shows that a worker whose task was over has a
// new job. Only a row that says that the task is not over does. When only the exit
// had said that it was over, the row must also say that the worker is live: that
// Orca cannot tell any more is no new job.
func (m *orcaMemo) reopenedBy(row model.OrcaWorker) bool {
	verdict := orcaState(row)
	return isFinished(m.verdict) && !isFinished(verdict) && !m.stillOver(row) && (verdict != "" || !m.exitOnly)
}

// nextJob begins a new job: the turn that prev was last seen in belongs to the
// job before, however late it ends, and is no sign of work on this one.
func (m *orcaMemo) nextJob(prev orcaMemo) {
	m.workedAt, m.turnSince = time.Time{}, time.Time{}
	m.oldTurn, m.oldEnd = prev.turnSince, time.Time{}
	if !m.oldTurn.IsZero() {
		m.oldEnd = prev.idleSince
	}
}

// Store holds everything the collectors have reported.
type Store struct {
	mu           sync.Mutex
	project      model.ProjectInfo
	departments  []model.Department
	sourceOrder  []string
	sources      map[string]*sourceState
	events       []model.Event // log order, oldest first; trimmed to maxRetainedEvents
	seen         *idSet        // keys of the events already applied
	questions    []model.Event // unanswered questions, oldest first
	answered     *idSet        // IDs of questions that were answered
	reviews      []string      // the newest review texts, newest first
	build        model.Event   // the newest build event
	haveBuild    bool          // whether a build event was seen at all
	agentOrder   []string
	agents       map[string]*model.Agent
	seenAt       map[string]time.Time    // when the store first saw an agent
	cleared      *clearedSet             // agents that left the snapshot
	orca         map[string]*orcaMemo    // what Orca last said about an agent
	stateAt      map[string]time.Time    // time of the newest event that set an agent's state
	listed       *idSet                  // the scopes (scopeKey) of the complete Orca listings, see applyOrca
	listedAt     time.Time               // when Orca last listed workers, if only in part
	born         time.Time               // the first Apply: what happened before is history
	activityOK   time.Time               // the last time the terminal activity was read, or first asked for
	activityErr  string                  // why it could not be read; empty when it was
	finished     []*finishedJob          // the jobs that ended lately, oldest first
	lastJob      map[string]*finishedJob // the newest of them, by agent
	spend        map[string]*model.SpendRow
	computeMode  string
	computeModel string
	tracker      model.TrackerView
	pipeline     model.PipelineView
	lock         *model.EditorLock
	// commandletLock is the holder of the commandlet lock; it stays nil
	// until the first Locks patch arrives.
	commandletLock *model.EditorLock
	// locksSeen says a Locks patch has been applied at least once. From
	// then on the lock files are the source and the editor.lock /
	// editor.free events no longer change the locks; until then the old
	// behaviour stays, so the demo data keeps working.
	locksSeen bool
}

// New creates a store with the roster from roles.json.
func New(departments []model.Department) *Store {
	s := &Store{
		sources:  map[string]*sourceState{},
		seen:     newIDSet(maxSeenIDs),
		answered: newIDSet(maxSeenIDs),
		agents:   map[string]*model.Agent{},
		seenAt:   map[string]time.Time{},
		cleared:  &clearedSet{agents: map[string]*clearedAgent{}, limit: maxCleared},
		orca:     map[string]*orcaMemo{},
		listed:   newIDSet(maxScopes),
		stateAt:  map[string]time.Time{},
		lastJob:  map[string]*finishedJob{},
		spend:    map[string]*model.SpendRow{},
	}
	for _, d := range departments {
		nd := model.Department{ID: d.ID, Name: d.Name}
		for _, r := range d.Roles {
			nd.Roles = append(nd.Roles, r) // AgentIDs are filled per snapshot
		}
		s.departments = append(s.departments, nd)
	}
	return s
}

// SetProject configures the project metadata carried in every Snapshot.
func (s *Store) SetProject(info model.ProjectInfo) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.project = info
}

// isLocalComputeModel reports whether modelName counts toward the local compute
// rack's slots and context budget. Projects may configure custom prefixes in
// ProjectInfo.ComputeModelPrefixes; when unset, common local prefixes apply.
// web/app.js has the same rule (isLocalModel): letter case does not matter, and
// a harness name before the provider is left out.
func (s *Store) isLocalComputeModel(modelName string) bool {
	modelName = strings.TrimPrefix(strings.ToLower(strings.TrimSpace(modelName)), "opencode/")
	if modelName == "" {
		return false
	}
	prefixes := s.project.ComputeModelPrefixes
	if len(prefixes) == 0 {
		prefixes = []string{"local/", "ollama/", "vllm/"}
	}
	for _, p := range prefixes {
		if p != "" && strings.HasPrefix(modelName, strings.ToLower(p)) {
			return true
		}
	}
	return false
}

// Apply merges one collector result. err is the collector's error, or nil;
// interval is that collector's interval, used to decide staleness. Apply
// reports whether the visible snapshot changed.
func (s *Store) Apply(p model.Patch, err error, interval time.Duration, now time.Time) (changed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()

	if s.born.IsZero() {
		s.born = now
	}
	if p.Source != "" {
		if s.recordSource(p.Source, err, interval, now) {
			changed = true
		}
	}
	if len(p.Events) > 0 {
		for _, ev := range p.Events {
			if s.applyEvent(ev) {
				changed = true
			}
		}
	}
	if p.Orca != nil {
		// With an error the listing is cut short, so a missing row says nothing.
		if s.applyOrca(p, err == nil, now) {
			changed = true
		}
		activityErr := p.OrcaActivityError
		if activityErr == "" {
			activityErr = s.unreadWorkers(p.Orca)
		}
		if s.activityErr != activityErr {
			s.activityErr = activityErr
			changed = true
		}
		if s.activityErr == "" || s.activityOK.IsZero() {
			s.activityOK = now
		}
	}
	if p.Source == "orca" {
		if (err != nil || !p.OrcaAll) && s.noteUnheard(p.Orca, now) {
			changed = true
		}
		// A listing that failed or was cut short does not show that the
		// restriction is over, but the pages it did read can show one. When none
		// was read, nothing is known of what the list covers.
		note, st := scopeNote(p), s.sources[p.Source]
		if p.Orca != nil && (err == nil || note != "") && st.note != note {
			st.note = note
			changed = true
		}
	}
	if p.Compute != nil {
		if p.Compute.Mode != s.computeMode || p.Compute.Model != s.computeModel {
			s.computeMode, s.computeModel = p.Compute.Mode, p.Compute.Model
			changed = true
		}
	}
	if p.Tracker != nil {
		view := *p.Tracker
		view.Phases = withLists(view.Phases)
		if !reflect.DeepEqual(view, s.tracker) {
			s.tracker = view
			changed = true
		}
	}
	if p.Pipeline != nil && !reflect.DeepEqual(*p.Pipeline, s.pipeline) {
		s.pipeline = *p.Pipeline
		changed = true
	}
	if p.Locks != nil {
		if s.applyLocks(p.Locks) {
			changed = true
		}
	}
	return changed
}

// recordSource updates one source's status and reports whether the visible
// status (last success, error, staleness) changed.
//
// The last-success time moves on every successful run, but that is an age
// and not a change: the browser shows it as "3s ago" and the server
// republishes the snapshot every few seconds anyway. Only what
// the browser reads as content counts — the error, the stale marker, and the
// first run of a source.
func (s *Store) recordSource(name string, err error, interval time.Duration, now time.Time) bool {
	st := s.sources[name]
	if st == nil {
		st = &sourceState{}
		s.sources[name] = st
		s.sourceOrder = append(s.sourceOrder, name)
	}
	before := *st
	first := !st.seen
	if err == nil {
		st.lastOK = now
		st.lastErr = ""
	} else {
		st.lastErr = err.Error()
	}
	if interval <= 0 {
		interval = defaultInterval
	}
	st.interval = interval
	st.stale = st.lastOK.IsZero() || now.Sub(st.lastOK) >= staleFactor*st.interval
	st.seen = true
	return first || st.lastErr != before.lastErr || st.stale != before.stale
}

// applyEvent merges one event and reports whether anything visible changed.
// Events already applied are ignored: the events collector re-delivers the
// whole log when the log file was replaced or truncated, and a re-delivered
// event must not double the feed, the spend or the agent state.
func (s *Store) applyEvent(ev model.Event) bool {
	key := eventKey(ev)
	if key != "" {
		if s.seen.has(key) {
			return false
		}
		s.seen.add(key)
	}
	// agent.output lines are not kept: the feed never shows them and the
	// agent's last output line is copied onto the agent itself below. Keeping
	// them would push every interesting event out of the window.
	if ev.Type != model.EvAgentOutput {
		if ev.Type == model.EvAgentDone && ev.Agent != nil {
			// The agent's own report replaces the line the store wrote for it.
			s.removeOrcaDone(ev.Agent.ID)
		}
		s.addEvent(ev)
	}

	switch ev.Type {
	case model.EvQuestion:
		// A question whose ID was already answered is not asked again; a
		// question without an ID can never be answered and stays asked.
		if !s.answered.has(ev.ID) {
			s.addQuestion(ev)
		}
	case model.EvAnswered:
		if ev.Ref != "" {
			s.answered.add(ev.Ref)
			s.removeQuestion(ev.Ref)
		}
	case model.EvReview:
		s.reviews = append([]string{ev.Text}, s.reviews...)
		if len(s.reviews) > reviewKeep {
			s.reviews = s.reviews[:reviewKeep]
		}
	case model.EvBuild:
		s.build, s.haveBuild = ev, true
	case model.EvEditorFree:
		if !s.locksSeen {
			s.lock = nil
		}
	case model.EvEditorLock:
		if !s.locksSeen {
			var agent model.AgentRef
			if ev.Agent != nil {
				agent = *ev.Agent
			}
			s.lock = &model.EditorLock{AgentID: agent.ID, Item: agent.Item, Since: ev.Time, Text: ev.Text}
		}
	}
	if ev.Agent != nil && ev.Agent.ID != "" {
		s.touchAgent(ev)
	}
	return true
}

// addEvent appends an event to the feed's window. Only the newest are kept:
// the memory of a long-running server must not grow without limit.
func (s *Store) addEvent(ev model.Event) {
	s.events = append(s.events, ev)
	if len(s.events) > maxRetainedEvents {
		s.events = append(s.events[:0], s.events[len(s.events)-maxRetainedEvents:]...)
	}
}

// noteOrcaDone writes the completion line of a job whose end only Orca
// reported. Most workers never post agent.done, and without this line a
// failure would leave no trace once the agent clears from the screen.
func (s *Store) noteOrcaDone(a *model.Agent, now time.Time) {
	level, text := model.LevelPass, "finished"
	if a.State == model.StateFailed {
		level, text = model.LevelFail, "failed"
	}
	if a.Title != "" {
		text = a.Title + ": " + text
	}
	if a.OrcaState != "" {
		text += " (Orca: " + a.OrcaState + ")"
	}
	s.addEvent(model.Event{
		// One agent can finish several jobs, and the ID names one line.
		ID: orcaDonePrefix + a.ID + "-" + strconv.FormatInt(now.UnixMilli(), 10), Time: now, Type: model.EvAgentDone, State: a.State, Level: level, Text: text,
		Agent: &model.AgentRef{ID: a.ID, Role: a.Role, Model: a.Model, Item: a.Item, Title: a.Title},
	})
}

// noteFinished counts a job that ended. An agent often reports its end twice,
// and Orca reports it as well: until the agent begins another job that is one
// job, and the newest report says how it ended.
func (s *Store) noteFinished(id, state string, at time.Time) {
	if j := s.lastJob[id]; j != nil && !j.reopened {
		j.state = state
		return
	}
	j := &finishedJob{id: id, state: state, at: at}
	s.lastJob[id] = j
	s.finished = append(s.finished, j)
	if len(s.finished) > maxFinished {
		s.dropFinished(s.finished[0])
		s.finished = s.finished[1:]
	}
}

// noteJobBegun says that an agent is at work again, so its next end is another
// job. A report from before the end it already had is a late one.
func (s *Store) noteJobBegun(id string, at time.Time) {
	if j := s.lastJob[id]; j != nil && at.After(j.at) {
		j.reopened = true
	}
}

func (s *Store) dropFinished(j *finishedJob) {
	if s.lastJob[j.id] == j {
		delete(s.lastJob, j.id)
	}
}

// countFinished counts the jobs that ended within countWindow and forgets the
// older ones.
func (s *Store) countFinished(now time.Time) (n model.FinishedCount) {
	kept := s.finished[:0]
	for _, j := range s.finished {
		if now.Sub(j.at) > countWindow {
			s.dropFinished(j)
			continue
		}
		kept = append(kept, j)
		if j.state == model.StateFailed {
			n.Failed++
		} else {
			n.Done++
		}
	}
	clear(s.finished[len(kept):])
	s.finished = kept
	return n
}

// removeOrcaDone takes back the newest line noteOrcaDone wrote for an agent,
// unless the agent has started again since.
func (s *Store) removeOrcaDone(id string) {
	memo := s.orca[id]
	if c := s.cleared.agents[id]; memo == nil && c != nil {
		memo = c.memo
	}
	for i := len(s.events) - 1; i >= 0; i-- {
		ev := &s.events[i]
		if ev.Agent == nil || ev.Agent.ID != id {
			continue
		}
		if ev.Type == model.EvAgentStart {
			return
		}
		if strings.HasPrefix(ev.ID, orcaDonePrefix) {
			if memo != nil && memo.jobSince.After(ev.Time) {
				return // the line of an earlier job
			}
			s.events = append(s.events[:i], s.events[i+1:]...)
			return
		}
	}
}

// applyLocks merges a locks patch and reports whether the locks would look
// different to the browser. The lock files are the source: from the first
// Locks patch on, the events no longer set or clear the locks (they still
// appear in the feed).
//
// Only what the browser reads as content counts — holder, item, text and
// since, plus whether a lock appeared or went away. A refresh of
// Heartbeat or Expires alone is not a change: it would republish every two
// seconds for nothing, and the periodic publish keeps the times fresh.
func (s *Store) applyLocks(locks *model.LocksView) bool {
	s.locksSeen = true
	changed := !locksContentEqual(s.lock, locks.Editor) ||
		!locksContentEqual(s.commandletLock, locks.Commandlet)
	// Stored on every patch, changed or not: the periodic publish can only
	// keep the heartbeat and the expiry fresh when the store has them.
	s.lock = copyLock(locks.Editor)
	s.commandletLock = copyLock(locks.Commandlet)
	return changed
}

// copyLock hands out a copy, so the store never aliases the patch.
func copyLock(l *model.EditorLock) *model.EditorLock {
	if l == nil {
		return nil
	}
	c := *l
	return &c
}

// locksContentEqual compares two locks by what the browser shows: holder,
// item, text and since. Heartbeat and Expires are ages the periodic publish
// refreshes; they are not content.
func locksContentEqual(a, b *model.EditorLock) bool {
	if (a == nil) != (b == nil) {
		return false
	}
	if a == nil {
		return true
	}
	return a.AgentID == b.AgentID && a.Item == b.Item && a.Text == b.Text && a.Since.Equal(b.Since)
}

// eventKey is the key an event is remembered by. It is the event ID when the
// event has one; a line written by hand may not, and such a line must not be
// applied twice when the log is delivered again, so its content is the key.
func eventKey(ev model.Event) string {
	if ev.ID != "" {
		return ev.ID
	}
	agent := ""
	if ev.Agent != nil {
		agent = ev.Agent.ID + "|" + ev.Agent.Role + "|" + ev.Agent.Model + "|" + ev.Agent.Item + "|" + ev.Agent.Title
	}
	return ev.Type + "|" + ev.Time.UTC().Format(time.RFC3339Nano) + "|" + ev.State + "|" +
		ev.Level + "|" + ev.Text + "|" + ev.Ref + "|" + strconv.Itoa(ev.Tokens) + "|" + agent
}

// addQuestion remembers an unanswered question. The list is bounded: a
// question nobody answers for ever must not grow the store.
func (s *Store) addQuestion(ev model.Event) {
	s.questions = append(s.questions, ev)
	if len(s.questions) > maxQuestions {
		s.questions = append(s.questions[:0], s.questions[len(s.questions)-maxQuestions:]...)
	}
}

// removeQuestion forgets a question that was answered.
func (s *Store) removeQuestion(id string) {
	for i := range s.questions {
		if s.questions[i].ID == id {
			s.questions = append(s.questions[:i], s.questions[i+1:]...)
			return
		}
	}
}

// touchAgent merges an event's effect on its agent.
func (s *Store) touchAgent(ev model.Event) {
	ref := ev.Agent
	a := s.agents[ref.ID]
	left := false // the agent left the snapshot and this event does not bring it back
	if c := s.cleared.agents[ref.ID]; a == nil && c != nil {
		a = c.agent
		if left = !revives(ev, a.State); !left {
			s.restore(ref.ID)
		}
	}
	if a == nil {
		a = &model.Agent{ID: ref.ID, Role: ref.Role, Model: ref.Model, Item: ref.Item, Title: ref.Title}
		switch ev.Type {
		case model.EvAgentStart:
			a.State = model.StateWorking
		case model.EvAgentState, model.EvAgentDone:
			a.State = ev.State
		}
		s.agents[ref.ID] = a
		s.agentOrder = append(s.agentOrder, ref.ID)
		if a.Model != "" {
			s.spendRow(a.Model).Sessions++
		}
	} else {
		// Later knowledge wins; keep what is already known otherwise.
		if ref.Role != "" {
			a.Role = ref.Role
		}
		if ref.Model != "" && ref.Model != a.Model {
			// The agent moved to another model: the session and its tokens
			// move with it.
			if a.Model != "" {
				s.spendRow(a.Model).Sessions--
				s.spendRow(a.Model).Tokens -= a.Tokens
			}
			a.Model = ref.Model
			s.spendRow(a.Model).Sessions++
			s.spendRow(a.Model).Tokens += a.Tokens
		}
		if ref.Item != "" {
			a.Item = ref.Item
		}
		if ref.Title != "" {
			a.Title = ref.Title
		}
	}
	switch ev.Type {
	case model.EvAgentStart:
		s.setEventState(a, model.StateWorking, ev.Time)
		a.Started = ev.Time
	case model.EvAgentState, model.EvAgentDone:
		if ev.State != "" && !left {
			s.setEventState(a, ev.State, ev.Time)
		}
	case model.EvAgentOutput:
		a.LastOutput = tail(ev.Text, outputKeep)
	case model.EvSpend:
		a.Tokens += ev.Tokens
		if a.Model != "" {
			s.spendRow(a.Model).Tokens += ev.Tokens
		}
	}
	if left {
		return
	}
	if ev.Time.After(a.Updated) {
		a.Updated = ev.Time
	}
	s.noteSeen(ref.ID, ev.Time)
}

// revives reports whether an event puts an agent that left the snapshot in
// state was back on the screen: it got new work, or the job ended differently
// than was known. A late token count or a second report of the same end does
// not show a finished job again.
func revives(ev model.Event, was string) bool {
	switch ev.Type {
	case model.EvAgentStart:
		return true
	case model.EvAgentState, model.EvAgentDone:
		return ev.State != "" && (!isFinished(ev.State) || ev.State != was)
	}
	return false
}

// restore puts an agent that left the snapshot back, as it was.
func (s *Store) restore(id string) {
	c := s.cleared.agents[id]
	s.agents[id] = c.agent
	s.agentOrder = append(s.agentOrder, id)
	if !c.seenAt.IsZero() { // noteSeen fills in only what is not there
		s.seenAt[id] = c.seenAt
	}
	if c.memo != nil {
		s.orca[id] = c.memo
	}
	if !c.stateAt.IsZero() {
		s.stateAt[id] = c.stateAt
	}
	s.cleared.remove(id)
}

// setEventState applies the state an event reports. An event from before the
// moment Orca said the task was over cannot make the agent unfinished again:
// a server that starts while Orca's list arrives first would otherwise show
// every finished worker at its desk while the event log is replayed. A newer one
// begins a new job, whose clock starts at the event; only that the worker is idle
// is no job.
func (s *Store) setEventState(a *model.Agent, state string, at time.Time) {
	switch {
	case isFinished(state):
		s.noteFinished(a.ID, state, at)
	case state != model.StateIdle:
		s.noteJobBegun(a.ID, at)
	}
	if at.After(s.stateAt[a.ID]) {
		s.stateAt[a.ID] = at
	}
	if memo := s.orca[a.ID]; memo != nil {
		if isFinished(memo.verdict) && !isFinished(state) {
			if at.Before(memo.since) || state == model.StateIdle {
				return
			}
			memo.nextJob(*memo)
			memo.verdict, memo.oldVerdict, memo.jobSince = "", memo.verdict, at
		}
		memo.settled = false
	}
	a.State = state
}

// spendRow returns the spend row of a model, creating it when it is new.
func (s *Store) spendRow(name string) *model.SpendRow {
	row := s.spend[name]
	if row == nil {
		row = &model.SpendRow{Model: name}
		s.spend[name] = row
	}
	return row
}

// noteSeen remembers when the store first saw an agent, so an agent that
// never sends an event of its own still ages.
func (s *Store) noteSeen(id string, at time.Time) {
	if _, ok := s.seenAt[id]; ok {
		return
	}
	if at.IsZero() {
		at = time.Now().UTC()
	}
	s.seenAt[id] = at
}

// applyOrca merges the current Orca worker list into agents and reports
// whether anything visible changed. complete says that the list was read to
// its end.
func (s *Store) applyOrca(p model.Patch, complete bool, now time.Time) bool {
	changed := false
	s.listedAt = now
	// What a listing says first about a worker is news only if one that covered
	// as much came before; else it may have been so for long.
	covered := s.listed.has(scopeAll) || s.listed.has(scopeKey(p))
	listed := make(map[string]bool, len(p.Orca))
	for _, row := range p.Orca {
		listed[row.DispatchID] = true
		if c := s.cleared.agents[row.DispatchID]; c != nil {
			// A stale row must not bring back an agent that left the
			// snapshot; follow-up work does.
			if !c.reopenedBy(row) {
				continue
			}
			s.restore(row.DispatchID)
			changed = true
		}
		actual := orcaNamedModel(row.Agent)
		a := s.agents[row.DispatchID]
		if a == nil {
			// An Orca worker with no matching agent is shown as an agent
			// with an empty role.
			//
			// Its update time stays unknown: the worker list says nothing
			// about when a worker ran, and claiming "now" would make every
			// old failed worker look like a fresh failure in the attention
			// list. An event about the agent fills the time in. A worker that
			// ended since the last listing did so just now.
			a = &model.Agent{
				ID:          row.DispatchID,
				ActualModel: actual,
				Title:       row.Title,
				OrcaState:   row.State,
				Liveness:    row.Liveness,
				State:       orcaState(row),
			}
			s.agents[a.ID] = a
			s.agentOrder = append(s.agentOrder, a.ID)
			memo := &orcaMemo{
				verdict:  a.State,
				since:    now,
				exited:   row.Liveness == "exited",
				exitOnly: exitOnly(row),
				settled:  true,
			}
			if covered {
				// It was not in the listing before, so all of this is news.
				memo.jobSince = now
				if isFinished(a.State) {
					a.Updated = now
					s.noteFinished(a.ID, a.State, now)
					s.noteOrcaDone(a, now)
				}
			}
			s.noteJob(memo, row)
			memo.take(row, now)
			memo.scope = scopeKey(p)
			s.orca[a.ID] = memo
			s.noteSeen(a.ID, now)
			changed = true
			continue
		}
		if a.OrcaState != row.State || a.Liveness != row.Liveness {
			a.OrcaState, a.Liveness = row.State, row.Liveness
			changed = true
		}
		if actual != "" && a.ActualModel != actual {
			a.ActualModel = actual
			changed = true
		}
		if a.Title == "" && row.Title != "" {
			a.Title = row.Title
			changed = true
		}
		memo := s.orca[a.ID]
		if memo == nil {
			memo = &orcaMemo{}
			s.orca[a.ID] = memo
		}
		s.noteJob(memo, row)
		news := covered || memo.scope != ""
		memo.scope = scopeKey(p)
		if memo.take(row, now) {
			changed = true
		}
		if s.settle(a, row, news, now) {
			changed = true
		}
	}
	if complete {
		// One listing of every run covers all later ones: nothing to add then.
		// Else the scope becomes the newest, so one in use is not forgotten.
		if !s.listed.has(scopeAll) {
			s.listed.remove(scopeKey(p))
			s.listed.add(scopeKey(p))
		}
		if s.noteMissing(listed, p.OrcaAll, scopeKey(p), now) {
			changed = true
		}
	}
	return changed
}

// unreadWorkers says that the activity of unfinished workers is not known
// although the activity listing was read: it was cut short, or it came from the
// run before, and lacks their terminals. It is empty when there is none.
func (s *Store) unreadWorkers(rows []model.OrcaWorker) string {
	n := 0
	for _, row := range rows {
		if row.Terminal != "" && !row.ActivityRead && !isFinished(orcaState(row)) && !(row.State == "" && s.isOver(row.DispatchID)) {
			n++
		}
	}
	if n == 0 {
		return ""
	}
	return fmt.Sprintf("Orca's activity listing was cut short or late and lacks %d unfinished worker(s)", n)
}

// isOver reports whether an agent has finished, on screen or cleared.
func (s *Store) isOver(id string) bool {
	a := s.agents[id]
	if c := s.cleared.agents[id]; a == nil && c != nil {
		a = c.agent
	}
	return a != nil && isFinished(a.State)
}

// noteUnheard marks what is known of the workers that a failed, cut or narrower
// listing has no row for as old, and reports whether anything changed. A worker that
// is missing, or that this very listing (at now) shows missing, is noteMissing's.
func (s *Store) noteUnheard(rows []model.OrcaWorker, now time.Time) bool {
	heard := make(map[string]bool, len(rows))
	for _, row := range rows {
		heard[row.DispatchID] = true
	}
	changed := false
	for id, memo := range s.orca {
		if !heard[id] && !memo.activityOld && memo.missingSince.IsZero() && !memo.missedLast.Equal(now) {
			memo.activityOld = true
			changed = true
		}
	}
	return changed
}

// scopeNote is what the page and scripts/mc-stuck.sh say about a worker list that
// does not cover every run: the workers of other runs may not be in it, and "no
// longer listed by Orca" cannot be told of a worker that was never listed. It is
// empty for exactly the lists that Apply takes to cover every run.
func scopeNote(p model.Patch) string {
	switch {
	case p.OrcaAll:
		return ""
	case p.OrcaScope == "flag", p.OrcaScope == "bound":
		return "one run only"
	}
	return "not every run" // no scope, one of a newer Orca, or pages that do not agree
}

const (
	scopeAll      = "all"     // the scopeKey of a listing that covers every run
	scopeUnnamed  = "one run" // that of one that covers a single run without naming it
	scopeRunNamed = "run "    // what that of a single run starts with; the name follows
)

// scopeKey tells apart what two listings cover. It is never empty. One run is the
// same run however Orca came to list only that one.
func scopeKey(p model.Patch) string {
	switch {
	case p.OrcaAll:
		return scopeAll
	case p.OrcaScope != "flag" && p.OrcaScope != "bound":
		return "scope " + p.OrcaScope
	case p.OrcaScopeRun == "":
		return scopeUnnamed
	}
	return scopeRunNamed + p.OrcaScopeRun
}

// noteJob looks, before a row is merged, whether it begins a new job on a
// terminal that had one before: follow-up work for the same worker, or a new
// worker in the terminal of an earlier one.
func (s *Store) noteJob(memo *orcaMemo, row model.OrcaWorker) {
	if row.State != "" && !isFinished(orcaState(row)) {
		memo.oldVerdict = "" // the next end is that of the new job
	}
	if memo.reopenedBy(row) {
		memo.nextJob(*memo)
	} else if memo.terminal == "" && row.Terminal != "" {
		var prev orcaMemo
		newer := func(m *orcaMemo) {
			if m != nil && m.terminal == row.Terminal && m.turnSince.After(prev.turnSince) {
				prev = *m
			}
		}
		for _, m := range s.orca {
			newer(m)
		}
		for _, c := range s.cleared.agents {
			newer(c.memo)
		}
		memo.nextJob(prev)
	}
	if row.Terminal != "" {
		memo.terminal = row.Terminal
	}
}

// noteMissing marks the unfinished workers that complete listings no longer have.
// One listing is not enough: Orca gives it out page by page, and a row that moves
// from one page to another in between can be in neither.
//
// What Orca last said about their terminal no longer holds: without this a
// worker would wait at a permission prompt for ever. Its own state stays.
//
// A worker known only from its events is missing too when the listing covers
// every run: the dashboard was restarted after Orca had dropped the row. One
// that has been quiet for longer than eventsOnlyAfter is history, not news: the
// event log is full of workers that never reported their end.
//
// A listing of one run shows a worker missing only if the worker was last listed
// under the same scope, and the scope names the run: otherwise it may belong to a
// run that is not in it. A listing that covers neither every run nor one that it
// names, or does not say what it covers, shows nobody missing.
func (s *Store) noteMissing(listed map[string]bool, all bool, scope string, now time.Time) bool {
	changed := false
	named := strings.HasPrefix(scope, scopeRunNamed)
	same := func(m *orcaMemo) bool { return named && m.scope == scope }
	if all {
		for id, a := range s.agents {
			if s.orca[id] == nil && strings.HasPrefix(id, dispatchPrefix) && now.Sub(a.Updated) <= eventsOnlyAfter {
				s.orca[id] = &orcaMemo{}
			}
		}
	}
	for id, memo := range s.orca {
		a := s.agents[id]
		if a == nil || listed[id] || isFinished(a.State) || !(all || same(memo)) {
			continue // finished, or this listing says nothing about it
		}
		memo.missedLast = now
		if memo.missedFirst.IsZero() {
			memo.missedFirst = now
			continue
		}
		if !memo.missingSince.IsZero() {
			continue
		}
		a.Liveness = ""
		memo.missingSince = memo.missedFirst
		memo.agentState, memo.idleSince, memo.activityOld = "", time.Time{}, false
		memo.terminalGone, memo.terminalMissed = time.Time{}, time.Time{}
		memo.waitingForPermission, memo.permissionSince = false, time.Time{}
		memo.needsAttention, memo.attentionSince = false, time.Time{}
		changed = true
	}
	return changed
}

// reopenedBy reports whether a row shows an agent that left the snapshot at
// work again: Orca had called its task over and does not any more, or it left
// without having finished. It keeps the newest verdict for the next row.
func (c *clearedAgent) reopenedBy(row model.OrcaWorker) bool {
	verdict := orcaState(row)
	if !isFinished(verdict) {
		return !isFinished(c.agent.State) || (c.memo != nil && c.memo.reopenedBy(row))
	}
	if c.memo == nil {
		c.memo = &orcaMemo{}
	}
	if c.memo.stillOver(row) {
		return false
	}
	c.memo.verdict, c.memo.exited, c.memo.exitOnly = verdict, row.Liveness == "exited", exitOnly(row)
	return false
}

// settle merges Orca's verdict on a known agent into the agent's state and
// reports whether the state changed. A row without a verdict says nothing, unless
// it shows a new job, and one without a state says nothing once the task is over.
// news says that an end the row reports is not from before the dashboard was
// watching.
func (s *Store) settle(a *model.Agent, row model.OrcaWorker, news bool, now time.Time) bool {
	verdict, exited := orcaState(row), row.Liveness == "exited"
	memo := s.orca[a.ID]
	if memo == nil {
		memo = &orcaMemo{}
		s.orca[a.ID] = memo
	}
	if memo.stillOver(row) && isFinished(a.State) {
		return false
	}
	// The worker was over and is not any more: it got follow-up work, or a
	// stop did not go through.
	reopened := memo.reopenedBy(row)
	if verdict == "" && !reopened {
		return false
	}
	if isFinished(verdict) && verdict == memo.oldVerdict && !exited {
		return false // Orca does not know of the new job yet: this is the end of the one before
	}
	before := memo.verdict
	if verdict != before || (exited && !memo.exited) {
		// An exit is news even when the verdict stays: an event may have
		// said the worker went on, and a worker that is gone does not.
		memo.verdict, memo.since = verdict, now
	}
	memo.exited, memo.exitOnly = exited, exitOnly(row)
	if reopened {
		memo.jobSince = now
		s.noteJobBegun(a.ID, now)
	}
	eventIsNewer := s.stateAt[a.ID].After(memo.since)

	take := false
	switch verdict {
	case model.StateDone, model.StateFailed:
		// An event that already finished the agent is more specific than
		// Orca; anything else is over now. A newer event can say that the
		// worker went on, but not once its terminal is gone: an agent.start
		// logged just after the exit would keep it working for ever.
		take = (!eventIsNewer && (!isFinished(a.State) || memo.settled)) ||
			(exited && !isFinished(a.State))
	case model.StateWaiting:
		take = a.State == "" ||
			(a.State == model.StateWorking && !eventIsNewer) ||
			(isFinished(a.State) && reopened)
	case model.StateWorking:
		take = a.State == "" ||
			(isFinished(a.State) && reopened) ||
			// The question Orca was waiting on is answered.
			(a.State == model.StateWaiting && memo.settled)
	case "":
		// Reopened, but Orca cannot call it live. It is at work again, as it is
		// when an event shows the new job.
		take, verdict = isFinished(a.State), model.StateWorking
	}
	if !take || a.State == verdict {
		return false
	}
	// The first listing of a scope after the server started also holds every job
	// that ended before: that is history, and calling it news would show each old
	// failure as a fresh one. A job that began while the server was up is not.
	history := isFinished(verdict) && before == "" && !news && !a.Started.After(s.born)
	// "Live" alone is no news about an agent nobody has heard from, so it
	// does not count as an update.
	if !history && (a.State != "" || isFinished(verdict)) {
		a.Updated = now
	}
	a.State = verdict
	memo.settled = true
	if isFinished(verdict) && !history {
		s.noteFinished(a.ID, verdict, now)
		if isFinished(before) {
			s.removeOrcaDone(a.ID) // Orca changed its mind about the same job
		}
		s.noteOrcaDone(a, now)
	}
	return true
}

// orcaState is Orca's verdict on a worker as an agent state, or empty when
// the row does not tell.
//
// Orca's state decides first, whatever the liveness: the terminal of a
// finished worker stays open, and live, until it is released. A worker that
// is being stopped may no longer report, so its task is over as well; should
// the stop not go through, Orca reports it ready again. Only for a worker
// whose task is not over does the liveness count.
func orcaState(row model.OrcaWorker) string {
	switch row.State {
	case "succeeded", "completed":
		return model.StateDone
	case "failed", "stopped", "stopping", "stop_unknown", "abandoned":
		return model.StateFailed
	}
	switch row.Liveness {
	case "exited":
		return model.StateFailed // gone without finishing its task
	case "live":
		if orcaNeedsAttention(row.Attention) {
			return model.StateWaiting
		}
		return model.StateWorking
	}
	return ""
}

// exitOnly reports whether a worker counts as over only because it has exited.
func exitOnly(row model.OrcaWorker) bool {
	return row.Liveness == "exited" && orcaState(model.OrcaWorker{State: row.State}) == ""
}

// orcaNeedsAttention reports whether Orca's Attention list says the worker is
// waiting on an unanswered question ("input") or a pending decision gate
// ("approval").
func orcaNeedsAttention(attention []string) bool {
	for _, need := range attention {
		if need == "input" || need == "approval" {
			return true
		}
	}
	return false
}

// orcaNamedModel returns Orca's worker agent string when it names a model
// (provider/model, e.g. "claude/claude-opus-5-6"). Bare harness names like
// "opencode" do not name a model and return "". When the harness stands before
// a provider and model ("opencode/local/coder-32b") it is left out.
func orcaNamedModel(agent string) string {
	agent = strings.TrimSpace(agent)
	i := strings.IndexByte(agent, '/')
	if i <= 0 || i == len(agent)-1 {
		return ""
	}
	if rest := agent[i+1:]; strings.Contains(rest, "/") {
		return rest
	}
	return agent
}

// normalizeOrcaAgentState maps Orca's per-terminal agent states ("working",
// "done", "idle") to "working" or "idle".
func normalizeOrcaAgentState(state string) string {
	switch strings.ToLower(strings.TrimSpace(state)) {
	case "working":
		return "working"
	case "done", "idle":
		return "idle"
	default:
		return strings.ToLower(strings.TrimSpace(state))
	}
}

// lastActivity returns when an agent last did something: the newer of its last
// step known to Orca and its latest event. Orca's time moves with the steps the
// agent reports (a prompt, a tool call, the end of a turn), not with what its
// terminal draws, so it stands still during one long command. When Orca has no
// time for the agent it is the zero time, so that a live worker is not falsely
// called silent.
func (s *Store) lastActivity(a *model.Agent) time.Time {
	memo := s.orca[a.ID]
	if memo == nil || memo.lastActivity.IsZero() {
		return time.Time{}
	}
	act := memo.lastActivity
	if a.Updated.After(act) {
		act = a.Updated
	}
	return act
}

// jobStart is when an agent's current job began, as far as is known. known is
// false for a worker that was there before the dashboard and has no start event.
func (s *Store) jobStart(a *model.Agent) (at time.Time, known bool) {
	at = a.Started
	if memo := s.orca[a.ID]; memo != nil && memo.jobSince.After(at) {
		at = memo.jobSince
	}
	if at.IsZero() {
		return s.seenAt[a.ID], false
	}
	return at, true
}

// notYetAtWork reports whether a worker that is not gone has not been seen in a
// turn since its job began. Orca calls such a worker "done", like one whose turn
// is over. Orca need not be able to tell that it is live.
func (s *Store) notYetAtWork(a *model.Agent) bool {
	memo := s.orca[a.ID]
	if memo == nil || memo.activityRead.IsZero() || a.Liveness == "exited" || isFinished(a.State) || isFinished(memo.verdict) {
		return false
	}
	start, known := s.jobStart(a)
	return memo.workedAt.IsZero() || (known && memo.workedAt.Before(start))
}

// starting reports whether a worker is to be shown as starting: not seen at
// work, neither by Orca nor by an event of its own.
func (s *Store) starting(a *model.Agent) bool {
	return s.notYetAtWork(a) && !a.Updated.After(a.Started)
}

// shownState is the state an agent is shown in. Of an agent that Orca does not
// list only events are known: it is idle once the last one is older than
// eventsOnlyAfter, because nobody ever says that such an agent has gone. When
// it says that it is waiting it is, except for an Orca worker, which Orca would
// list if it were.
func (s *Store) shownState(a *model.Agent, now time.Time) string {
	if s.orca[a.ID] != nil || now.Sub(a.Updated) <= eventsOnlyAfter {
		return a.State
	}
	switch a.State {
	case model.StateWorking, model.StateReviewing:
		return model.StateIdle
	case model.StateWaiting:
		if strings.HasPrefix(a.ID, dispatchPrefix) {
			return model.StateIdle
		}
	}
	return a.State
}

// stuckState derives whether an agent is stuck — its work is not over and it
// is not progressing — together with a short reason for the UI and the time
// since it became stuck or stopped progressing.
func (s *Store) stuckState(a *model.Agent, now time.Time) (bool, string, time.Time) {
	if isFinished(a.State) {
		return false, "", time.Time{}
	}
	if stuck, reason, since := s.knownStuck(a, now); stuck {
		return true, reason, since
	}
	// 9. Orca lists it, but none of the rules above can judge it: its terminal was
	// never read, it has none, it is in no listing any more that would show it
	// missing, or nothing in its row ever changes. Without this it would stay on
	// screen for ever. The time runs to the last listing, not to now: while Orca
	// cannot list anybody, nobody becomes stuck.
	if memo := s.orca[a.ID]; memo != nil {
		since, _ := s.jobStart(a)
		for _, at := range []time.Time{memo.heard, a.Updated} {
			if at.After(since) {
				since = at
			}
		}
		if s.listedAt.Sub(since) > noNewsAfter {
			return true, "no news for " + dur(s.listedAt.Sub(since)), since
		}
	}
	return false, "", time.Time{}
}

// knownStuck is stuckState for what is known about an unfinished agent.
func (s *Store) knownStuck(a *model.Agent, now time.Time) (bool, string, time.Time) {
	at := a.Updated
	if at.IsZero() {
		at = s.seenAt[a.ID]
	}
	memo := s.orca[a.ID]
	// 1. Orca reports that the worker is parked at a permission prompt.
	if memo != nil && memo.waitingForPermission && !isFinished(memo.verdict) {
		since := memo.permissionSince
		if since.IsZero() {
			since = at
		}
		return true, "waiting for permission", since
	}
	// 2. Orca reports that the worker needs an answer (input or approval).
	//    An event after the question means the worker went on, unless that
	//    event says that it is waiting.
	if memo != nil && memo.needsAttention &&
		(a.State == model.StateWaiting || !s.stateAt[a.ID].After(memo.attentionSince)) {
		since := memo.attentionSince
		if since.IsZero() {
			since = at
		}
		return true, "waiting for an answer", since
	}
	// 3. Agent is explicitly blocked.
	if a.State == model.StateBlocked {
		since := s.stateAt[a.ID]
		if since.IsZero() {
			since = at
		}
		return true, "blocked", since
	}
	// 4. Gone from Orca's complete listings, for idleAfter, without having
	//    finished. A listing that was cut short says nothing.
	if s.droppedByOrca(a) {
		return true, "no longer listed by Orca", memo.missingSince
	}
	// The rest compares times with the moment Orca was last asked about the
	// terminal: while it cannot be asked, nobody becomes stuck for not having
	// been heard of, and nobody stops being stuck.
	if memo == nil || memo.activityRead.IsZero() {
		return false, "", time.Time{}
	}
	asked := now
	if memo.activityOld {
		asked = memo.activityRead
	}
	// 5. Its terminal is missing from the activity listing, so nothing below
	// can tell what it does. The time runs from the first listing without it to
	// the newest one, not to now: only a listing shows that it is missing.
	if !memo.terminalGone.IsZero() && !isFinished(memo.verdict) {
		since := memo.terminalGone
		if start, _ := s.jobStart(a); start.After(since) {
			since = start // it was already gone when the job began
		}
		if !memo.terminalSeen && a.Updated.After(since) {
			since = a.Updated // never listed, but it was heard of
		}
		if memo.terminalMissed.Sub(since) > silentAfter {
			return true, "terminal no longer listed", since
		}
		if start, _ := s.jobStart(a); !memo.terminalSeen || !start.Before(memo.terminalGone) {
			// Missing for the whole job: "not started" has the same limit, and
			// this is the better reason.
			return false, "", time.Time{}
		}
	}
	// 6. Never seen at work since its job began.
	if s.notYetAtWork(a) {
		since, _ := s.jobStart(a)
		if a.Updated.After(since) {
			since = a.Updated // it was heard of
		}
		if asked.Sub(since) > notStartedAfter {
			return true, "not started", since
		}
		return false, "", time.Time{}
	}
	// 7. Stopped without reporting: it was at work, its task is not over and
	// its turn ended longer than idleAfter ago. As above, Orca need not be able
	// to tell that it is live.
	if a.Liveness != "exited" && !isFinished(memo.verdict) &&
		memo.agentState == "idle" && !memo.idleSince.IsZero() && asked.Sub(memo.idleSince) > idleAfter {
		return true, "stopped without reporting", memo.idleSince
	}
	// 8. At work, but its last step (or a newer event) is older than
	// silentAfter. Without a time from Orca a worker is not called silent. The
	// state is empty when Orca cannot call it live and no event gave it one. An
	// agent that called itself idle is at work when its terminal is.
	state := a.State
	if state == model.StateIdle && memo.agentState != "" && memo.agentState != "idle" {
		state = model.StateWorking
	}
	switch state {
	case model.StateWorking, model.StateReviewing, model.StateWaiting, "":
		if act := s.lastActivity(a); !act.IsZero() && asked.Sub(act) > silentAfter {
			return true, "silent for " + dur(now.Sub(act)), act
		}
	}
	return false, "", time.Time{}
}

// droppedByOrca reports whether an agent has not finished and has been missing
// from Orca's complete listings for longer than idleAfter.
func (s *Store) droppedByOrca(a *model.Agent) bool {
	memo := s.orca[a.ID]
	return memo != nil && !isFinished(a.State) && !memo.missingSince.IsZero() && memo.missedLast.Sub(memo.missingSince) > idleAfter
}

// droppedTooMany returns the dropped workers beyond maxDropped, the ones that
// have been gone longest.
func (s *Store) droppedTooMany() map[string]bool {
	var ids []string
	for _, id := range s.agentOrder {
		if a := s.agents[id]; a != nil && s.droppedByOrca(a) {
			ids = append(ids, id)
		}
	}
	if len(ids) <= maxDropped {
		return nil
	}
	sort.SliceStable(ids, func(i, j int) bool {
		return s.orca[ids[i]].missingSince.Before(s.orca[ids[j]].missingSince)
	})
	out := map[string]bool{}
	for _, id := range ids[:len(ids)-maxDropped] {
		out[id] = true
	}
	return out
}

// pruneAgents forgets the agents that have nothing left to say: they are
// finished, idle or unknown, and they have been quiet for longer than their
// window; and the workers Orca dropped longest ago when there are more than
// maxDropped. They are remembered apart, so a stale Orca row does not
// bring them back and follow-up work does.
//
// The map of agents must not grow for the life of the server: every dispatch
// ID the machine has ever seen would otherwise stay in it and in every
// snapshot.
func (s *Store) pruneAgents(now time.Time) {
	if len(s.agentOrder) == 0 {
		return
	}
	tooMany := s.droppedTooMany()
	kept := s.agentOrder[:0]
	for _, id := range s.agentOrder {
		a := s.agents[id]
		if a == nil {
			continue // already gone
		}
		if tooMany[id] || s.expired(a, now) {
			s.cleared.add(id, &clearedAgent{agent: a, memo: s.orca[id], stateAt: s.stateAt[id], seenAt: s.seenAt[id]})
			delete(s.agents, id)
			delete(s.seenAt, id)
			delete(s.orca, id)
			delete(s.stateAt, id)
			continue
		}
		kept = append(kept, id)
	}
	s.agentOrder = kept
}

// expired reports whether an agent may be forgotten. Finished agents age out
// after finishedWindow and idle or unknown ones after idleWindow; a stuck agent,
// or an unfinished one that Orca lists, never clears by itself (but see
// maxDropped).
func (s *Store) expired(a *model.Agent, now time.Time) bool {
	if stuck, _, _ := s.stuckState(a, now); stuck {
		return false
	}
	window := finishedWindow
	switch state := s.shownState(a, now); {
	case isFinished(state):
		// Finished (done or failed): ages out after finishedWindow.
	case state == model.StateIdle || state == "":
		window = idleWindow
		if state != a.State {
			window += eventsOnlyAfter // idle only since then
		}
		// Orca has it and does not say that it is over, whether or not it can
		// tell if the terminal is alive. Once it drops the worker,
		// "no longer listed by Orca" follows.
		if s.orca[a.ID] != nil {
			return false
		}
	default:
		return false // working, waiting, reviewing or blocked: still alive
	}
	at := a.Updated
	if at.IsZero() {
		at = s.seenAt[a.ID]
	}
	if at.IsZero() {
		return false
	}
	return now.Sub(at) > window
}

// Snapshot builds the complete state as of now.
func (s *Store) Snapshot(now time.Time) model.Snapshot {
	s.mu.Lock()
	defer s.mu.Unlock()

	// Agents that finished long ago are dropped before the snapshot is built:
	// they are of no use to anybody and the map must not grow for the life of
	// the server.
	s.pruneAgents(now)

	snap := model.Snapshot{GeneratedAt: now, Project: s.project}
	// The browser reads these as lists. A nil slice would be sent as null,
	// and the browser iterates them, so they are always empty lists and
	// never null.
	if snap.Project.ComputeModelPrefixes == nil {
		snap.Project.ComputeModelPrefixes = []string{}
	}
	snap.Sources = []model.SourceStatus{}
	snap.Departments = []model.Department{}
	snap.Feed = []model.Event{}
	snap.Spend = []model.SpendRow{}
	for _, name := range s.sourceOrder {
		st := s.sources[name]
		snap.Sources = append(snap.Sources, model.SourceStatus{
			Name:     name,
			LastOK:   st.lastOK,
			Stale:    st.lastOK.IsZero() || now.Sub(st.lastOK) >= staleFactor*st.interval,
			Error:    st.lastErr,
			Interval: st.interval.String(),
			Note:     st.note,
		})
	}

	// Rosters: agents of each role that are not finished, plus those
	// finished within finishedWindow, newest first. The snapshot gets
	// fresh Role values; the store keeps mutating its own.
	byRole := map[string][]*model.Agent{}
	agents := make([]model.Agent, 0, len(s.agentOrder))
	for _, id := range s.agentOrder {
		a := *s.agents[id] // hand out a copy; the store keeps mutating its own
		a.State = s.shownState(&a, now)
		a.Starting = s.starting(&a)
		if memo := s.orca[id]; memo != nil {
			a.ActivityOld = memo.activityOld && !isFinished(a.State)
		}
		if act := s.lastActivity(&a); !act.IsZero() {
			a.LastActivity = act
		} else if s.orca[id] == nil {
			// Not an Orca worker (the lead's own session): Orca has no
			// terminal to report on, so its last event is its last activity.
			// The stuck rules below do not read this field.
			a.LastActivity = a.Updated
		}
		if stuck, reason, _ := s.stuckState(&a, now); stuck {
			a.Stuck = true
			a.StuckReason = reason
			a.Starting = false // one word for one state: the reason says it
		}
		agents = append(agents, a)
		if a.Role != "" {
			byRole[a.Role] = append(byRole[a.Role], s.agents[id])
		}
	}
	for _, d := range s.departments {
		nd := model.Department{ID: d.ID, Name: d.Name, Roles: []model.Role{}}
		for _, r := range d.Roles {
			ids := make([]string, 0, len(byRole[r.ID]))
			for _, a := range byRole[r.ID] {
				if s.expired(a, now) {
					continue
				}
				ids = append(ids, a.ID)
			}
			// Newest first; ties keep creation order (stable sort).
			sort.SliceStable(ids, func(i, j int) bool {
				return s.agents[ids[i]].Updated.After(s.agents[ids[j]].Updated)
			})
			r.AgentIDs = ids
			nd.Roles = append(nd.Roles, r)
		}
		snap.Departments = append(snap.Departments, nd)
	}
	snap.Agents = agents

	// Feed: every event except agent.output, newest first, capped.
	for i := len(s.events) - 1; i >= 0 && len(snap.Feed) < model.FeedLimit; i-- {
		if s.events[i].Type != model.EvAgentOutput {
			snap.Feed = append(snap.Feed, s.events[i])
		}
	}

	// Pipeline: the git collector's fields plus store-derived reviews and build.
	snap.Pipeline = s.pipeline
	// Reviews belong to the store; never alias the patch.
	snap.Pipeline.Reviews = append([]string{}, s.reviews...)
	snap.Pipeline.LastBuild = s.build.Text
	snap.Pipeline.BuildLevel = s.build.Level

	// Local compute rack: mode and model from the collector; slots and context
	// from working agents matching configured local model prefixes.
	snap.Compute = model.ComputeView{
		Mode:          s.computeMode,
		Model:         s.computeModel,
		SlotsTotal:    s.project.ComputeSlots,
		ContextBudget: s.project.ComputeBudget,
	}
	spend := map[string]*model.SpendRow{}
	for name, row := range s.spend {
		if row.Sessions <= 0 && row.Tokens == 0 {
			continue
		}
		spend[name] = row
	}
	for _, a := range s.agents {
		m := a.ActualModel
		if m == "" {
			m = a.Model
		}
		if s.shownState(a, now) == model.StateWorking && s.isLocalComputeModel(m) {
			snap.Compute.SlotsUsed++
			snap.Compute.ContextUsed += a.Tokens
		}
	}
	for _, row := range spend {
		snap.Spend = append(snap.Spend, *row)
	}
	sort.Slice(snap.Spend, func(i, j int) bool {
		if snap.Spend[i].Tokens != snap.Spend[j].Tokens {
			return snap.Spend[i].Tokens > snap.Spend[j].Tokens
		}
		return snap.Spend[i].Model < snap.Spend[j].Model
	})

	snap.Tracker = s.tracker
	if snap.Tracker.Phases == nil {
		snap.Tracker.Phases = []model.TrackerNode{}
	}
	if snap.Tracker.Stages == nil {
		snap.Tracker.Stages = map[string]int{}
	}
	if snap.Tracker.Ledger == nil {
		snap.Tracker.Ledger = []model.LedgerLine{}
	}
	if s.lock != nil {
		l := *s.lock
		snap.EditorLock = &l
	}
	if s.commandletLock != nil {
		l := *s.commandletLock
		snap.CommandletLock = &l
	}

	snap.Finished = s.countFinished(now)
	snap.Attention = s.attention(now)
	return snap
}

// attention builds the needs-attention list: most severe then oldest first.
func (s *Store) attention(now time.Time) []model.Attention {
	out := []model.Attention{} // never nil: the browser reads a list
	add := func(level, kind, text, ref string, since time.Time) {
		out = append(out, model.Attention{Level: level, Kind: kind, Text: text, Ref: ref, Since: since})
	}

	// Unanswered questions: an answered event's Ref names the question's ID.
	for i := range s.questions {
		ev := &s.questions[i]
		text := ev.Text
		if text == "" {
			text = "unanswered question " + ev.ID
		}
		add(model.LevelWarn, "question", text, ev.ID, ev.Time)
	}

	// Tracker items marked blocked. The age shown is the item's own last
	// change, not the tracker's last poll: an item blocked for a week must
	// not read as "2s ago".
	var blockedSince time.Time
	if st := s.sources["tracker"]; st != nil {
		blockedSince = st.lastOK
	}
	fn := func(n model.TrackerNode) {
		text := n.ID
		if n.Title != "" {
			text += ": " + n.Title
		}
		if len(n.BlockedBy) > 0 {
			text += " (blocked by " + strings.Join(n.BlockedBy, ", ") + ")"
		}
		since := blockedSince
		if t, err := time.Parse(time.RFC3339, n.Updated); err == nil {
			since = t.UTC()
		}
		add(model.LevelWarn, "blocked", text, n.ID, since)
	}
	for i := range s.tracker.Phases {
		s.walkBlocked(&s.tracker.Phases[i], fn)
	}

	// Agent states: recent failures (within finishedWindow) and stuck agents
	// (each listed once with its stuck reason and agent ID in Ref).
	for _, id := range s.agentOrder {
		a := s.agents[id]
		if a.State == model.StateFailed && !a.Updated.IsZero() && now.Sub(a.Updated) <= finishedWindow {
			add(model.LevelFail, "agent", agentText(a, "failed"), a.ID, a.Updated)
			continue
		}
		if stuck, reason, since := s.stuckState(a, now); stuck {
			add(model.LevelWarn, "agent", agentText(a, reason), a.ID, since)
		}
	}

	// The newest build event.
	if s.haveBuild && s.build.Level == model.LevelFail {
		text := s.build.Text
		if text == "" {
			text = "build failed"
		}
		add(model.LevelFail, "build", text, s.build.Ref, s.build.Time)
	}

	// Stale sources.
	for _, name := range s.sourceOrder {
		st := s.sources[name]
		if st.lastOK.IsZero() || now.Sub(st.lastOK) >= staleFactor*st.interval {
			text := "source " + name + " stale"
			if st.lastErr != "" {
				text += ": " + st.lastErr
			}
			add(model.LevelWarn, "stale", text, name, st.lastOK)
		}
	}

	// The terminal activity: without it nobody new is found to be stuck.
	if st := s.sources["orca"]; s.activityErr != "" && st != nil && now.Sub(s.activityOK) >= staleFactor*st.interval {
		add(model.LevelWarn, "stale", "no news of who is at work, stuck workers may be missed: "+s.activityErr, activityRef, s.activityOK)
	}

	// Editor lock held too long. The lock is read wherever it came from:
	// the lock files (a Locks patch) or, until the first one arrives, the
	// events.
	if s.lock != nil && now.Sub(s.lock.Since) > lockWindow {
		add(model.LevelWarn, "lock", "editor locked by "+s.lock.AgentID+" for "+dur(now.Sub(s.lock.Since)), "", s.lock.Since)
	}

	// Commandlet lock held too long.
	if s.commandletLock != nil && now.Sub(s.commandletLock.Since) > commandletLockWindow {
		add(model.LevelWarn, "lock", "commandlet locked by "+s.commandletLock.AgentID+" for "+dur(now.Sub(s.commandletLock.Since)), "", s.commandletLock.Since)
	}

	sort.SliceStable(out, func(i, j int) bool {
		if sev(out[i].Level) != sev(out[j].Level) {
			return sev(out[i].Level) > sev(out[j].Level)
		}
		return out[i].Since.Before(out[j].Since)
	})
	return out
}

// withLists copies tracker nodes with every list present: a nil one would be
// sent as null, and the browser reads lists.
func withLists(nodes []model.TrackerNode) []model.TrackerNode {
	out := make([]model.TrackerNode, len(nodes))
	for i, n := range nodes {
		n.Children = withLists(n.Children)
		n.Evidence = append([]string{}, n.Evidence...)
		n.BlockedBy = append([]string{}, n.BlockedBy...)
		out[i] = n
	}
	return out
}

// walkBlocked calls fn for every tracker node whose status is blocked.
func (s *Store) walkBlocked(n *model.TrackerNode, fn func(model.TrackerNode)) {
	if n == nil {
		return
	}
	if n.Status == "blocked" {
		fn(*n)
	}
	for i := range n.Children {
		s.walkBlocked(&n.Children[i], fn)
	}
}

func sev(level string) int {
	if level == model.LevelFail {
		return 2
	}
	return 1
}

func isFinished(state string) bool {
	return state == model.StateDone || state == model.StateFailed
}

func agentText(a *model.Agent, what string) string {
	text := "agent " + a.ID + " " + what
	if a.Title != "" {
		text += ": " + a.Title
	}
	return text
}

// tail returns the last n characters (runes) of s.
func tail(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[len(r)-n:])
}

// dur formats a duration like the browser's age(): "12m", "2h 5m", "1d 3h".
func dur(d time.Duration) string {
	s := int64(d.Seconds())
	if s < 0 {
		s = 0
	}
	switch {
	case s < 3600:
		return strconv.FormatInt(s/60, 10) + "m"
	case s < 86400:
		return strconv.FormatInt(s/3600, 10) + "h " + strconv.FormatInt((s%3600)/60, 10) + "m"
	default:
		return strconv.FormatInt(s/86400, 10) + "d " + strconv.FormatInt((s%86400)/3600, 10) + "h"
	}
}
