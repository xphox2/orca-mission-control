package collect

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"os/exec"
	"strings"
	"sync"
	"time"

	"github.com/xphox2/orca-mission-control/internal/model"
)

// Orca lists Orca workers, their task titles, and their per-terminal activity.
//
// It runs only read-only listing commands and no command that changes state:
//
//	orca orchestration worker-list --environment local --json [--run ID] [--cursor C]
//	orca orchestration task-list   --environment local --json [--run ID]
//	orca worktree ps               --environment local --agent-wait --json
//
// Orca returns at most 100 workers per call, newest first, so the worker
// listing is repeated with the reply's cursor until there is no next page.
// The patch then carries the full current worker list; the store matches each
// row to an agent by dispatch ID.
type Orca struct {
	cfg          Config
	extraTimeout time.Duration // see the constant; tests change it
	extraGrace   time.Duration // see the constant; tests change it
	extraKeep    time.Duration // see the constant; tests change it

	// Only Collect touches the extra listings, and the server never runs it
	// twice at once.
	tasks    extraSource
	activity extraSource

	mu           sync.Mutex
	lastTask     string // the last task-listing error, so it is logged only once
	lastActivity string // the last worktree-ps error, so it is logged only once
}

func NewOrca(cfg Config) *Orca {
	return &Orca{cfg: cfg, extraTimeout: extraTimeout, extraGrace: extraGrace, extraKeep: extraKeep}
}
func (*Orca) Name() string            { return "orca" }
func (*Orca) Interval() time.Duration { return 5 * time.Second }

// Collect runs the listings and joins the task titles (by task ID) and the
// terminal activity (by terminal) onto the workers.
//
// The worker listing decides the outcome. If its first page fails there is
// nothing to show and the patch carries no rows. If a later page fails, the
// rows read so far are returned together with the error: the store merges rows
// by dispatch ID and takes a missing row as no news, so the newest workers
// stay current while the source reports what went wrong. The next run starts
// again from the first page.
//
// The other two listings only add to the workers, so they run beside the worker
// listing and never decide the outcome. A terminal bound to a dispatch gets
// `ok:false run_required` from `task-list` when no `--run` is given, and the
// dashboard must still work there: a failure is logged and the workers are
// returned without titles. A listing that is not finished when the workers are
// is left running, and the next run falls back on its answer when its own
// listing is late as well. An answer that has waited longer, because the worker
// listing failed meanwhile, is thrown away: it says what the terminals did
// before the failure, not what they do now.
//
// Rows whose terminal activity was not read say so (ActivityRead is false), so
// the store keeps what it knew instead of taking "not read" for "nothing". Only
// a complete listing that this run asked for shows that a terminal is missing.
func (o *Orca) Collect(ctx context.Context) (model.Patch, error) {
	patch := model.Patch{Source: o.Name()}
	if o.cfg.Run == nil {
		return patch, errors.New("orca: no runner configured")
	}

	o.begin(ctx, &o.tasks, o.listArgs("task-list")...)
	o.begin(ctx, &o.activity, "worktree", "ps", "--environment", "local", "--agent-wait", "--json")
	list, listErr := o.listWorkers(ctx)
	// Only now does their own time begin: a long worker listing must not use
	// it up.
	o.tasks.running.limit(o.extraTimeout)
	o.activity.running.limit(o.extraTimeout)
	if list.pages == 0 {
		return patch, listErr
	}
	grace := time.NewTimer(o.extraGrace)
	defer grace.Stop()

	var titles map[string]string
	if reply, _, done := o.tasks.wait(grace); done {
		err := reply.err
		if err == nil {
			titles, err = parseOrcaTitles(reply.raw)
		}
		if err != nil {
			o.noteTaskFailure(fmt.Sprintf("orca task-list: %v", withCommandStderr(err)))
		}
	}

	var activity orcaActivity
	reply, fresh, done := o.activity.wait(grace)
	psErr := reply.err
	if !done {
		psErr = errors.New("no answer yet")
	} else {
		if psErr == nil {
			activity, psErr = parseOrcaActivity(reply.raw)
		}
		if psErr != nil {
			psErr = withCommandStderr(psErr)
			o.noteActivityFailure(fmt.Sprintf("orca worktree ps: %v", psErr))
		}
	}
	if psErr != nil {
		patch.OrcaActivityError = fmt.Sprintf("orca worktree ps: %v", psErr)
	}

	rows := make([]model.OrcaWorker, 0, len(list.workers))
	for _, w := range list.workers {
		if w.DispatchID == "" {
			// The store keys rows by dispatch ID; a row without one cannot
			// be matched to an agent or shown as one.
			continue
		}
		if title := titles[w.TaskID]; title != "" {
			w.Title = title
		}
		if w.Terminal != "" && psErr == nil {
			act, ok := activity.byTerminal[w.Terminal]
			w.LastActivity = act.lastActivity
			w.AgentState = act.agentState
			w.AgentStateSince = act.agentStateSince
			w.WaitingForPermission = act.waitingForPermission
			w.TurnSeen = act.turnSeen
			w.TerminalListed = ok
			// Missing from a page that was cut short, or from an answer of
			// the run before, is not known.
			w.ActivityRead = ok || (fresh && !activity.truncated)
		}
		rows = append(rows, w)
	}
	patch.Orca = rows
	patch.OrcaAll = list.all
	patch.OrcaScope, patch.OrcaScopeRun = list.scope.Source, list.scope.Run
	return patch, listErr
}

const (
	// extraTimeout bounds each of the two listings the workers can do without,
	// counted from the end of the worker listing they run beside. One left over
	// from the run before gets it once more, from the end of that run's.
	extraTimeout = 3 * time.Second
	// extraGrace is how long the workers wait for both of them together. All
	// three listings start at once and normally take a tenth of a second.
	extraGrace = 500 * time.Millisecond
	// extraKeep is how old an answer may be when a run begins. One that came
	// too late for the run before is younger: the runs are five seconds apart.
	extraKeep = 6 * time.Second
)

// extraReply is what one of the extra listings answered.
type extraReply struct {
	raw []byte
	err error
	at  time.Time // when the answer came
}

// extraSource is one of the two extra listings over the runs.
type extraSource struct {
	running *extraListing // running, or answered and not used yet; nil when used
	fresh   bool          // it was started by the current run
	spare   *extraReply   // the answer that came too late for the run before
}

// begin starts the listing for a run, unless the one of the run before is still
// going: it is never started twice at once. An answer the run before did not
// wait for is kept as a spare when it is not too old.
func (o *Orca) begin(ctx context.Context, e *extraSource, args ...string) {
	e.fresh, e.spare = false, nil
	if e.running != nil {
		r, answered := e.running.answer()
		if !answered {
			e.running.extend()
			return
		}
		if time.Since(r.at) <= o.extraKeep {
			e.spare = &r
		}
	}
	e.running, e.fresh = o.startExtra(ctx, args...), true
}

// wait returns the answer if it is there before the grace time is over, and else
// the spare one; done is false when there is neither. The listing goes on then.
// fresh says that the current run asked for the answer.
func (e *extraSource) wait(grace *time.Timer) (r extraReply, fresh, done bool) {
	select {
	case r = <-e.running.reply: // also when the grace time is over
		done = true
	default:
		select {
		case r = <-e.running.reply:
			done = true
		case <-grace.C:
			grace.Reset(0) // over for the other listing as well
		}
	}
	if done {
		e.running = nil
		return r, e.fresh, true
	}
	if e.spare != nil {
		return *e.spare, false, true
	}
	return extraReply{}, false, false
}

// extraListing is one call of an extra listing, running or answered.
type extraListing struct {
	reply    chan extraReply // holds the one answer until it is taken
	cancel   context.CancelCauseFunc
	timer    *time.Timer // ends it; nil before its first limit
	extended bool        // it is in its second run, the last one
}

// startExtra runs one of the extra listings in the background. It outlives the
// run that started it, until its limit.
func (o *Orca) startExtra(ctx context.Context, args ...string) *extraListing {
	ctx, cancel := context.WithCancelCause(context.WithoutCancel(ctx))
	l := &extraListing{reply: make(chan extraReply, 1), cancel: cancel}
	go func() {
		defer cancel(nil)
		out, err := o.cfg.Run(ctx, "orca", args...)
		if cause := context.Cause(ctx); err != nil && cause != nil {
			// Without this the log says only "signal: killed".
			err = fmt.Errorf("%w: %w", cause, err)
		}
		// The wall clock, so that the time a computer sleeps counts too.
		l.reply <- extraReply{out, err, time.Now().Round(0)}
	}()
	return l
}

// limit ends the listing after d, unless it already has its limit.
func (l *extraListing) limit(d time.Duration) {
	if l.timer == nil {
		l.timer = time.AfterFunc(d, func() { l.cancel(fmt.Errorf("no answer in %s", d)) })
	}
}

// extend takes the limit of the run before away, so that limit sets the one of
// this run. It does so once: with more, a listing that never answers would never
// end when the runs follow each other closely.
func (l *extraListing) extend() {
	if !l.extended && l.timer != nil {
		l.extended = true
		l.timer.Stop()
		l.timer = nil
	}
}

// answer takes the answer if there is one.
func (l *extraListing) answer() (r extraReply, ok bool) {
	select {
	case r = <-l.reply:
		return r, true
	default:
		return r, false
	}
}

// workerList is what the pages of the worker listing said.
type workerList struct {
	workers []model.OrcaWorker
	pages   int       // pages read
	all     bool      // every page covers the workers of every run
	scope   orcaScope // what Orca says that it lists, on all pages together
}

// orcaScope is what Orca says that a page of the worker listing covers.
type orcaScope struct {
	Source string `json:"source"` // flag or bound for one run, all for every run
	Run    string `json:"run"`    // that one run
}

// sameAs reports whether two pages list the same: one run is the same run
// whether Orca was told to list it or its terminal is bound to it.
func (s orcaScope) sameAs(t orcaScope) bool {
	one := func(s orcaScope) bool { return s.Run != "" && (s.Source == "flag" || s.Source == "bound") }
	return s == t || (one(s) && one(t) && s.Run == t.Run)
}

// listWorkers reads the worker listing page by page until Orca names no next
// page. On an error it returns what was read before the failure.
func (o *Orca) listWorkers(ctx context.Context) (list workerList, err error) {
	args := o.listArgs("worker-list")
	seen := map[string]bool{}
	cursor := ""
	for {
		pageArgs := args
		if cursor != "" {
			pageArgs = append(args[:len(args):len(args)], "--cursor", cursor)
		}
		page, err := o.workerPage(ctx, pageArgs)
		if err != nil {
			if list.pages > 0 {
				err = fmt.Errorf("page %d: %w", list.pages+1, err)
			}
			return list, fmt.Errorf("orca worker-list: %w", err)
		}
		if page.scope.Source == "" && o.cfg.OrcaRun != "" {
			page.scope.Source = "flag"
			if page.scope.Run == "" {
				page.scope.Run = o.cfg.OrcaRun
			}
		}
		// The list is only as wide as its narrowest page.
		if list.pages == 0 {
			list.scope = page.scope
		} else if !list.scope.sameAs(page.scope) {
			list.scope = orcaScope{Source: model.OrcaScopeMixed}
		}
		list.all = list.scope.Source == "all" && o.cfg.OrcaRun == ""
		list.workers = append(list.workers, page.workers...)
		list.pages++
		next := page.next
		if next == "" {
			return list, nil
		}
		if seen[next] {
			// Following it again would never end.
			return list, fmt.Errorf("orca worker-list: page %d repeats an earlier cursor", list.pages)
		}
		seen[next] = true
		cursor = next
	}
}

// workerPage is one page of the worker listing.
type workerPage struct {
	workers []model.OrcaWorker
	next    string // the cursor of the next page, empty on the last one
	scope   orcaScope
}

// workerPage reads one page of the worker listing.
func (o *Orca) workerPage(ctx context.Context, args []string) (workerPage, error) {
	raw, err := o.cfg.Run(ctx, "orca", args...)
	if err != nil {
		return workerPage{}, withCommandStderr(err)
	}
	return parseOrcaWorkers(raw)
}

// noteTaskFailure logs a task-listing failure once per distinct message: the
// collector runs every five seconds and the same failure would otherwise fill
// the log.
func (o *Orca) noteTaskFailure(msg string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if msg == o.lastTask {
		return
	}
	o.lastTask = msg
	log.Printf("mc: orca: %s (workers are shown without task titles)", msg)
}

// noteActivityFailure logs a worktree-ps failure once per distinct message:
// workers are still returned without per-terminal activity.
func (o *Orca) noteActivityFailure(msg string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if msg == o.lastActivity {
		return
	}
	o.lastActivity = msg
	log.Printf("mc: orca: %s (the last known terminal activity is kept)", msg)
}

// listArgs is the argument list of one of the two orchestration listings. --run is
// added only when the server was told which run to watch.
func (o *Orca) listArgs(list string) []string {
	args := []string{"orchestration", list, "--environment", "local", "--json"}
	if o.cfg.OrcaRun != "" {
		args = append(args, "--run", o.cfg.OrcaRun)
	}
	return args
}

// orcaReply is the envelope every `orca … --json` command prints.
type orcaReply struct {
	OK     bool            `json:"ok"`
	Result json.RawMessage `json:"result"`
	Error  *orcaError      `json:"error"`
}

// orcaError is the error object of an ok:false reply.
type orcaError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

// orcaResult decodes an envelope and returns its result object. ok:false,
// output that is not JSON, and a reply without a result are all errors.
func orcaResult(raw []byte) (json.RawMessage, error) {
	var reply orcaReply
	if err := json.Unmarshal(raw, &reply); err != nil {
		return nil, fmt.Errorf("unparsable output: %w", err)
	}
	if !reply.OK {
		if e := reply.Error; e != nil && (e.Code != "" || e.Message != "") {
			return nil, fmt.Errorf("orca reported ok:false (%s): %s", e.Code, e.Message)
		}
		return nil, errors.New("orca reported ok:false")
	}
	result := bytes.TrimSpace(reply.Result)
	if len(result) == 0 || string(result) == "null" {
		return nil, errors.New("output has no result")
	}
	return result, nil
}

// parseOrcaWorkers reads the rows of one page of `orca orchestration
// worker-list --json`. Unknown fields in a row (outcome, workspace …) are
// ignored. Orca lists only one run when the server's terminal is bound to it,
// even without --run, and says so in the scope.
func parseOrcaWorkers(raw []byte) (workerPage, error) {
	result, err := orcaResult(raw)
	if err != nil {
		return workerPage{}, err
	}
	var payload struct {
		Workers    []model.OrcaWorker `json:"workers"`
		NextCursor string             `json:"nextCursor"`
		Scope      orcaScope          `json:"scope"`
	}
	if err := json.Unmarshal(result, &payload); err != nil {
		return workerPage{}, fmt.Errorf("unparsable workers: %w", err)
	}
	return workerPage{payload.Workers, payload.NextCursor, payload.Scope}, nil
}

// parseOrcaTitles reads the task titles of `orca orchestration task-list
// --json`, keyed by task ID.
func parseOrcaTitles(raw []byte) (map[string]string, error) {
	result, err := orcaResult(raw)
	if err != nil {
		return nil, err
	}
	var payload struct {
		Tasks []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"tasks"`
	}
	if err := json.Unmarshal(result, &payload); err != nil {
		return nil, fmt.Errorf("unparsable tasks: %w", err)
	}
	titles := make(map[string]string, len(payload.Tasks))
	for _, t := range payload.Tasks {
		if t.ID != "" {
			titles[t.ID] = t.Title
		}
	}
	return titles, nil
}

// orcaTerminalActivity is the per-terminal state extracted from
// `orca worktree ps --environment local --agent-wait --json`.
type orcaTerminalActivity struct {
	lastActivity         time.Time
	agentState           string
	agentStateSince      time.Time
	waitingForPermission bool
	turnSeen             bool // a turn has ended in this session
}

// orcaActivity is the answer of `orca worktree ps`, keyed by terminal handle.
type orcaActivity struct {
	byTerminal map[string]orcaTerminalActivity
	truncated  bool // Orca left worktrees out
}

// parseOrcaActivity reads per-terminal activity from `orca worktree ps --json`,
// keyed by terminal handle (worktrees[].agents[].address).
//
// A session that has only been opened is "done" as well: Orca sets that state
// for a session start of Claude and OpenCode, and for a new Antigravity
// conversation. A turn that ended leaves a last message, or says that it was
// interrupted or how it came out; a session start leaves none of these. The
// prompt is no proof: it says what was asked, not that anything was done.
func parseOrcaActivity(raw []byte) (orcaActivity, error) {
	result, err := orcaResult(raw)
	if err != nil {
		return orcaActivity{}, err
	}
	var payload struct {
		Truncated bool `json:"truncated"`
		Worktrees []struct {
			Agents []struct {
				Address        string          `json:"address"`
				State          string          `json:"state"`
				UpdatedAt      int64           `json:"updatedAt"`
				StateStartedAt int64           `json:"stateStartedAt"`
				AgentWait      json.RawMessage `json:"agentWait"`
				LastMessage    string          `json:"lastAssistantMessage"`
				Interrupted    bool            `json:"interrupted"`
				MainAgent      struct {
					Outcome string `json:"outcome"`
				} `json:"mainAgent"`
			} `json:"agents"`
		} `json:"worktrees"`
	}
	if err := json.Unmarshal(result, &payload); err != nil {
		return orcaActivity{}, fmt.Errorf("unparsable worktrees: %w", err)
	}
	byTerminal := make(map[string]orcaTerminalActivity)
	for _, wt := range payload.Worktrees {
		for _, a := range wt.Agents {
			addr := strings.TrimSpace(a.Address)
			if addr == "" {
				continue
			}
			act := orcaTerminalActivity{
				agentState:           normalizeOrcaAgentState(a.State),
				waitingForPermission: isAgentWaitActive(a.AgentWait),
				turnSeen:             a.LastMessage != "" || a.Interrupted || a.MainAgent.Outcome != "",
			}
			if a.UpdatedAt > 0 {
				act.lastActivity = time.UnixMilli(a.UpdatedAt).UTC()
			}
			if a.StateStartedAt > 0 {
				act.agentStateSince = time.UnixMilli(a.StateStartedAt).UTC()
			}
			byTerminal[addr] = act
		}
	}
	return orcaActivity{byTerminal, payload.Truncated}, nil
}

// normalizeOrcaAgentState maps `orca worktree ps --json` agent state values to
// "working" or "idle". In Orca's JSON, an agent whose turn has ended reports
// state "done" (which `orca worktree ps` renders as "idle").
func normalizeOrcaAgentState(s string) string {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case "working":
		return "working"
	case "done", "idle":
		return "idle"
	default:
		return strings.ToLower(strings.TrimSpace(s))
	}
}

// isAgentWaitActive reports whether `agentWait` carries a non-null wait verdict
// (a worker parked at a permission/approval prompt only a human can answer).
func isAgentWaitActive(raw json.RawMessage) bool {
	b := bytes.TrimSpace(raw)
	if len(b) == 0 {
		return false
	}
	switch string(b) {
	case "null", "false", `""`:
		return false
	}
	return true
}

// withCommandStderr adds a failed command's standard error to its error, so a
// stale source says why the command failed and not just "exit status 1".
// Shared by the orca, compute and git collectors.
func withCommandStderr(err error) error {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		if msg := strings.TrimSpace(string(exit.Stderr)); msg != "" {
			return fmt.Errorf("%w: %s", err, msg)
		}
	}
	return err
}
