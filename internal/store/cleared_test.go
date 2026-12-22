package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/xphox2/orca-mission-control/internal/model"
)

func doneLines(snap model.Snapshot, id string) []model.Event {
	var out []model.Event
	for _, ev := range snap.Feed {
		if ev.Type == model.EvAgentDone && ev.Agent != nil && ev.Agent.ID == id {
			out = append(out, ev)
		}
	}
	return out
}

func wantGone(t *testing.T, s *Store, now time.Time, id string) {
	t.Helper()
	if a, ok := findAgent(s.Snapshot(now), id); ok {
		t.Fatalf("%s is still shown: %+v", id, a)
	}
}

// The dashboard restarts with a log full of workers that started but never
// posted agent.done, which is what most workers do. Orca's first listing says
// how they ended; none of that is news, in whichever order the two arrive.
func TestRestartDoesNotShowOldJobsAsFresh(t *testing.T) {
	now := t0.Add(24 * time.Hour)
	var events []model.Event
	var rows []model.OrcaWorker
	for i := 0; i < 300; i++ {
		id := fmt.Sprintf("old%d", i)
		events = append(events, startEvent("s"+id, id, "eng-tools", localModel, "", "old job", t0.Add(time.Duration(i)*time.Minute)))
		state := "succeeded"
		if i%5 == 0 {
			state = "stopped"
		}
		rows = append(rows, orcaRow(id, state, "exited"))
	}
	events = append(events, startEvent("s-live", "live", "eng-tools", localModel, "", "running", now.Add(-time.Hour)))
	rows = append(rows, orcaRow("live", "ready", "live"))

	for _, orcaFirst := range []bool{false, true} {
		t.Run(fmt.Sprintf("orcaFirst=%v", orcaFirst), func(t *testing.T) {
			s := testStore()
			if orcaFirst {
				applyRows(s, now, rows...)
				if att := attentionOf(s.Snapshot(now).Attention, "agent"); len(att) != 0 {
					t.Errorf("before the log is read: attention = %d entries, want none", len(att))
				}
				applyEvents(s, now, events...)
			} else {
				applyEvents(s, now, events...)
				s.Snapshot(now)
				applyRows(s, now, rows...)
			}
			for _, d := range []time.Duration{0, 5 * time.Second, time.Minute} {
				at := now.Add(d)
				applyRows(s, at, rows...)
				snap := s.Snapshot(at)
				if len(snap.Agents) != 1 || snap.Agents[0].ID != "live" {
					t.Errorf("after %v: %d agents, want only the live one", d, len(snap.Agents))
				}
				if att := attentionOf(snap.Attention, "agent"); len(att) != 0 {
					t.Errorf("after %v: %d agents need attention, want none", d, len(att))
				}
				if n := len(doneLines(snap, "old0")); n != 0 {
					t.Errorf("after %v: an old job got %d completion lines", d, n)
				}
			}
			// The live one ending now is news.
			end := now.Add(2 * time.Minute)
			applyRows(s, end, orcaRow("live", "failed", "exited"))
			if att := attentionOf(s.Snapshot(end).Attention, "agent"); len(att) != 1 {
				t.Errorf("attention = %+v, want the failure of the live worker", att)
			}
		})
	}
}

// A worker that started and ended while Orca's listing was failing is news
// once the listing works again: the server was up all the time.
func TestFailureDuringAnOrcaOutageIsStillShown(t *testing.T) {
	s := testStore()
	applyRows(s, t0)
	startLocal(s, t0.Add(time.Minute), "w1")
	back := t0.Add(20 * time.Minute)
	applyRows(s, back, orcaRow("w1", "failed", "exited"))
	if att := attentionOf(s.Snapshot(back).Attention, "agent"); len(att) != 1 {
		t.Fatalf("attention = %+v, want the failure", att)
	}
}

// Most workers never post agent.done. The job's line in the feed must be there
// all the same, once, or a failure leaves no trace after 30 seconds.
func TestOrcaOnlyEndKeepsAFeedLine(t *testing.T) {
	s := testStore()
	startLocal(s, t0, "bad", "good")
	applyRows(s, t0.Add(time.Second), orcaRow("bad", "ready", "live"), orcaRow("good", "ready", "live"))
	end := t0.Add(time.Minute)
	rows := []model.OrcaWorker{orcaRow("bad", "stopped", "exited"), orcaRow("good", "succeeded", "live")}
	applyRows(s, end, rows...)
	applyRows(s, end.Add(5*time.Second), rows...)

	later := end.Add(10 * time.Minute)
	snap := s.Snapshot(later)
	if len(snap.Agents) != 0 {
		t.Fatalf("agents = %+v, want none", snap.Agents)
	}
	bad, good := doneLines(snap, "bad"), doneLines(snap, "good")
	if len(bad) != 1 || bad[0].State != model.StateFailed || bad[0].Level != model.LevelFail ||
		!bad[0].Time.Equal(end) || bad[0].Text != "task bad: failed (Orca: stopped)" || bad[0].Agent.Role != "eng-tools" {
		t.Errorf("lines of the failed job = %+v", bad)
	}
	if len(good) != 1 || good[0].State != model.StateDone || good[0].Level != model.LevelPass {
		t.Errorf("lines of the finished job = %+v", good)
	}

	// The worker's own report, when it comes after all, replaces the line and
	// does not show the finished job again.
	applyEvents(s, later, stateEvent("own", "good", model.EvAgentDone, model.StateDone, later))
	if got := doneLines(s.Snapshot(later), "good"); len(got) != 1 || got[0].ID != "own" {
		t.Errorf("lines after the worker's own report = %+v, want only that one", got)
	}
	wantGone(t, s, later, "good")

	// A worker that reported first gets no second line from Orca.
	startLocal(s, later, "own-first")
	applyRows(s, later, orcaRow("own-first", "ready", "live"))
	applyEvents(s, later.Add(time.Second), stateEvent("own2", "own-first", model.EvAgentDone, model.StateDone, later.Add(time.Second)))
	applyRows(s, later.Add(2*time.Second), orcaRow("own-first", "succeeded", "live"))
	if got := doneLines(s.Snapshot(later.Add(3*time.Second)), "own-first"); len(got) != 1 {
		t.Errorf("lines = %+v, want one", got)
	}
}

// A job that finished and cleared and is then given follow-up work is back at
// its desk, with its role, title and tokens, and is not counted twice.
func TestFollowUpWorkAfterClearing(t *testing.T) {
	setup := func(viaEvent bool) (*Store, time.Time) {
		s := testStore()
		applyEvents(s, t0, startEvent("s1", "w1", "eng-tools", localModel, "T-11", "first job", t0),
			model.Event{ID: "sp", Time: t0, Type: model.EvSpend, Agent: &model.AgentRef{ID: "w1"}, Tokens: 100})
		applyRows(s, t0.Add(time.Second), orcaRow("w1", "ready", "live"))
		end := t0.Add(time.Minute)
		if viaEvent {
			applyEvents(s, end, stateEvent("d", "w1", model.EvAgentDone, model.StateDone, end))
			s.Snapshot(end.Add(31 * time.Second)) // cleared before Orca knows
		}
		applyRows(s, end.Add(32*time.Second), orcaRow("w1", "succeeded", "live"))
		gone := end.Add(2 * time.Minute)
		wantGone(t, s, gone, "w1")
		return s, gone
	}
	check := func(t *testing.T, s *Store, now time.Time) {
		t.Helper()
		a := wantState(t, s, now, "w1", model.StateWorking)
		if a.Role != "eng-tools" || a.Title != "first job" || a.Item != "T-11" || a.Tokens != 100 {
			t.Errorf("agent = %+v, want what was known before it cleared", a)
		}
		if a.Stuck {
			t.Errorf("stuck = %q right after it went on", a.StuckReason)
		}
		snap := s.Snapshot(now)
		if len(snap.Spend) != 1 || snap.Spend[0].Sessions != 1 || snap.Spend[0].Tokens != 100 {
			t.Errorf("spend = %+v, want one session with 100 tokens", snap.Spend)
		}
		if ids := roleIDs(snap, "eng-tools"); len(ids) != 1 {
			t.Errorf("roster = %v, want w1 once", ids)
		}
	}
	for _, viaEvent := range []bool{false, true} {
		t.Run(fmt.Sprintf("reopened by Orca/done event=%v", viaEvent), func(t *testing.T) {
			s, now := setup(viaEvent)
			applyRows(s, now, orcaRow("w1", "succeeded", "live"))
			wantGone(t, s, now, "w1") // a stale row changes nothing
			if !applyRows(s, now.Add(time.Second), orcaRow("w1", "ready", "live")) {
				t.Error("follow-up work must change the snapshot")
			}
			check(t, s, now.Add(time.Second))
		})
		t.Run(fmt.Sprintf("restarted by an event/done event=%v", viaEvent), func(t *testing.T) {
			s, now := setup(viaEvent)
			applyEvents(s, now, stateEvent("again", "w1", model.EvAgentStart, "", now))
			applyRows(s, now, orcaRow("w1", "succeeded", "live"))
			check(t, s, now)
		})
	}

	t.Run("reported done, Orca still says ready", func(t *testing.T) {
		s := testStore()
		startLocal(s, t0, "w1")
		applyRows(s, t0, orcaRow("w1", "ready", "live"))
		applyEvents(s, t0.Add(time.Second), stateEvent("d", "w1", model.EvAgentDone, model.StateDone, t0.Add(time.Second)))
		wantGone(t, s, t0.Add(time.Minute), "w1")
		applyRows(s, t0.Add(time.Minute), orcaRow("w1", "ready", "live"))
		wantGone(t, s, t0.Add(time.Minute), "w1")
	})
}

// A late token count or note about a job that has cleared is counted, but does
// not put the job back on the screen.
func TestLateEventsDoNotShowAClearedJob(t *testing.T) {
	s := testStore()
	startLocal(s, t0, "w1")
	applyEvents(s, t0, stateEvent("d", "w1", model.EvAgentDone, model.StateFailed, t0))
	late := t0.Add(5 * time.Minute)
	wantGone(t, s, late, "w1")
	applyEvents(s, late,
		model.Event{ID: "sp", Time: late, Type: model.EvSpend, Agent: &model.AgentRef{ID: "w1", Model: localModel}, Tokens: 70},
		model.Event{ID: "n", Time: late, Type: model.EvNote, Agent: &model.AgentRef{ID: "w1"}, Text: "by the way"},
		stateEvent("d2", "w1", model.EvAgentDone, model.StateFailed, late))
	snap := s.Snapshot(late)
	if len(snap.Agents) != 0 || len(attentionOf(snap.Attention, "agent")) != 0 {
		t.Errorf("agents = %+v, attention = %+v, want none", snap.Agents, snap.Attention)
	}
	if len(snap.Spend) != 1 || snap.Spend[0].Sessions != 1 || snap.Spend[0].Tokens != 70 {
		t.Errorf("spend = %+v, want one session with 70 tokens", snap.Spend)
	}
	if len(snap.Feed) != 5 {
		t.Errorf("feed = %d lines, want all 5", len(snap.Feed))
	}
}

func TestClearedAgentsAreBounded(t *testing.T) {
	c := &clearedSet{agents: map[string]*clearedAgent{}, limit: 3}
	for i := 0; i < 5; i++ {
		c.add(fmt.Sprint(i), &clearedAgent{})
	}
	c.remove("3")
	if len(c.agents) != 2 || len(c.order) != 2 || c.agents["2"] == nil || c.agents["4"] == nil {
		t.Errorf("kept %v, want 2 and 4", c.order)
	}

	// The same agent twice is one entry, and the newest one.
	again := &clearedAgent{}
	c.add("2", again)
	c.add("5", &clearedAgent{})
	c.add("6", &clearedAgent{})
	if len(c.order) != 3 || len(c.agents) != 3 || c.agents["2"] != again {
		t.Errorf("order = %v with %d agents, want 2, 5 and 6 once each", c.order, len(c.agents))
	}
}

// A worker whose row is gone from a complete listing keeps its desk, loses what
// Orca said about its terminal, and is reported once it stays away. A listing
// that broke off says nothing.
func TestWorkerMissingFromOrcasList(t *testing.T) {
	s := testStore()
	startLocal(s, t0, "w1", "over")
	row := orcaRow("w1", "ready", "live", "input")
	row.WaitingForPermission = true
	applyRows(s, t0, row, orcaRow("over", "succeeded", "live"))

	s.Apply(model.Patch{Source: "orca", Orca: []model.OrcaWorker{}}, errors.New("page 2: gone"), 5*time.Second, t0.Add(5*time.Second))
	if a, _ := findAgent(s.Snapshot(t0.Add(5*time.Second)), "w1"); a.StuckReason != "waiting for permission" {
		t.Fatalf("after a cut listing: stuck = %q, want the permission prompt", a.StuckReason)
	}

	applyRows(s, t0.Add(7*time.Second), row, orcaRow("over", "succeeded", "live"))
	missing := t0.Add(10 * time.Second)
	if applyRows(s, missing) {
		t.Error("one listing without the worker is no news yet")
	}
	if a, _ := findAgent(s.Snapshot(missing), "w1"); a.StuckReason != "waiting for permission" {
		t.Errorf("after one listing without it: stuck = %q, want the permission prompt", a.StuckReason)
	}
	if !applyRows(s, missing.Add(5*time.Second)) {
		t.Error("a worker that is really gone must change the snapshot")
	}
	if applyRows(s, missing.Add(time.Minute)) {
		t.Error("staying away is no change")
	}
	if a, ok := findAgent(s.Snapshot(missing.Add(time.Minute)), "w1"); !ok || a.Stuck {
		t.Errorf("after a minute: %+v (ok=%v), want shown and not stuck yet", a, ok)
	}
	at := missing.Add(40 * time.Minute)
	applyRows(s, at)
	snap := s.Snapshot(at)
	if a, _ := findAgent(snap, "w1"); a.StuckReason != "no longer listed by Orca" {
		t.Errorf("stuck = %q", a.StuckReason)
	}
	att := attentionOf(snap.Attention, "agent")
	if len(att) != 1 || att[0].Ref != "w1" || !att[0].Since.Equal(missing) {
		t.Errorf("attention = %+v, want w1 once, since it went missing", att)
	}

	applyRows(s, at, orcaRow("w1", "ready", "live"))
	if a, _ := findAgent(s.Snapshot(at.Add(time.Hour)), "w1"); a.Stuck {
		t.Errorf("back in the list, still stuck: %q", a.StuckReason)
	}
}

// Pages shift while they are read, so a worker at the edge of one can be in none
// of them now and then. It keeps its marks, and never counts as gone; nor does
// one whose page could not be read after such a miss.
func TestWorkerAtThePageEdge(t *testing.T) {
	const poll = 5 * time.Second
	cut := func(s *Store, at time.Time, rows ...model.OrcaWorker) {
		s.Apply(model.Patch{Source: "orca", Orca: append([]model.OrcaWorker{}, rows...)}, errors.New("page 2: no answer"), poll, at)
	}
	row := orcaRow("edge", "ready", "live")
	row.WaitingForPermission = true

	s := testStore()
	startLocal(s, t0, "edge", "top")
	top := orcaRow("top", "ready", "live")
	at := t0
	for i := 0; i < 60; i++ { // five minutes
		at = at.Add(poll)
		if i%2 == 0 {
			applyRows(s, at, top, row)
		} else {
			applyRows(s, at, top)
		}
		if got := stuckAt(s, "edge", at); got != "waiting for permission" {
			t.Fatalf("poll %d: stuck = %q, want the prompt throughout", i, got)
		}
	}

	for i := 0; i < 60; i++ { // missed once, and then only its page fails
		at = at.Add(poll)
		cut(s, at, top)
		if got := stuckAt(s, "edge", at); got != "waiting for permission" {
			t.Fatalf("cut listing %d: stuck = %q", i, got)
		}
	}

	// Really gone: found, although every other listing is cut short.
	for i := 0; i < 60; i++ {
		at = at.Add(poll)
		if i%2 == 0 {
			applyRows(s, at, top)
		} else {
			cut(s, at, top)
		}
	}
	if got := stuckAt(s, "edge", at); got != "no longer listed by Orca" {
		t.Errorf("gone for five minutes: stuck = %q", got)
	}

	// Missing from two complete listings, then every listing is cut short: the
	// time that passes proves nothing.
	s = testStore()
	startLocal(s, t0, "edge", "top")
	applyRows(s, t0, top, row)
	at = t0
	for i := 0; i < 60; i++ {
		at = at.Add(poll)
		if i < 2 {
			applyRows(s, at, top)
		} else {
			cut(s, at, top)
		}
		if got := stuckAt(s, "edge", at); got == "no longer listed by Orca" {
			t.Fatalf("poll %d: called gone after two listings without it", i)
		}
	}
}

// Workers that Orca drops without an end stay to be looked at, but not without
// a bound: the ones gone longest leave, and come back if Orca lists them again.
func TestDroppedWorkersAreBounded(t *testing.T) {
	const extra = 5
	s := testStore()
	var rows []model.OrcaWorker
	id := func(i int) string { return fmt.Sprintf("ctx_%d", i) }
	for i := 0; i < maxDropped+extra; i++ {
		startLocal(s, t0, id(i))
		rows = append(rows, orcaRow(id(i), "ready", "live"))
	}
	applyRows(s, t0, rows...)
	at := t0
	for i := 1; i <= extra; i++ { // the first ones go one after the other
		at = at.Add(time.Minute)
		applyRows(s, at, rows[i:]...)
	}
	for i := 0; i < 5; i++ { // and then all the others
		at = at.Add(time.Minute)
		applyRows(s, at)
	}
	snap := s.Snapshot(at)
	if len(snap.Agents) != maxDropped || len(s.agents) != maxDropped || len(s.orca) != maxDropped {
		t.Fatalf("%d shown, %d agents, %d memos; want %d", len(snap.Agents), len(s.agents), len(s.orca), maxDropped)
	}
	for i := 0; i < extra; i++ {
		if _, ok := findAgent(snap, id(i)); ok {
			t.Errorf("%s has been gone longest and is still there", id(i))
		}
	}
	if a, _ := findAgent(snap, id(extra)); a.StuckReason != "no longer listed by Orca" {
		t.Errorf("a newer one: stuck = %q", a.StuckReason)
	}
	applyRows(s, at.Add(time.Minute), rows[0])
	if a, ok := findAgent(s.Snapshot(at.Add(time.Minute)), id(0)); !ok || a.Role == "" || a.Stuck {
		t.Errorf("listed again: %+v, %v", a, ok)
	}
}

// Orca lists a worker but cannot tell whether its terminal is alive. That
// worker is there: it does not clear, and one that had cleared comes back.
func TestListedWorkerWithoutAVerdictStays(t *testing.T) {
	s := testStore()
	row := orcaRow("w1", "ready", "unverifiable")
	for at := time.Duration(0); at <= 2*time.Hour; at += time.Minute {
		applyRows(s, t0.Add(at), row)
		if _, ok := findAgent(s.Snapshot(t0.Add(at)), "w1"); !ok {
			t.Fatalf("after %s: a worker that Orca lists is gone", at)
		}
	}

	s = testStore()
	applyEvents(s, t0, stateEvent("i", "w2", model.EvAgentState, model.StateIdle, t0))
	wantGone(t, s, t0.Add(31*time.Minute), "w2")
	applyRows(s, t0.Add(32*time.Minute), orcaRow("w2", "ready", "unverifiable"))
	if _, ok := findAgent(s.Snapshot(t0.Add(32*time.Minute)), "w2"); !ok {
		t.Error("an unfinished worker that Orca lists did not come back")
	}
	// Its end is still an end.
	applyRows(s, t0.Add(33*time.Minute), orcaRow("w2", "succeeded", "unverifiable"))
	wantGone(t, s, t0.Add(34*time.Minute), "w2")
	// Unfinished again: that is follow-up work, though Orca cannot call it live.
	applyRows(s, t0.Add(35*time.Minute), orcaRow("w2", "ready", "unverifiable"))
	wantState(t, s, t0.Add(35*time.Minute), "w2", model.StateWorking)
}

func TestStuckEdges(t *testing.T) {
	stuck := func(s *Store, at time.Time) string {
		a, _ := findAgent(s.Snapshot(at), "w1")
		return a.StuckReason
	}
	t.Run("a reviewing or waiting worker can be silent too", func(t *testing.T) {
		for _, state := range []string{model.StateReviewing, model.StateWaiting} {
			s := testStore()
			startLocal(s, t0, "w1")
			applyEvents(s, t0, stateEvent("e", "w1", model.EvAgentState, state, t0))
			row := orcaRow("w1", "ready", "live")
			row.LastActivity, row.AgentState = t0, "working"
			applyRows(s, t0.Add(time.Second), row)
			if got := stuck(s, t0.Add(9*time.Minute)); got != "" {
				t.Errorf("%s at 9m: stuck = %q", state, got)
			}
			if got := stuck(s, t0.Add(11*time.Minute)); got != "silent for 11m" {
				t.Errorf("%s at 11m: stuck = %q", state, got)
			}
		}
	})
	t.Run("a waiting event does not hide the open question", func(t *testing.T) {
		s := testStore()
		startLocal(s, t0, "w1")
		applyRows(s, t0, orcaRow("w1", "ready", "live", "input"))
		applyEvents(s, t0.Add(time.Second), stateEvent("e", "w1", model.EvAgentState, model.StateWaiting, t0.Add(time.Second)))
		if got := stuck(s, t0.Add(2*time.Second)); got != "waiting for an answer" {
			t.Errorf("stuck = %q", got)
		}
		// Going on without the answer is not being stuck.
		applyEvents(s, t0.Add(3*time.Second), stateEvent("e2", "w1", model.EvAgentState, model.StateWorking, t0.Add(3*time.Second)))
		if got := stuck(s, t0.Add(4*time.Second)); got != "" {
			t.Errorf("stuck = %q after it went on", got)
		}
	})
	t.Run("a new job in a terminal that was idle before", func(t *testing.T) {
		s := testStore()
		startLocal(s, t0, "w1")
		row := orcaRow("w1", "ready", "live")
		row.AgentState, row.AgentStateSince = "idle", t0.Add(-time.Hour)
		applyRows(s, t0, row)
		if got := stuck(s, t0.Add(time.Minute)); got != "" {
			t.Errorf("stuck = %q a minute after the start", got)
		}
		// It has not begun the new job yet, which takes the longer limit.
		if got := stuck(s, t0.Add(9*time.Minute)); got != "" {
			t.Errorf("stuck = %q after nine minutes", got)
		}
		if got := stuck(s, t0.Add(11*time.Minute)); got != "not started" {
			t.Errorf("stuck = %q after eleven minutes", got)
		}
	})
	t.Run("blocked counts from the block, not from the last event", func(t *testing.T) {
		s := testStore()
		startLocal(s, t0, "w1")
		applyEvents(s, t0, stateEvent("b", "w1", model.EvAgentState, model.StateBlocked, t0),
			model.Event{ID: "sp", Time: t0.Add(20 * time.Minute), Type: model.EvSpend, Agent: &model.AgentRef{ID: "w1"}, Tokens: 1})
		att := attentionOf(s.Snapshot(t0.Add(21*time.Minute)).Attention, "agent")
		if len(att) != 1 || !att[0].Since.Equal(t0) {
			t.Errorf("attention = %+v, want since the block", att)
		}
	})
}

// The browser walks every list of the snapshot, so none may be missing or sent
// as null, however deep it is. The model says which fields are lists. The two
// locks are the only fields for which null means something.
func TestSnapshotSendsNoNullLists(t *testing.T) {
	quiet := testStore()
	applyEvents(quiet, t0, model.Event{ID: "n", Time: t0, Type: model.EvNote, Text: "hello"})
	bare := testStore()
	bare.Apply(model.Patch{Source: "tracker", Tracker: &model.TrackerView{Done: 1}, Pipeline: &model.PipelineView{}}, nil, time.Second, t0)
	tree := testStore()
	tree.Apply(model.Patch{Source: "tracker", Tracker: &model.TrackerView{Phases: []model.TrackerNode{
		{ID: "P1", Children: []model.TrackerNode{{ID: "P1.1", Children: []model.TrackerNode{{ID: "P1.1.1"}}}}},
	}}}, nil, time.Second, t0)
	startLocal(tree, t0, "w1")

	for name, s := range map[string]*Store{
		"no roles":            New(nil),
		"department, no role": New([]model.Department{{ID: "d"}}),
		"nothing to report":   quiet,
		"tracker, no lists":   bare,
		"tree and agent":      tree,
	} {
		raw, err := json.Marshal(s.Snapshot(t0))
		if err != nil {
			t.Fatal(err)
		}
		var snap any
		if err := json.Unmarshal(raw, &snap); err != nil {
			t.Fatal(err)
		}
		checkLists(t, name, reflect.TypeOf(model.Snapshot{}), snap)
	}
}

// checkLists compares decoded JSON with the Go type it was made from.
func checkLists(t *testing.T, path string, typ reflect.Type, v any) {
	t.Helper()
	switch typ.Kind() {
	case reflect.Slice:
		list, ok := v.([]any)
		if !ok {
			t.Errorf("%s is %v, want a list", path, v)
		}
		for _, x := range list {
			checkLists(t, path+"[]", typ.Elem(), x)
		}
	case reflect.Map:
		if _, ok := v.(map[string]any); !ok {
			t.Errorf("%s is %v, want an object", path, v)
		}
	case reflect.Pointer:
		if v != nil {
			checkLists(t, path, typ.Elem(), v)
		}
	case reflect.Struct:
		fields, ok := v.(map[string]any)
		if !ok {
			return // a time
		}
		for i := 0; i < typ.NumField(); i++ {
			f := typ.Field(i)
			key, opts, _ := strings.Cut(f.Tag.Get("json"), ",")
			x, sent := fields[key]
			if !sent && opts != "" && f.Type.Kind() != reflect.Slice {
				continue // omitempty
			}
			checkLists(t, path+"."+key, f.Type, x)
		}
	}
}
