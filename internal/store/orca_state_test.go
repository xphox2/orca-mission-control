package store

import (
	"testing"
	"time"

	"github.com/xphox2/orca-mission-control/internal/model"
)

// An Orca worker that no event ever mentioned still has a state: a live
// worker is working, an exited worker is done when Orca says it succeeded and
// failed otherwise. Without this the worker would show as "idle" for ever.
func TestOrcaStateOfAWorkerWithoutEvents(t *testing.T) {
	s := testStore()
	now := t0
	rows := []model.OrcaWorker{
		{DispatchID: "live", TaskID: "t1", State: "ready", Liveness: "live"},
		{DispatchID: "done", TaskID: "t2", State: "succeeded", Liveness: "exited"},
		{DispatchID: "completed", TaskID: "t3", State: "completed", Liveness: "exited"},
		{DispatchID: "failed", TaskID: "t4", State: "failed", Liveness: "exited"},
		{DispatchID: "stopped", TaskID: "t5", State: "stopped", Liveness: "exited"},
	}
	if !s.Apply(model.Patch{Source: "orca", Orca: rows}, nil, 5*time.Second, now) {
		t.Fatal("the first orca list must change the snapshot")
	}
	snap := s.Snapshot(now)

	want := map[string]string{
		"live":      model.StateWorking,
		"done":      model.StateDone,
		"completed": model.StateDone,
		"failed":    model.StateFailed,
		"stopped":   model.StateFailed,
	}
	for id, state := range want {
		a, ok := findAgent(snap, id)
		if !ok {
			t.Fatalf("orca-only worker %s missing", id)
		}
		if a.State != state {
			t.Errorf("%s state = %q, want %q", id, a.State, state)
		}
		// The rule from the earlier round still holds: an Orca-only agent has
		// no known time, so an old failure does not raise attention.
		if !a.Updated.IsZero() {
			t.Errorf("%s updated = %v, want the unknown time", id, a.Updated)
		}
	}
	if len(attentionOf(snap.Attention, "agent")) != 0 {
		t.Fatalf("orca-only workers raised attention: %+v", snap.Attention)
	}
}

// An agent that exists but whose own events never said anything (an empty
// state) is settled by Orca exactly like a working one, and a live worker
// makes it working.
func TestOrcaSettlesAnAgentWithAnEmptyState(t *testing.T) {
	s := testStore()
	now := t0
	// A spend event creates the agent but says nothing about its state.
	s.Apply(model.Patch{Source: "events", Events: []model.Event{
		{ID: "e1", Time: now, Type: model.EvSpend, Agent: &model.AgentRef{ID: "w1"}, Tokens: 10},
	}}, nil, time.Second, now)
	snap := s.Snapshot(now)
	if a, _ := findAgent(snap, "w1"); a.State != "" {
		t.Fatalf("w1 state = %q, want the empty state", a.State)
	}

	// Orca says the worker is live: it is working.
	s.Apply(model.Patch{Source: "orca", Orca: []model.OrcaWorker{
		{DispatchID: "w1", TaskID: "t1", State: "ready", Liveness: "live"},
	}}, nil, 5*time.Second, now.Add(time.Second))
	snap = s.Snapshot(now.Add(time.Second))
	a, _ := findAgent(snap, "w1")
	if a.State != model.StateWorking {
		t.Fatalf("w1 state = %q, want working", a.State)
	}
	if !a.Updated.Equal(now) {
		t.Fatalf("w1 updated = %v, want the time of its event", a.Updated)
	}

	// Orca then says the worker exited and failed: it is failed, and the
	// exit is new, so it needs attention.
	exit := now.Add(2 * time.Second)
	if !s.Apply(model.Patch{Source: "orca", Orca: []model.OrcaWorker{
		{DispatchID: "w1", TaskID: "t1", State: "failed", Liveness: "exited"},
	}}, nil, 5*time.Second, exit) {
		t.Fatal("the exit must change the snapshot")
	}
	snap = s.Snapshot(exit)
	a, _ = findAgent(snap, "w1")
	if a.State != model.StateFailed {
		t.Fatalf("w1 state = %q, want failed", a.State)
	}
	if !a.Updated.Equal(exit) {
		t.Fatalf("w1 updated = %v, want the moment Orca reported the exit", a.Updated)
	}
	fresh := attentionOf(snap.Attention, "agent")
	if len(fresh) != 1 || fresh[0].Level != model.LevelFail {
		t.Fatalf("attention = %+v, want one fail entry for w1", snap.Attention)
	}
}

// An agent that already finished keeps its state: Orca does not reopen it.
func TestOrcaDoesNotReopenAFinishedAgent(t *testing.T) {
	s := testStore()
	now := t0
	s.Apply(model.Patch{Source: "events", Events: []model.Event{
		startEvent("e1", "w1", "eng-tools", "", "", "finished", now),
		{ID: "e2", Time: now.Add(time.Minute), Type: model.EvAgentDone, Agent: &model.AgentRef{ID: "w1"}, State: model.StateDone},
	}}, nil, time.Second, now)
	s.Apply(model.Patch{Source: "orca", Orca: []model.OrcaWorker{
		{DispatchID: "w1", TaskID: "t1", State: "succeeded", Liveness: "exited"},
	}}, nil, 5*time.Second, now.Add(75*time.Second))
	snap := s.Snapshot(now.Add(75 * time.Second))
	a, _ := findAgent(snap, "w1")
	if a.State != model.StateDone {
		t.Fatalf("w1 state = %q, want done", a.State)
	}
	if len(attentionOf(snap.Attention, "agent")) != 0 {
		t.Fatalf("a finished agent raised attention: %+v", snap.Attention)
	}
}

// An agent that is waiting or reviewing is settled like a working one.
func TestOrcaSettlesWaitingAndReviewingAgents(t *testing.T) {
	s := testStore()
	now := t0
	s.Apply(model.Patch{Source: "events", Events: []model.Event{
		startEvent("e1", "w1", "eng-tools", "", "", "waiting", now),
		{ID: "e2", Time: now, Type: model.EvAgentState, Agent: &model.AgentRef{ID: "w1"}, State: model.StateWaiting},
		startEvent("e3", "w2", "eng-tools", "", "", "reviewing", now),
		{ID: "e4", Time: now, Type: model.EvAgentState, Agent: &model.AgentRef{ID: "w2"}, State: model.StateReviewing},
	}}, nil, time.Second, now)
	s.Apply(model.Patch{Source: "orca", Orca: []model.OrcaWorker{
		{DispatchID: "w1", TaskID: "t1", State: "succeeded", Liveness: "exited"},
		{DispatchID: "w2", TaskID: "t2", State: "failed", Liveness: "exited"},
	}}, nil, 5*time.Second, now.Add(time.Second))
	snap := s.Snapshot(now.Add(time.Second))
	if a, _ := findAgent(snap, "w1"); a.State != model.StateDone {
		t.Errorf("w1 state = %q, want done", a.State)
	}
	if a, _ := findAgent(snap, "w2"); a.State != model.StateFailed {
		t.Errorf("w2 state = %q, want failed", a.State)
	}
}
