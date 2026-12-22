package store

import (
	"testing"
	"time"

	"github.com/xphox2/orca-mission-control/internal/model"
)

// A worker that posts one line of output per line of its log must not push
// every interesting event out of the feed window: agent.output lines are
// never shown in the feed, so they are not kept at all.
func TestFeedSurvivesABurstOfAgentOutput(t *testing.T) {
	now := time.Now().UTC()
	st := New(nil)

	var events []model.Event
	for i := 0; i < 10; i++ {
		events = append(events, model.Event{
			Type: model.EvNote, Text: "note " + string(rune('a'+i)), Time: now.Add(time.Duration(i) * time.Second),
		})
	}
	for i := 0; i < 2500; i++ {
		events = append(events, model.Event{
			Type:  model.EvAgentOutput,
			Text:  "a line of output",
			Time:  now.Add(time.Duration(10+i) * time.Second),
			Agent: &model.AgentRef{ID: "worker-1", Role: "eng-tools"},
		})
	}
	events = append(events, model.Event{
		Type: model.EvAgentDone, State: model.StateDone, Time: now.Add(time.Hour),
		Agent: &model.AgentRef{ID: "worker-1", Role: "eng-tools"},
	})

	st.Apply(model.Patch{Source: "events", Events: events}, nil, 5*time.Second, now)
	snap := st.Snapshot(now)

	// The notes and the finished agent are still in the feed.
	var notes, done int
	for _, ev := range snap.Feed {
		switch ev.Type {
		case model.EvNote:
			notes++
		case model.EvAgentDone:
			done++
		case model.EvAgentOutput:
			t.Fatal("the feed must not carry agent.output events")
		}
	}
	if notes != 10 {
		t.Errorf("the feed carries %d notes, want 10", notes)
	}
	if done != 1 {
		t.Errorf("the feed carries %d agent.done events, want 1", done)
	}
	// The agent still has its last output line.
	agent := st.Snapshot(now).Agents
	found := false
	for _, a := range agent {
		if a.ID == "worker-1" {
			found = true
			if a.LastOutput != "a line of output" {
				t.Errorf("lastOutput = %q, want %q", a.LastOutput, "a line of output")
			}
		}
	}
	if !found {
		t.Error("the agent is missing from the snapshot")
	}
}

// Agents that finished long ago are of no use to anybody and the map of
// agents must not grow for the life of the server.
func TestFinishedAgentsAgeOutOfTheSnapshot(t *testing.T) {
	now := time.Now().UTC()
	st := New(nil)

	// An agent that finished an hour ago.
	st.Apply(model.Patch{Source: "events", Events: []model.Event{{
		Type: model.EvAgentDone, State: model.StateDone, Time: now.Add(-time.Hour),
		Agent: &model.AgentRef{ID: "old-worker", Role: "eng-tools"},
	}}}, nil, 5*time.Second, now)
	// An agent that is still working.
	st.Apply(model.Patch{Source: "events", Events: []model.Event{{
		Type: model.EvAgentStart, Time: now.Add(-time.Hour),
		Agent: &model.AgentRef{ID: "live-worker", Role: "eng-tools"},
	}}}, nil, 5*time.Second, now)

	snap := st.Snapshot(now)
	for _, a := range snap.Agents {
		if a.ID == "old-worker" {
			t.Error("a finished agent older than the roster window is still in the snapshot")
		}
	}
	live := false
	for _, a := range snap.Agents {
		if a.ID == "live-worker" {
			live = true
		}
	}
	if !live {
		t.Error("a working agent must stay in the snapshot")
	}

	// The map itself is bounded: the old agent is gone from it.
	if _, ok := st.agents["old-worker"]; ok {
		t.Error("the old agent is still in the store")
	}

	// A stale Orca row must not bring the dropped agent back.
	st.Apply(model.Patch{Source: "orca", Orca: []model.OrcaWorker{
		{DispatchID: "old-worker", State: "failed", Liveness: "exited"},
	}}, nil, 5*time.Second, now)
	for _, a := range st.Snapshot(now).Agents {
		if a.ID == "old-worker" {
			t.Error("a stale Orca row brought the dropped agent back")
		}
	}
}

// The age of a blocked tracker item is the item's own last change, not the
// moment the tracker was last read.
func TestBlockedAttentionUsesTheItemTime(t *testing.T) {
	now := time.Now().UTC()
	st := New(nil)
	st.Apply(model.Patch{Source: "tracker", Tracker: &model.TrackerView{
		Phases: []model.TrackerNode{{
			ID: "T-3", Title: "Review the batch", Status: "blocked",
			Updated: now.Add(-72 * time.Hour).Format(time.RFC3339),
		}},
	}}, nil, 2*time.Second, now)

	snap := st.Snapshot(now)
	var since time.Time
	found := false
	for _, a := range snap.Attention {
		if a.Kind == "blocked" {
			found = true
			since = a.Since
		}
	}
	if !found {
		t.Fatalf("the blocked item is not in the attention list: %+v", snap.Attention)
	}
	if now.Sub(since) < 71*time.Hour {
		t.Errorf("the blocked item reads as %v old, want about 72h", now.Sub(since))
	}
}

// A source whose interval is not known must not look stale from its first
// success onwards.
func TestSourceWithZeroIntervalIsNotStale(t *testing.T) {
	now := time.Now().UTC()
	st := New(nil)
	st.Apply(model.Patch{Source: "odd"}, nil, 0, now)

	snap := st.Snapshot(now)
	for _, s := range snap.Sources {
		if s.Name != "odd" {
			continue
		}
		if s.Stale {
			t.Errorf("source %q is stale although it just succeeded", s.Name)
		}
		if s.LastOK.IsZero() {
			t.Errorf("source %q has no last success", s.Name)
		}
	}
}
