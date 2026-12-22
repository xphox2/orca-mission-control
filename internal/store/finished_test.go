package store

import (
	"fmt"
	"testing"
	"time"

	"github.com/xphox2/orca-mission-control/internal/model"
)

func wantFinished(t *testing.T, s *Store, now time.Time, done, failed int) {
	t.Helper()
	if got := s.Snapshot(now).Finished; got.Done != done || got.Failed != failed {
		t.Errorf("finished in the last hour = %+v, want %d done and %d failed", got, done, failed)
	}
}

// The counter does not depend on the feed: a busy hour has more lines than a
// snapshot carries, and more than the store keeps.
func TestFinishedCounterOutlivesTheFeed(t *testing.T) {
	s := testStore()
	for i := 0; i < 40; i++ {
		id, state := fmt.Sprint("w", i), model.StateDone
		if i%4 == 0 {
			state = model.StateFailed
		}
		at := t0.Add(time.Duration(i) * time.Minute)
		startLocal(s, at, id)
		applyEvents(s, at, stateEvent("d"+id, id, model.EvAgentDone, state, at.Add(time.Second)))
	}
	for i := 0; i < maxRetainedEvents+10; i++ {
		applyEvents(s, t0.Add(40*time.Minute), model.Event{ID: fmt.Sprint("n", i), Time: t0.Add(40 * time.Minute), Type: model.EvNote})
	}
	wantFinished(t, s, t0.Add(41*time.Minute), 30, 10)
	// An hour after the end of w19 the first twenty have left the count.
	wantFinished(t, s, t0.Add(79*time.Minute+30*time.Second), 15, 5)
	wantFinished(t, s, t0.Add(3*time.Hour), 0, 0)
	if len(s.finished) != 0 || len(s.lastJob) != 0 {
		t.Errorf("%d jobs and %d agents are still remembered", len(s.finished), len(s.lastJob))
	}
}

// However many reports there are of one end, it is one job.
func TestFinishedCounterCountsJobsNotReports(t *testing.T) {
	s := testStore()
	startLocal(s, t0, "w1")
	applyRows(s, t0, orcaRow("w1", "ready", "live"))

	end := t0.Add(time.Minute)
	applyRows(s, end, orcaRow("w1", "succeeded", "live"))
	wantFinished(t, s, end, 1, 0)
	// The worker's own reports, written just before Orca saw the end.
	applyEvents(s, end.Add(time.Second),
		stateEvent("late", "w1", model.EvAgentState, model.StateReviewing, end.Add(-2*time.Second)),
		stateEvent("st", "w1", model.EvAgentState, model.StateFailed, end.Add(-time.Second)),
		stateEvent("dn", "w1", model.EvAgentDone, model.StateFailed, end.Add(-time.Second)))
	wantFinished(t, s, end.Add(time.Second), 0, 1) // it knows best how it ended

	// Follow-up work, found by Orca and then by an event, is another job.
	applyRows(s, end.Add(time.Minute), orcaRow("w1", "ready", "live"))
	applyRows(s, end.Add(2*time.Minute), orcaRow("w1", "succeeded", "exited"))
	wantFinished(t, s, end.Add(2*time.Minute), 1, 1)
	startLocal(s, end.Add(3*time.Minute), "w1") // same event ID: not applied twice
	wantFinished(t, s, end.Add(3*time.Minute), 1, 1)
	again := end.Add(4 * time.Minute)
	applyEvents(s, again, startEvent("s2", "w1", "eng-tools", localModel, "", "more", again),
		stateEvent("d2", "w1", model.EvAgentDone, model.StateDone, again.Add(time.Second)))
	wantFinished(t, s, again.Add(time.Second), 2, 1)
}

// A restart reads the log again and finds the jobs of the last hour there. What
// only Orca knew has no time, so it is history and not counted.
func TestFinishedCounterAfterARestart(t *testing.T) {
	now := t0.Add(2 * time.Hour)
	for _, orcaFirst := range []bool{true, false} {
		s := testStore()
		rows := func() {
			applyRows(s, now, orcaRow("w1", "succeeded", "exited"), orcaRow("w2", "succeeded", "exited"), orcaRow("silent", "failed", "exited"))
		}
		if orcaFirst {
			rows()
		}
		applyEvents(s, now,
			startEvent("a", "w1", "eng-tools", localModel, "", "one", t0),
			stateEvent("b", "w1", model.EvAgentDone, model.StateDone, t0.Add(time.Minute)), // too long ago
			startEvent("c", "w2", "eng-tools", localModel, "", "two", now.Add(-40*time.Minute)),
			stateEvent("d", "w2", model.EvAgentDone, model.StateDone, now.Add(-30*time.Minute)),
			startEvent("e", "w2", "eng-tools", localModel, "", "three", now.Add(-20*time.Minute)),
			stateEvent("f", "w2", model.EvAgentDone, model.StateFailed, now.Add(-10*time.Minute)))
		if !orcaFirst {
			rows()
		}
		wantFinished(t, s, now, 1, 1)
	}
}

// Orca first calls a job done and then failed: one job, one line in the feed.
func TestOrcaChangesItsVerdict(t *testing.T) {
	s := testStore()
	applyRows(s, t0, orcaRow("w1", "ready", "live"))
	applyRows(s, t0.Add(time.Minute), orcaRow("w1", "succeeded", "live"))
	at := t0.Add(time.Minute + 5*time.Second)
	applyRows(s, at, orcaRow("w1", "failed", "exited"))
	lines := doneLines(s.Snapshot(at), "w1")
	if len(lines) != 1 || lines[0].State != model.StateFailed {
		t.Errorf("lines = %+v, want the newest verdict only", lines)
	}
	wantFinished(t, s, at, 0, 1)
}

// The browser and the store must agree on which models run on the local rack.
func TestLocalModelIgnoresCaseAndHarness(t *testing.T) {
	s := testStore()
	s.SetProject(model.ProjectInfo{ComputeModelPrefixes: []string{"Rack/"}})
	for name, want := range map[string]bool{
		"rack/coder": true, "RACK/coder": true, "opencode/rack/coder": true, "local/coder": false, "claude/rack": false, "": false,
	} {
		if got := s.isLocalComputeModel(name); got != want {
			t.Errorf("%q local = %v, want %v", name, got, want)
		}
	}
}

// Follow-up work is another job for the counter too, also when Orca cannot call
// the worker live: whether an event or a row alone shows it, and while Orca goes
// on naming the end of the job before.
func TestFinishedCounterWithFollowUpWork(t *testing.T) {
	for _, withEvent := range []bool{true, false} {
		s := testStore()
		startLocal(s, t0, "w1")
		over, again := orcaRow("w1", "succeeded", "unverifiable"), t0.Add(2*time.Minute)
		applyRows(s, t0, orcaRow("w1", "ready", "live"))
		applyRows(s, t0.Add(time.Minute), over)
		wantFinished(t, s, t0.Add(time.Minute), 1, 0)

		if withEvent {
			applyEvents(s, again, stateEvent("again", "w1", model.EvAgentStart, "", again))
			applyRows(s, again.Add(time.Second), over) // the end of the first job
			wantFinished(t, s, again.Add(time.Second), 1, 0)
		}
		applyRows(s, again.Add(5*time.Second), orcaRow("w1", "ready", "unverifiable"))
		wantFinished(t, s, again.Add(5*time.Second), 1, 0)
		applyRows(s, again.Add(time.Minute), over)
		wantFinished(t, s, again.Add(time.Minute), 2, 0)

		// That it is idle is no job, so the same end again is not counted.
		idle := again.Add(time.Minute + 5*time.Second)
		applyEvents(s, idle, stateEvent("idle", "w1", model.EvAgentState, model.StateIdle, idle))
		applyRows(s, idle.Add(time.Second), over)
		wantFinished(t, s, idle.Add(time.Second), 2, 0)
	}
}

// A row that has no state is no job, so the same end after it is not counted.
func TestFinishedCounterIgnoresRowsWithoutAState(t *testing.T) {
	for _, liveness := range []string{"", "live", "exited"} {
		for _, later := range []time.Duration{5 * time.Second, 2 * time.Minute} { // on screen, and cleared
			s := testStore()
			startLocal(s, t0, "w1")
			over, now := orcaRow("w1", "succeeded", "live"), t0.Add(time.Minute)
			applyRows(s, t0, orcaRow("w1", "ready", "live"))
			applyRows(s, now, over)
			now = now.Add(later)
			s.Snapshot(now)
			applyRows(s, now, orcaRow("w1", "", liveness))
			applyRows(s, now.Add(5*time.Second), over)
			wantFinished(t, s, now.Add(5*time.Second), 1, 0)
		}
	}
}

// A single listing without the worker does not mark its activity as old when the
// listing is one that counts, and a listing of another run in between neither
// begins nor confirms that the worker is missing.
func TestOnlyListingsOfTheSameRunConfirmAMissingWorker(t *testing.T) {
	s := testStore()
	list := func(at time.Time, run string, rows ...model.OrcaWorker) model.Agent {
		s.Apply(model.Patch{Source: "orca", Orca: append([]model.OrcaWorker{}, rows...), OrcaScope: "bound", OrcaScopeRun: run}, nil, 5*time.Second, at)
		a, ok := findAgent(s.Snapshot(at), "w1")
		if !ok {
			t.Fatalf("at %s: w1 is gone", at)
		}
		return a
	}
	list(t0, "a", termRow("w1", "working", t0))
	if a := list(t0.Add(5*time.Second), "b"); !a.ActivityOld || a.Liveness != "live" {
		t.Errorf("a listing of another run: %+v, want live with old activity", a)
	}
	list(t0.Add(8*time.Second), "a", termRow("w1", "working", t0.Add(8*time.Second)))
	if a := list(t0.Add(10*time.Second), "a"); a.ActivityOld || a.Liveness != "live" {
		t.Errorf("the first listing without it: %+v, want no change", a)
	}
	if a := list(t0.Add(15*time.Second), "b"); a.Liveness != "live" {
		t.Errorf("a listing of another run confirmed it: %+v", a)
	}
	if a := list(t0.Add(20*time.Second), "a"); a.ActivityOld || a.Liveness != "" {
		t.Errorf("the second listing without it: %+v, want missing", a)
	}
	if a := list(t0.Add(3*time.Minute), "a"); a.StuckReason != "no longer listed by Orca" {
		t.Errorf("after three minutes: stuck = %q", a.StuckReason)
	}
}
