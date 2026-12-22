package store

import (
	"errors"
	"fmt"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xphox2/orca-mission-control/internal/model"
)

var t0 = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

func testStore() *Store {
	return New([]model.Department{{
		ID:   "engineering",
		Name: "Engineering",
		Roles: []model.Role{
			{ID: "eng-tools", Name: "Tools", RunsOn: "Worker Agent"},
			{ID: "eng-gameplay", Name: "Gameplay Systems", RunsOn: "Worker Agent"},
		},
	}})
}

func startEvent(id, agentID, role, modelName, item, title string, at time.Time) model.Event {
	return model.Event{ID: id, Time: at, Type: model.EvAgentStart, Agent: &model.AgentRef{
		ID: agentID, Role: role, Model: modelName, Item: item, Title: title,
	}}
}

func findAgent(snap model.Snapshot, id string) (model.Agent, bool) {
	for _, a := range snap.Agents {
		if a.ID == id {
			return a, true
		}
	}
	return model.Agent{}, false
}

func roleIDs(snap model.Snapshot, roleID string) []string {
	for _, d := range snap.Departments {
		for _, r := range d.Roles {
			if r.ID == roleID {
				return r.AgentIDs
			}
		}
	}
	return nil
}

func attentionOf(atts []model.Attention, kind string) []model.Attention {
	var out []model.Attention
	for _, a := range atts {
		if a.Kind == kind {
			out = append(out, a)
		}
	}
	return out
}

// a source that never succeeds, or whose last success is
// older than three intervals, is stale and shows up in attention.
func TestApplySourceStatusAndStale(t *testing.T) {
	s := testStore()
	rack := model.Patch{Source: "compute", Compute: &model.ComputeView{Mode: "day", Model: "coder-32b"}}

	if !s.Apply(rack, nil, 10*time.Second, t0) {
		t.Fatal("first apply of a source must change the snapshot")
	}
	snap := s.Snapshot(t0)
	if len(snap.Sources) != 1 {
		t.Fatalf("sources = %d, want 1", len(snap.Sources))
	}
	src := snap.Sources[0]
	if src.Name != "compute" || !src.LastOK.Equal(t0) || src.Stale || src.Error != "" || src.Interval != "10s" {
		t.Fatalf("source = %+v", src)
	}

	boom := errors.New("rack-status: command not found")
	// A failure records the error but does not advance LastOK; two
	// intervals on, the source is still fresh.
	s.Apply(rack, boom, 10*time.Second, t0.Add(20*time.Second))
	snap = s.Snapshot(t0.Add(20 * time.Second))
	src = snap.Sources[0]
	if src.Stale {
		t.Fatal("source stale after two intervals")
	}
	if !src.LastOK.Equal(t0) {
		t.Fatalf("LastOK advanced on failure: %v", src.LastOK)
	}
	if src.Error != boom.Error() {
		t.Fatalf("Error = %q, want %q", src.Error, boom.Error())
	}

	// After three intervals it is stale and appears in attention.
	later := t0.Add(30 * time.Second)
	if !s.Apply(rack, boom, 10*time.Second, later) {
		t.Fatal("stale flip must change the snapshot")
	}
	snap = s.Snapshot(later)
	if !snap.Sources[0].Stale {
		t.Fatal("source not stale after three intervals")
	}
	stale := attentionOf(snap.Attention, "stale")
	if len(stale) != 1 {
		t.Fatalf("stale attention = %d, want 1", len(stale))
	}
	if stale[0].Level != model.LevelWarn || !strings.Contains(stale[0].Text, "compute") || !strings.Contains(stale[0].Text, boom.Error()) {
		t.Fatalf("stale attention = %+v", stale[0])
	}

	// The same failure again changes nothing.
	if s.Apply(rack, boom, 10*time.Second, later.Add(10*time.Second)) {
		t.Fatal("repeated identical failure must not change the snapshot")
	}
	// A later success clears the error.
	if !s.Apply(rack, nil, 10*time.Second, later.Add(40*time.Second)) {
		t.Fatal("recovery must change the snapshot")
	}
	snap = s.Snapshot(later.Add(40 * time.Second))
	if snap.Sources[0].Error != "" || snap.Sources[0].Stale {
		t.Fatalf("source still broken after success: %+v", snap.Sources[0])
	}
	// A collector that succeeds again only moves its last-success time: that
	// is an age, not a change. The server republishes the snapshot every few
	// seconds anyway, so the browser keeps seeing fresh ages.
	if s.Apply(rack, nil, 10*time.Second, later.Add(50*time.Second)) {
		t.Fatal("a successful run that only moves the last-success time must not change the snapshot")
	}
	snap = s.Snapshot(later.Add(50 * time.Second))
	if !snap.Sources[0].LastOK.Equal(later.Add(50 * time.Second)) {
		t.Fatalf("LastOK = %v, want the time of the last success", snap.Sources[0].LastOK)
	}

	// A source that never succeeded is stale from the start.
	s2 := testStore()
	s2.Apply(model.Patch{Source: "orca"}, errors.New("no orca"), 5*time.Second, t0)
	snap = s2.Snapshot(t0)
	if !snap.Sources[0].Stale {
		t.Fatal("never-succeeded source should be stale")
	}
	if len(attentionOf(snap.Attention, "stale")) != 1 {
		t.Fatalf("never-succeeded source missing from attention: %+v", snap.Attention)
	}
}

// The first run of a source is a change; the runs after it only move the
// last-success time until something real changes.
func TestSourceStatusChangeDetection(t *testing.T) {
	s := testStore()
	rack := model.Patch{Source: "compute", Compute: &model.ComputeView{Mode: "day", Model: "coder-32b"}}
	if !s.Apply(rack, nil, 30*time.Second, t0) {
		t.Fatal("the first run of a source must change the snapshot")
	}
	if s.Apply(rack, nil, 30*time.Second, t0.Add(time.Second)) {
		t.Fatal("a successful run must not change the snapshot")
	}
	if s.Apply(rack, nil, 30*time.Second, t0.Add(2*time.Second)) {
		t.Fatal("a successful run must not change the snapshot")
	}
	// A failure is a change; the same failure again is not.
	boom := errors.New("rack-status: command not found")
	if !s.Apply(rack, boom, 30*time.Second, t0.Add(3*time.Second)) {
		t.Fatal("the first failure must change the snapshot")
	}
	if s.Apply(rack, boom, 30*time.Second, t0.Add(4*time.Second)) {
		t.Fatal("the same failure again must not change the snapshot")
	}
}

// Merging: agent.start creates the agent,
// state events set the state, output sets lastOutput, spend adds tokens.
func TestAgentLifecycleFromEvents(t *testing.T) {
	s := testStore()
	long := strings.Repeat("a", 100) + "TAIL" + strings.Repeat("b", 100) // 204 chars
	want := strings.Repeat("a", 96) + "TAIL" + strings.Repeat("b", 100)  // last 200 chars
	events := []model.Event{
		startEvent("e1", "a1", "eng-tools", "local/coder-32b", "T-1", "Sort the list", t0),
		{ID: "e2", Time: t0.Add(time.Minute), Type: model.EvAgentOutput, Agent: &model.AgentRef{ID: "a1"}, Text: long},
		{ID: "e3", Time: t0.Add(2 * time.Minute), Type: model.EvAgentState, Agent: &model.AgentRef{ID: "a1"}, State: model.StateReviewing},
		{ID: "e4", Time: t0.Add(3 * time.Minute), Type: model.EvSpend, Agent: &model.AgentRef{ID: "a1"}, Tokens: 1000},
		{ID: "e5", Time: t0.Add(4 * time.Minute), Type: model.EvAgentDone, Agent: &model.AgentRef{ID: "a1"}, State: model.StateDone},
		{ID: "e6", Time: t0.Add(4*time.Minute + 10*time.Second), Type: model.EvNote, Text: "Batch started"},
		{ID: "e7", Time: t0.Add(4*time.Minute + 15*time.Second), Type: model.EvAgentState, Agent: &model.AgentRef{ID: "a2"}, State: model.StateBlocked},
	}
	at := t0.Add(4*time.Minute + 20*time.Second)
	if !s.Apply(model.Patch{Source: "events", Events: events}, nil, time.Second, at) {
		t.Fatal("events must change the snapshot")
	}
	snap := s.Snapshot(at)

	a1, ok := findAgent(snap, "a1")
	if !ok {
		t.Fatal("agent a1 missing")
	}
	if a1.Role != "eng-tools" || a1.Model != "local/coder-32b" || a1.Item != "T-1" || a1.Title != "Sort the list" {
		t.Fatalf("agent a1 = %+v", a1)
	}
	if a1.State != model.StateDone {
		t.Fatalf("a1 state = %q, want done", a1.State)
	}
	if !a1.Started.Equal(t0) {
		t.Fatalf("a1 started = %v, want %v", a1.Started, t0)
	}
	if !a1.Updated.Equal(t0.Add(4 * time.Minute)) {
		t.Fatalf("a1 updated = %v, want the last agent event", a1.Updated)
	}
	if a1.LastOutput != want {
		t.Fatalf("a1 lastOutput = %q, want the last 200 characters", a1.LastOutput)
	}
	if a1.Tokens != 1000 {
		t.Fatalf("a1 tokens = %d, want 1000", a1.Tokens)
	}

	// An event about an unknown agent ID creates the agent with what is known.
	a2, ok := findAgent(snap, "a2")
	if !ok {
		t.Fatal("agent a2 missing")
	}
	if a2.State != model.StateBlocked || a2.Role != "" || !a2.Updated.Equal(t0.Add(4*time.Minute+15*time.Second)) {
		t.Fatalf("agent a2 = %+v", a2)
	}

	// Feed: newest first, no agent.output events.
	if len(snap.Feed) != 6 {
		t.Fatalf("feed = %d events, want 6 (output excluded)", len(snap.Feed))
	}
	wantOrder := []string{"e7", "e6", "e5", "e4", "e3", "e1"}
	for i, id := range wantOrder {
		if snap.Feed[i].ID != id {
			t.Fatalf("feed[%d] = %s, want %s", i, snap.Feed[i].ID, id)
		}
	}

	// Roster: a1 finished 20 seconds ago, so it stays for 30 seconds.
	if got := roleIDs(snap, "eng-tools"); len(got) != 1 || got[0] != "a1" {
		t.Fatalf("roster eng-tools = %v", got)
	}
}

// The events collector re-delivers the whole log when the log file was
// replaced or truncated: an event whose ID was already applied must be
// ignored, so feed entries, tokens and spend never double.
func TestEventDedupeByID(t *testing.T) {
	s := testStore()
	events := []model.Event{
		startEvent("e1", "a1", "eng-tools", "local/coder-32b", "", "", t0),
		{ID: "e2", Time: t0.Add(time.Minute), Type: model.EvSpend, Agent: &model.AgentRef{ID: "a1"}, Tokens: 500},
	}
	at := t0.Add(2 * time.Minute)
	if !s.Apply(model.Patch{Source: "events", Events: events}, nil, time.Second, at) {
		t.Fatal("first delivery must change the snapshot")
	}

	// The whole log again: nothing new, nothing doubled, nothing changed.
	if s.Apply(model.Patch{Source: "events", Events: events}, nil, time.Second, at) {
		t.Fatal("re-delivered events must not change anything")
	}
	snap := s.Snapshot(at)
	if len(snap.Feed) != 2 {
		t.Fatalf("feed = %d events, want 2", len(snap.Feed))
	}
	if a1, _ := findAgent(snap, "a1"); a1.Tokens != 500 {
		t.Fatalf("tokens = %d, want 500 (spend must not double)", a1.Tokens)
	}

	// A partial overlap: the old event is ignored, the new one applies.
	overlap := []model.Event{events[0], {ID: "e3", Time: at, Type: model.EvNote, Text: "new"}}
	if !s.Apply(model.Patch{Source: "events", Events: overlap}, nil, time.Second, at) {
		t.Fatal("a new event within an overlap must change the snapshot")
	}
	snap = s.Snapshot(at)
	if len(snap.Feed) != 3 {
		t.Fatalf("feed = %d events, want 3", len(snap.Feed))
	}
	if a1, _ := findAgent(snap, "a1"); a1.Tokens != 500 {
		t.Fatalf("tokens = %d, want 500", a1.Tokens)
	}
}

// Feed: all events except agent.output, newest first, capped at
// model.FeedLimit.
func TestFeedOrderAndCap(t *testing.T) {
	s := testStore()
	var events []model.Event
	for i := 0; i < 500; i++ {
		typ := model.EvNote
		if i%3 == 0 {
			typ = model.EvAgentOutput
		}
		events = append(events, model.Event{
			ID: fmt.Sprintf("e%03d", i), Time: t0.Add(time.Duration(i) * time.Second),
			Type: typ, Text: fmt.Sprintf("line %d", i),
		})
	}
	at := t0.Add(600 * time.Second)
	s.Apply(model.Patch{Source: "events", Events: events}, nil, time.Second, at)
	snap := s.Snapshot(at)

	if len(snap.Feed) != model.FeedLimit {
		t.Fatalf("feed = %d events, want %d", len(snap.Feed), model.FeedLimit)
	}
	// e499 is a note (newest); e498 is an output event and must be skipped.
	if snap.Feed[0].ID != "e499" || snap.Feed[1].ID != "e497" {
		t.Fatalf("feed head = %s, %s; want e499, e497", snap.Feed[0].ID, snap.Feed[1].ID)
	}
	for _, e := range snap.Feed {
		if e.Type == model.EvAgentOutput {
			t.Fatalf("feed contains an agent.output event %s", e.ID)
		}
	}
}

// an Orca row with liveness exited and state failed
// turns a working agent failed and raises attention.
func TestOrcaMerge(t *testing.T) {
	s := testStore()
	s.Apply(model.Patch{Source: "events", Events: []model.Event{
		startEvent("e1", "w1", "eng-tools", "", "T-1", "Original", t0),
	}}, nil, time.Second, t0)

	// Orca reports the same dispatch running, with a joined title.
	rows := []model.OrcaWorker{{DispatchID: "w1", TaskID: "task1", State: "running", Liveness: "running", Title: "Orca title"}}
	if !s.Apply(model.Patch{Source: "orca", Orca: rows}, nil, 5*time.Second, t0.Add(time.Second)) {
		t.Fatal("orca merge must change the snapshot")
	}
	snap := s.Snapshot(t0.Add(time.Second))
	a, _ := findAgent(snap, "w1")
	if a.OrcaState != "running" || a.Liveness != "running" {
		t.Fatalf("w1 orca fields = %+v", a)
	}
	if a.Title != "Original" {
		t.Fatalf("w1 title = %q; Orca must not replace an existing title", a.Title)
	}

	// The same list again changes nothing (same instant: the merge itself
	// is idempotent; only a later lastOK would show up).
	if s.Apply(model.Patch{Source: "orca", Orca: rows}, nil, 5*time.Second, t0.Add(time.Second)) {
		t.Fatal("identical orca list must not change the snapshot")
	}

	// Orca fills the title when the agent has none.
	s.Apply(model.Patch{Source: "events", Events: []model.Event{
		startEvent("e2", "w2", "", "", "", "", t0),
	}}, nil, time.Second, t0)
	rows2 := []model.OrcaWorker{
		rows[0],
		{DispatchID: "w2", TaskID: "task2", State: "running", Liveness: "running", Title: "Second"},
	}
	s.Apply(model.Patch{Source: "orca", Orca: rows2}, nil, 5*time.Second, t0.Add(3*time.Second))
	snap = s.Snapshot(t0.Add(3 * time.Second))
	if a, _ := findAgent(snap, "w2"); a.Title != "Second" {
		t.Fatalf("w2 title = %q, want the Orca title", a.Title)
	}

	// w1 exits with a failed Orca state: the working agent becomes failed.
	now := t0.Add(10 * time.Second)
	rows3 := []model.OrcaWorker{{DispatchID: "w1", TaskID: "task1", State: "failed", Liveness: "exited"}}
	if !s.Apply(model.Patch{Source: "orca", Orca: rows3}, nil, 5*time.Second, now) {
		t.Fatal("orca exit must change the snapshot")
	}
	snap = s.Snapshot(now)
	a, _ = findAgent(snap, "w1")
	if a.State != model.StateFailed {
		t.Fatalf("w1 state = %q, want failed", a.State)
	}
	if a.OrcaState != "failed" || a.Liveness != "exited" || !a.Updated.Equal(now) {
		t.Fatalf("w1 after exit = %+v", a)
	}
	failed := attentionOf(snap.Attention, "agent")
	if len(failed) != 1 || failed[0].Level != model.LevelFail {
		t.Fatalf("attention = %+v, want one fail agent entry", snap.Attention)
	}

	// An Orca worker with no matching agent is shown as an agent with an
	// empty role; exited+succeeded settles it as done.
	now2 := now.Add(time.Second)
	rows4 := append(rows3, model.OrcaWorker{DispatchID: "w3", TaskID: "task3", State: "succeeded", Liveness: "exited", Title: "Done task"})
	s.Apply(model.Patch{Source: "orca", Orca: rows4}, nil, 5*time.Second, now2)
	snap = s.Snapshot(now2)
	w3, ok := findAgent(snap, "w3")
	if !ok {
		t.Fatal("orca-only worker missing")
	}
	if w3.Role != "" || w3.State != model.StateDone || w3.OrcaState != "succeeded" || w3.Title != "Done task" {
		t.Fatalf("w3 = %+v", w3)
	}
	if len(attentionOf(snap.Attention, "agent")) != 1 {
		t.Fatalf("attention = %+v, want only the failed w1", snap.Attention)
	}
}

// An Orca worker with no matching agent has no history, so the store knows
// nothing about when it ran. It must not be shown as a fresh failure: the
// attention list is for things that need attention now.
func TestOrcaOnlyWorkerDoesNotRaiseAFreshFailure(t *testing.T) {
	s := testStore()
	now := t0
	rows := []model.OrcaWorker{
		{DispatchID: "w1", TaskID: "task1", State: "failed", Liveness: "exited"},
		{DispatchID: "w2", TaskID: "task2", State: "stopped", Liveness: "exited"},
		{DispatchID: "w3", TaskID: "task3", State: "ready", Liveness: "live"},
	}
	s.Apply(model.Patch{Source: "orca", Orca: rows}, nil, 5*time.Second, now)
	snap := s.Snapshot(now)

	if len(attentionOf(snap.Attention, "agent")) != 0 {
		t.Fatalf("orca-only workers raised attention: %+v", snap.Attention)
	}
	for _, id := range []string{"w1", "w2", "w3"} {
		a, ok := findAgent(snap, id)
		if !ok {
			t.Fatalf("orca-only worker %s missing", id)
		}
		if !a.Updated.IsZero() {
			t.Errorf("%s updated = %v, want the unknown time", id, a.Updated)
		}
	}
	// The state still says what Orca said: an exited worker that failed is
	// failed, a live worker is working.
	if w1, _ := findAgent(snap, "w1"); w1.State != model.StateFailed || w1.OrcaState != "failed" {
		t.Errorf("w1 = %+v", w1)
	}
	if w3, _ := findAgent(snap, "w3"); w3.State != model.StateWorking || w3.OrcaState != "ready" {
		t.Errorf("w3 = %+v, want a live worker shown as working", w3)
	}

	// An event about the worker gives it a time and a state. Orca then says
	// the worker exited, which settles the working agent as failed — and a
	// fresh failure does need attention.
	s.Apply(model.Patch{Source: "events", Events: []model.Event{
		startEvent("e1", "w1", "eng-tools", "", "", "the worker", now),
	}}, nil, time.Second, now)
	s.Apply(model.Patch{Source: "orca", Orca: rows}, nil, 5*time.Second, now.Add(time.Second))
	snap = s.Snapshot(now.Add(time.Second))
	w1, _ := findAgent(snap, "w1")
	if w1.State != model.StateFailed {
		t.Fatalf("w1 state = %q, want failed", w1.State)
	}
	if !w1.Updated.Equal(now.Add(time.Second)) {
		t.Fatalf("w1 updated = %v, want the moment Orca reported the exit", w1.Updated)
	}
	fresh := attentionOf(snap.Attention, "agent")
	if len(fresh) != 1 || fresh[0].Level != model.LevelFail {
		t.Fatalf("attention = %+v, want one fail entry for w1", snap.Attention)
	}
}

// Roster: agents of a role that are not finished, plus those
// finished within finishedWindow (30 seconds), newest first.
func TestRoster(t *testing.T) {
	s := testStore()
	events := []model.Event{
		startEvent("e1", "a1", "eng-tools", "", "", "active", t0),
		startEvent("e2", "a2", "eng-tools", "", "", "recent", t0.Add(-time.Hour)),
		{ID: "e3", Time: t0.Add(-15 * time.Second), Type: model.EvAgentDone, Agent: &model.AgentRef{ID: "a2"}, State: model.StateDone},
		startEvent("e4", "a3", "eng-tools", "", "", "old", t0.Add(-3*time.Hour)),
		{ID: "e5", Time: t0.Add(-45 * time.Second), Type: model.EvAgentDone, Agent: &model.AgentRef{ID: "a3"}, State: model.StateDone},
		startEvent("e6", "a4", "eng-tools", "", "", "blocked-one", t0.Add(-40*time.Minute)),
		{ID: "e7", Time: t0.Add(-30 * time.Minute), Type: model.EvAgentState, Agent: &model.AgentRef{ID: "a4"}, State: model.StateBlocked},
		startEvent("e8", "a5", "eng-gameplay", "", "", "other", t0),
	}
	s.Apply(model.Patch{Source: "events", Events: events}, nil, time.Second, t0)
	snap := s.Snapshot(t0)

	// a1 (working), a4 (blocked/stuck) are not finished; a2 finished 15 seconds
	// ago, within the 30s window; a3 finished 45 seconds ago and drops off.
	// Newest first by updated time.
	want := []string{"a1", "a2", "a4"}
	got := roleIDs(snap, "eng-tools")
	if len(got) != len(want) {
		t.Fatalf("roster = %v, want %v", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("roster = %v, want %v", got, want)
		}
	}
	if got := roleIDs(snap, "eng-gameplay"); len(got) != 1 || got[0] != "a5" {
		t.Fatalf("roster eng-gameplay = %v", got)
	}
}

// Attention: a question needs attention until an answered event
// whose Ref names it arrives.
func TestQuestionAttention(t *testing.T) {
	s := testStore()
	s.Apply(model.Patch{Source: "events", Events: []model.Event{
		{ID: "q1", Time: t0, Type: model.EvQuestion, Text: "Which database?"},
	}}, nil, time.Second, t0)
	snap := s.Snapshot(t0)
	q := attentionOf(snap.Attention, "question")
	if len(q) != 1 {
		t.Fatalf("attention = %+v, want one question", snap.Attention)
	}
	if q[0].Level != model.LevelWarn || q[0].Text != "Which database?" || q[0].Ref != "q1" || !q[0].Since.Equal(t0) {
		t.Fatalf("question attention = %+v", q[0])
	}

	s.Apply(model.Patch{Source: "events", Events: []model.Event{
		{ID: "ans1", Time: t0.Add(time.Minute), Type: model.EvAnswered, Ref: "q1"},
	}}, nil, time.Second, t0.Add(time.Minute))
	snap = s.Snapshot(t0.Add(time.Minute))
	if len(attentionOf(snap.Attention, "question")) != 0 {
		t.Fatalf("answered question still needs attention: %+v", snap.Attention)
	}
}

// Attention: failed, blocked and silent agents, the newest build,
// and a long-held editor lock; sorted most severe then oldest first.
func TestAttentionAgentsBuildLock(t *testing.T) {
	s := testStore()
	now := t0
	events := []model.Event{
		startEvent("e1", "ok", "eng-tools", "", "", "fine", now.Add(-2*time.Minute)),
		startEvent("e2", "silent", "eng-tools", "", "", "Quiet work", now.Add(-11*time.Minute)),
		{ID: "e3", Time: now.Add(-45 * time.Second), Type: model.EvAgentDone, Agent: &model.AgentRef{ID: "oldfail"}, State: model.StateFailed},
		{ID: "e4", Time: now.Add(-20 * time.Second), Type: model.EvAgentDone, Agent: &model.AgentRef{ID: "newfail", Title: "Broke it"}, State: model.StateFailed},
		{ID: "e5", Time: now.Add(-2 * time.Minute), Type: model.EvAgentState, Agent: &model.AgentRef{ID: "blk"}, State: model.StateBlocked},
		{ID: "e6", Time: now.Add(-10 * time.Second), Type: model.EvBuild, Level: model.LevelFail, Text: "go test ./... failed"},
		{ID: "e7", Time: now.Add(-31 * time.Minute), Type: model.EvEditorLock, Agent: &model.AgentRef{ID: "lead"}},
	}
	s.Apply(model.Patch{Source: "events", Events: events}, nil, time.Second, now)
	// "silent" has real Orca terminal activity older than silentAfter (11m);
	// "ok" has recent Orca activity (30s ago) and must not be flagged.
	s.Apply(model.Patch{Source: "orca", Orca: []model.OrcaWorker{
		{DispatchID: "ok", TaskID: "t-ok", State: "ready", Liveness: "live", ActivityRead: true, TerminalListed: true, LastActivity: now.Add(-30 * time.Second), AgentState: "working"},
		{DispatchID: "silent", TaskID: "t-silent", State: "ready", Liveness: "live", ActivityRead: true, TerminalListed: true, LastActivity: now.Add(-11 * time.Minute), AgentState: "working"},
	}}, nil, 5*time.Second, now)
	snap := s.Snapshot(now)

	// Most severe first (fail before warn), then oldest first.
	type wantEntry struct {
		level, kind, text string
	}
	want := []wantEntry{
		{model.LevelFail, "agent", "agent newfail failed: Broke it"},
		{model.LevelFail, "build", "go test ./... failed"},
		{model.LevelWarn, "lock", "editor locked by lead for 31m"},
		{model.LevelWarn, "agent", "agent silent silent for 11m: Quiet work"},
		{model.LevelWarn, "agent", "agent blk blocked"},
	}
	if len(snap.Attention) != len(want) {
		t.Fatalf("attention = %+v, want %d entries", snap.Attention, len(want))
	}
	for i, w := range want {
		got := snap.Attention[i]
		if got.Level != w.level || got.Kind != w.kind || got.Text != w.text {
			t.Fatalf("attention[%d] = %+v, want %+v", i, got, w)
		}
	}
	// The agent that failed 45 seconds ago is outside the 30s window.
	if len(attentionOf(snap.Attention, "agent")) != 3 {
		t.Fatalf("stale failure still raising attention: %+v", snap.Attention)
	}

	// The lock is freed and the build passes: both entries clear.
	at := now.Add(time.Minute)
	s.Apply(model.Patch{Source: "events", Events: []model.Event{
		{ID: "e8", Time: at, Type: model.EvEditorFree, Agent: &model.AgentRef{ID: "lead"}},
		{ID: "e9", Time: at, Type: model.EvBuild, Level: model.LevelPass, Text: "all green"},
	}}, nil, time.Second, at)
	snap = s.Snapshot(at)
	if len(attentionOf(snap.Attention, "lock")) != 0 || len(attentionOf(snap.Attention, "build")) != 0 {
		t.Fatalf("lock or build attention not cleared: %+v", snap.Attention)
	}
}

// the pipeline view carries the git fields plus the 10 newest
// review texts and the newest build.
func TestPipelineReviewsAndBuild(t *testing.T) {
	s := testStore()
	git := &model.PipelineView{
		Branch: "phase-0a-mission-control", Head: "abc1234", Subject: "Add store",
		Dirty: 2, PRNumber: 7, PRTitle: "Settings page", PRURL: "https://example.invalid/pr/7",
		PRState: "OPEN", Checks: "pass",
	}
	s.Apply(model.Patch{Source: "git", Pipeline: git}, nil, 15*time.Second, t0)

	var events []model.Event
	for i := 1; i <= 12; i++ {
		events = append(events, model.Event{
			ID: fmt.Sprintf("r%d", i), Time: t0.Add(time.Duration(i) * time.Minute),
			Type: model.EvReview, Text: fmt.Sprintf("review %d", i), Level: model.LevelPass,
		})
	}
	events = append(events,
		model.Event{ID: "b1", Time: t0.Add(20 * time.Minute), Type: model.EvBuild, Level: model.LevelFail, Text: "first build failed"},
		model.Event{ID: "b2", Time: t0.Add(21 * time.Minute), Type: model.EvBuild, Level: model.LevelPass, Text: "second build passed"},
	)
	at := t0.Add(22 * time.Minute)
	s.Apply(model.Patch{Source: "events", Events: events}, nil, time.Second, at)
	snap := s.Snapshot(at)

	p := snap.Pipeline
	if p.Branch != git.Branch || p.Head != git.Head || p.Subject != git.Subject || p.Dirty != git.Dirty ||
		p.PRNumber != git.PRNumber || p.PRTitle != git.PRTitle || p.PRURL != git.PRURL ||
		p.PRState != git.PRState || p.Checks != git.Checks {
		t.Fatalf("pipeline = %+v, want the git fields", p)
	}
	if len(p.Reviews) != 10 {
		t.Fatalf("reviews = %d, want 10", len(p.Reviews))
	}
	for i, r := range p.Reviews {
		want := fmt.Sprintf("review %d", 12-i)
		if r != want {
			t.Fatalf("reviews[%d] = %q, want %q (newest first)", i, r, want)
		}
	}
	if p.LastBuild != "second build passed" || p.BuildLevel != model.LevelPass {
		t.Fatalf("build = %q/%q, want the newest build", p.LastBuild, p.BuildLevel)
	}
}

// The compute rack and the spend table.
func TestComputeSlotsAndSpend(t *testing.T) {
	s := testStore()
	s.SetProject(model.ProjectInfo{ComputeSlots: 5, ComputeBudget: 3000000})
	events := []model.Event{
		startEvent("e1", "w1", "eng-tools", "local/coder-32b", "", "", t0),
		{ID: "e2", Time: t0, Type: model.EvSpend, Agent: &model.AgentRef{ID: "w1"}, Tokens: 1500000},
		startEvent("e3", "w2", "eng-gameplay", "local/coder-32b", "", "", t0),
		{ID: "e4", Time: t0, Type: model.EvSpend, Agent: &model.AgentRef{ID: "w2"}, Tokens: 500000},
		startEvent("e5", "w3", "eng-tools", "minimax/m3", "", "", t0),
		{ID: "e6", Time: t0, Type: model.EvSpend, Agent: &model.AgentRef{ID: "w3"}, Tokens: 999},
		startEvent("e7", "w4", "eng-tools", "local/coder-32b", "", "", t0.Add(-time.Hour)),
		{ID: "e8", Time: t0.Add(-time.Hour), Type: model.EvAgentDone, Agent: &model.AgentRef{ID: "w4"}, State: model.StateDone},
		{ID: "e9", Time: t0.Add(-time.Hour), Type: model.EvSpend, Agent: &model.AgentRef{ID: "w4"}, Tokens: 777},
	}
	s.Apply(model.Patch{Source: "events", Events: events}, nil, time.Second, t0)
	s.Apply(model.Patch{Source: "compute", Compute: &model.ComputeView{Mode: "day", Model: "coder-32b"}}, nil, 30*time.Second, t0)
	snap := s.Snapshot(t0)

	g := snap.Compute
	if g.Mode != "day" || g.Model != "coder-32b" {
		t.Fatalf("compute = %+v", g)
	}
	// w1 and w2 are working on local models; w3 is on another model and
	// w4 has finished.
	if g.SlotsUsed != 2 || g.SlotsTotal != 5 {
		t.Fatalf("slots = %d/%d, want 2/5", g.SlotsUsed, g.SlotsTotal)
	}
	if g.ContextUsed != 2000000 || g.ContextBudget != 3000000 {
		t.Fatalf("context = %d/%d, want 2000000/3000000", g.ContextUsed, g.ContextBudget)
	}

	// Spend: per model, agents ever started and their summed tokens,
	// largest first. w4 counts even though it finished.
	if len(snap.Spend) != 2 {
		t.Fatalf("spend = %+v, want two rows", snap.Spend)
	}
	top, second := snap.Spend[0], snap.Spend[1]
	if top.Model != "local/coder-32b" || top.Sessions != 3 || top.Tokens != 2000777 {
		t.Fatalf("spend[0] = %+v", top)
	}
	if second.Model != "minimax/m3" || second.Sessions != 1 || second.Tokens != 999 {
		t.Fatalf("spend[1] = %+v", second)
	}
}

// Editor lock: set by editor.lock, cleared by editor.free.
func TestEditorLock(t *testing.T) {
	s := testStore()
	s.Apply(model.Patch{Source: "events", Events: []model.Event{
		{ID: "l1", Time: t0, Type: model.EvEditorLock, Agent: &model.AgentRef{ID: "lead", Role: "executive"}, Text: "building the level"},
	}}, nil, time.Second, t0)
	snap := s.Snapshot(t0)
	if snap.EditorLock == nil {
		t.Fatal("editor lock missing")
	}
	if snap.EditorLock.AgentID != "lead" || !snap.EditorLock.Since.Equal(t0) || snap.EditorLock.Text != "building the level" {
		t.Fatalf("lock = %+v", snap.EditorLock)
	}
	if a, ok := findAgent(snap, "lead"); !ok || a.Role != "executive" {
		t.Fatalf("lock holder agent = %+v, ok=%v", a, ok)
	}

	s.Apply(model.Patch{Source: "events", Events: []model.Event{
		{ID: "l2", Time: t0.Add(time.Minute), Type: model.EvEditorFree, Agent: &model.AgentRef{ID: "lead"}},
	}}, nil, time.Second, t0.Add(time.Minute))
	snap = s.Snapshot(t0.Add(time.Minute))
	if snap.EditorLock != nil {
		t.Fatalf("lock not cleared: %+v", snap.EditorLock)
	}
}

// Attention: a tracker item with status blocked.
func TestTrackerBlockedAttention(t *testing.T) {
	s := testStore()
	none := []string{} // a missing list would be sent as an empty one
	tv := &model.TrackerView{
		Phases: []model.TrackerNode{{
			ID: "P", Title: "A phase", Evidence: none, BlockedBy: none,
			Children: []model.TrackerNode{{
				ID: "T", Title: "A group", Evidence: none, BlockedBy: none,
				Children: []model.TrackerNode{{
					ID: "T-4", Title: "Fourth item",
					Status: "blocked", BlockedBy: []string{"T-2"}, Evidence: none, Children: []model.TrackerNode{},
				}},
			}},
		}},
		Stages: map[string]int{"blocked": 1},
		Ledger: []model.LedgerLine{},
	}
	s.Apply(model.Patch{Source: "tracker", Tracker: tv}, nil, 2*time.Second, t0)
	snap := s.Snapshot(t0)

	b := attentionOf(snap.Attention, "blocked")
	if len(b) != 1 {
		t.Fatalf("attention = %+v, want one blocked entry", snap.Attention)
	}
	if b[0].Level != model.LevelWarn || b[0].Ref != "T-4" {
		t.Fatalf("blocked attention = %+v", b[0])
	}
	for _, want := range []string{"T-4", "Fourth item", "T-2"} {
		if !strings.Contains(b[0].Text, want) {
			t.Fatalf("blocked text %q does not mention %q", b[0].Text, want)
		}
	}
	// The tracker view itself is stored unchanged.
	if !reflect.DeepEqual(snap.Tracker, *tv) {
		t.Fatal("tracker view was modified")
	}
}

// Apply reports whether the browser would see a difference.
func TestChangedFlag(t *testing.T) {
	s := testStore()
	tracker := &model.TrackerView{Done: 1, Total: 2}
	if !s.Apply(model.Patch{Source: "tracker", Tracker: tracker}, nil, 2*time.Second, t0) {
		t.Fatal("first tracker apply must change the snapshot")
	}
	if s.Apply(model.Patch{Source: "tracker", Tracker: tracker}, nil, 2*time.Second, t0) {
		t.Fatal("identical tracker apply must not change the snapshot")
	}
	moved := &model.TrackerView{Done: 2, Total: 2}
	if !s.Apply(model.Patch{Source: "tracker", Tracker: moved}, nil, 2*time.Second, t0.Add(time.Second)) {
		t.Fatal("changed tracker must change the snapshot")
	}

	// A collector error appears, then repeats silently.
	gitErr := model.Patch{Source: "git"}
	if !s.Apply(gitErr, errors.New("gh: no pull request"), 15*time.Second, t0.Add(2*time.Second)) {
		t.Fatal("first collector error must change the snapshot")
	}
	if s.Apply(gitErr, errors.New("gh: no pull request"), 15*time.Second, t0.Add(2*time.Second)) {
		t.Fatal("repeated identical error must not change the snapshot")
	}

	// New events change; duplicates do not.
	note := model.Event{ID: "n1", Time: t0, Type: model.EvNote, Text: "hello"}
	if !s.Apply(model.Patch{Source: "events", Events: []model.Event{note}}, nil, time.Second, t0.Add(3*time.Second)) {
		t.Fatal("new event must change the snapshot")
	}
	if s.Apply(model.Patch{Source: "events", Events: []model.Event{note}}, nil, time.Second, t0.Add(3*time.Second)) {
		t.Fatal("duplicate event must not change the snapshot")
	}

	// Compute mode and model.
	rack := model.Patch{Source: "compute", Compute: &model.ComputeView{Mode: "night", Model: "fast-model"}}
	if !s.Apply(rack, nil, 30*time.Second, t0.Add(4*time.Second)) {
		t.Fatal("compute patch must change the snapshot")
	}
	if s.Apply(rack, nil, 30*time.Second, t0.Add(4*time.Second)) {
		t.Fatal("identical compute patch must not change the snapshot")
	}

	// The Orca worker list.
	rows := []model.OrcaWorker{{DispatchID: "x1", State: "running", Liveness: "running"}}
	if !s.Apply(model.Patch{Source: "orca", Orca: rows}, nil, 5*time.Second, t0.Add(5*time.Second)) {
		t.Fatal("orca list must change the snapshot")
	}
	if s.Apply(model.Patch{Source: "orca", Orca: rows}, nil, 5*time.Second, t0.Add(5*time.Second)) {
		t.Fatal("identical orca list must not change the snapshot")
	}
}

// A snapshot must not alias the live store: later applies cannot rewrite
// what an earlier snapshot handed to the hub or the API.
func TestSnapshotIsolation(t *testing.T) {
	s := testStore()
	s.Apply(model.Patch{Source: "events", Events: []model.Event{
		startEvent("e1", "a1", "eng-tools", "local/x", "", "", t0),
	}}, nil, time.Second, t0)
	snap1 := s.Snapshot(t0)

	s.Apply(model.Patch{Source: "events", Events: []model.Event{
		{ID: "e2", Time: t0.Add(time.Minute), Type: model.EvAgentDone, Agent: &model.AgentRef{ID: "a1"}, State: model.StateDone},
		{ID: "e3", Time: t0.Add(time.Minute), Type: model.EvSpend, Agent: &model.AgentRef{ID: "a1"}, Tokens: 42},
	}}, nil, time.Second, t0.Add(time.Minute))

	a1, _ := findAgent(snap1, "a1")
	if a1.State != model.StateWorking || a1.Tokens != 0 {
		t.Fatalf("first snapshot was rewritten by a later apply: %+v", a1)
	}
	if len(snap1.Feed) != 1 {
		t.Fatalf("first snapshot feed = %d, want 1", len(snap1.Feed))
	}
	snap2 := s.Snapshot(t0.Add(time.Minute))
	a1, _ = findAgent(snap2, "a1")
	if a1.State != model.StateDone || a1.Tokens != 42 {
		t.Fatalf("second snapshot missed the updates: %+v", a1)
	}
	if len(snap2.Feed) != 3 {
		t.Fatalf("second snapshot feed = %d, want 3", len(snap2.Feed))
	}
}

// An empty store still produces a valid snapshot (the browser must be able
// to render its empty state).
func TestEmptySnapshot(t *testing.T) {
	s := New([]model.Department{{ID: "executive", Name: "Executive", Roles: []model.Role{{ID: "executive", Name: "Executive"}}}})
	snap := s.Snapshot(t0)
	if !snap.GeneratedAt.Equal(t0) {
		t.Fatalf("GeneratedAt = %v", snap.GeneratedAt)
	}
	if len(snap.Sources) != 0 || len(snap.Agents) != 0 || len(snap.Feed) != 0 ||
		snap.EditorLock != nil || len(snap.Attention) != 0 || len(snap.Spend) != 0 {
		t.Fatalf("empty snapshot not empty: %+v", snap)
	}
	if len(snap.Departments) != 1 || len(snap.Departments[0].Roles) != 1 || len(snap.Departments[0].Roles[0].AgentIDs) != 0 {
		t.Fatalf("departments = %+v", snap.Departments)
	}
	// No capacity is made up for a project that has not set one.
	if snap.Compute != (model.ComputeView{}) {
		t.Fatalf("compute not empty: %+v", snap.Compute)
	}
}

// Apply and Snapshot run from different goroutines in the server; nothing
// here may race. Run with -race.
func TestConcurrentApplyAndSnapshot(t *testing.T) {
	s := testStore()
	const writers, perWriter, iterations = 3, 50, 20

	var writerWG sync.WaitGroup
	for w := 0; w < writers; w++ {
		writerWG.Add(1)
		go func(w int) {
			defer writerWG.Done()
			for i := 0; i < iterations; i++ {
				id := fmt.Sprintf("w%d-i%d", w, i)
				at := t0.Add(time.Duration(w*iterations+i) * time.Second)
				s.Apply(model.Patch{Source: "events", Events: []model.Event{
					startEvent(id, id, "eng-tools", "local/x", "", "", at),
					{ID: id + "-out", Time: at.Add(time.Second), Type: model.EvAgentOutput, Agent: &model.AgentRef{ID: id}, Text: "working"},
				}}, nil, time.Second, at)
			}
		}(w)
	}

	stop := make(chan struct{})
	var readerWG sync.WaitGroup
	for r := 0; r < 4; r++ {
		readerWG.Add(1)
		go func() {
			defer readerWG.Done()
			for {
				select {
				case <-stop:
					return
				default:
				}
				snap := s.Snapshot(t0.Add(time.Minute))
				_ = len(snap.Agents)
				_ = len(snap.Attention)
				_ = roleIDs(snap, "eng-tools")
			}
		}()
	}

	writerWG.Wait()
	close(stop)
	readerWG.Wait()

	snap := s.Snapshot(t0.Add(10 * time.Minute))
	if len(snap.Agents) != writers*iterations {
		t.Fatalf("agents = %d, want %d", len(snap.Agents), writers*iterations)
	}
}
