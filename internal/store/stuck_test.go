package store

import (
	"strings"
	"testing"
	"time"

	"github.com/xphox2/orca-mission-control/internal/model"
)

// Finished agents (both done and failed) stay on the roster and in the snapshot
// at 29 seconds, and are gone at 31 seconds. A failed agent is in the attention
// list for 30 seconds only. The spend table keeps counting cleared agents, and
// the feed retains their completion events.
func TestFinishedAndFailedClearAfter30Seconds(t *testing.T) {
	s := testStore()
	fin := t0.Add(time.Minute)
	applyEvents(s, fin,
		startEvent("s1", "done-1", "eng-tools", localModel, "T-11", "Done task", t0),
		model.Event{ID: "sp1", Time: t0.Add(30 * time.Second), Type: model.EvSpend, Agent: &model.AgentRef{ID: "done-1"}, Tokens: 1200},
		model.Event{ID: "d1", Time: fin, Type: model.EvAgentDone, Agent: &model.AgentRef{ID: "done-1"}, State: model.StateDone},
		startEvent("s2", "fail-1", "eng-gameplay", localModel, "T-12", "Failed task", t0),
		model.Event{ID: "sp2", Time: t0.Add(30 * time.Second), Type: model.EvSpend, Agent: &model.AgentRef{ID: "fail-1"}, Tokens: 800},
		model.Event{ID: "d2", Time: fin, Type: model.EvAgentDone, Agent: &model.AgentRef{ID: "fail-1"}, State: model.StateFailed, Text: "compile error"},
	)

	// At 29 seconds: both are on the roster, neither is stuck, and fail-1 is in attention.
	at29 := fin.Add(29 * time.Second)
	snap29 := s.Snapshot(at29)
	if a, ok := findAgent(snap29, "done-1"); !ok || a.State != model.StateDone || a.Stuck {
		t.Fatalf("at 29s: done-1 = %+v, ok=%v; want done and not stuck", a, ok)
	}
	if a, ok := findAgent(snap29, "fail-1"); !ok || a.State != model.StateFailed || a.Stuck {
		t.Fatalf("at 29s: fail-1 = %+v, ok=%v; want failed and not stuck", a, ok)
	}
	if ids := roleIDs(snap29, "eng-tools"); len(ids) != 1 || ids[0] != "done-1" {
		t.Fatalf("at 29s: eng-tools roster = %v, want [done-1]", ids)
	}
	if ids := roleIDs(snap29, "eng-gameplay"); len(ids) != 1 || ids[0] != "fail-1" {
		t.Fatalf("at 29s: eng-gameplay roster = %v, want [fail-1]", ids)
	}
	att29 := attentionOf(snap29.Attention, "agent")
	if len(att29) != 1 || att29[0].Ref != "fail-1" || att29[0].Level != model.LevelFail {
		t.Fatalf("at 29s: agent attention = %+v, want one fail entry for fail-1", att29)
	}

	// At 31 seconds: both are gone from agents, rosters, and attention.
	at31 := fin.Add(31 * time.Second)
	snap31 := s.Snapshot(at31)
	if _, ok := findAgent(snap31, "done-1"); ok {
		t.Fatal("at 31s: done-1 is still in snap.Agents")
	}
	if _, ok := findAgent(snap31, "fail-1"); ok {
		t.Fatal("at 31s: fail-1 is still in snap.Agents")
	}
	if ids := roleIDs(snap31, "eng-tools"); len(ids) != 0 {
		t.Fatalf("at 31s: eng-tools roster = %v, want empty", ids)
	}
	if ids := roleIDs(snap31, "eng-gameplay"); len(ids) != 0 {
		t.Fatalf("at 31s: eng-gameplay roster = %v, want empty", ids)
	}
	if att31 := attentionOf(snap31.Attention, "agent"); len(att31) != 0 {
		t.Fatalf("at 31s: agent attention = %+v, want empty", att31)
	}

	// Spend table still counts both cleared agents, and feed keeps their done events.
	if len(snap31.Spend) != 1 || snap31.Spend[0].Sessions != 2 || snap31.Spend[0].Tokens != 2000 {
		t.Fatalf("at 31s: spend = %+v, want 2 sessions and 2000 tokens", snap31.Spend)
	}
	var feedDone, feedFail int
	for _, ev := range snap31.Feed {
		if ev.Type == model.EvAgentDone && ev.State == model.StateDone {
			feedDone++
		}
		if ev.Type == model.EvAgentDone && ev.State == model.StateFailed {
			feedFail++
		}
	}
	if feedDone != 1 || feedFail != 1 {
		t.Fatalf("at 31s: feed done=%d failed=%d, want 1 and 1", feedDone, feedFail)
	}
}

// Each of the four stuck cases is detected with its reason, stays past 30
// minutes, appears exactly once in attention with Ref = agent ID, and clears
// when the agent works again or finishes.
func TestStuckCasesStayAndClear(t *testing.T) {
	t.Run("waiting for an answer (input and approval)", func(t *testing.T) {
		for _, need := range []string{"input", "approval"} {
			s := testStore()
			startLocal(s, t0, "w1")
			applyRows(s, t0.Add(time.Second), orcaRow("w1", "ready", "live", need))

			// Immediately stuck with "waiting for an answer", and stays past 30m.
			at45m := t0.Add(45 * time.Minute)
			snap := s.Snapshot(at45m)
			a, ok := findAgent(snap, "w1")
			if !ok {
				t.Fatalf("%s: w1 dropped at 45m", need)
			}
			if !a.Stuck || a.StuckReason != "waiting for an answer" {
				t.Fatalf("%s: w1 stuck=(%v, %q), want (true, %q)", need, a.Stuck, a.StuckReason, "waiting for an answer")
			}
			att := attentionOf(snap.Attention, "agent")
			if len(att) != 1 || att[0].Ref != "w1" || !strings.Contains(att[0].Text, "waiting for an answer") {
				t.Fatalf("%s: attention = %+v, want 1 stuck entry for w1", need, att)
			}

			// Clears when the answer arrives and the worker resumes working.
			resume := at45m.Add(time.Minute)
			applyRows(s, resume, orcaRow("w1", "ready", "live"))
			snap = s.Snapshot(resume)
			a, _ = findAgent(snap, "w1")
			if a.Stuck || a.StuckReason != "" {
				t.Fatalf("%s: w1 still stuck after resuming: (%v, %q)", need, a.Stuck, a.StuckReason)
			}
			if att := attentionOf(snap.Attention, "agent"); len(att) != 0 {
				t.Fatalf("%s: attention not cleared after resuming: %+v", need, att)
			}

			// Re-trigger and confirm finishing clears stuck too.
			applyRows(s, resume.Add(time.Second), orcaRow("w1", "ready", "live", need))
			if a, _ := findAgent(s.Snapshot(resume.Add(2*time.Second)), "w1"); !a.Stuck {
				t.Fatalf("%s: expected stuck again", need)
			}
			fin := resume.Add(5 * time.Second)
			applyRows(s, fin, orcaRow("w1", "succeeded", "live", need))
			snap = s.Snapshot(fin)
			a, ok = findAgent(snap, "w1")
			if !ok || a.Stuck || a.StuckReason != "" {
				t.Fatalf("%s: finished agent must not be stuck: %+v (ok=%v)", need, a, ok)
			}
		}
	})

	t.Run("blocked", func(t *testing.T) {
		s := testStore()
		startLocal(s, t0, "w1")
		applyEvents(s, t0.Add(time.Second), stateEvent("b1", "w1", model.EvAgentState, model.StateBlocked, t0.Add(time.Second)))

		// Stays past 30 minutes and appears once in attention.
		at45m := t0.Add(45 * time.Minute)
		snap := s.Snapshot(at45m)
		a, ok := findAgent(snap, "w1")
		if !ok {
			t.Fatal("blocked w1 dropped at 45m")
		}
		if !a.Stuck || a.StuckReason != "blocked" {
			t.Fatalf("w1 stuck=(%v, %q), want (true, %q)", a.Stuck, a.StuckReason, "blocked")
		}
		att := attentionOf(snap.Attention, "agent")
		if len(att) != 1 || att[0].Ref != "w1" || !strings.Contains(att[0].Text, "blocked") {
			t.Fatalf("attention = %+v, want 1 blocked entry for w1", att)
		}

		// Clears when it works again.
		resume := at45m.Add(time.Minute)
		applyEvents(s, resume, stateEvent("w2", "w1", model.EvAgentState, model.StateWorking, resume))
		snap = s.Snapshot(resume)
		a, _ = findAgent(snap, "w1")
		if a.Stuck || a.StuckReason != "" {
			t.Fatalf("w1 still stuck after working again: (%v, %q)", a.Stuck, a.StuckReason)
		}
		if att := attentionOf(snap.Attention, "agent"); len(att) != 0 {
			t.Fatalf("attention not cleared: %+v", att)
		}
	})

	t.Run("working and silent past silentAfter", func(t *testing.T) {
		s := testStore()
		startLocal(s, t0, "w1")
		row := orcaRow("w1", "ready", "live")
		row.LastActivity = t0
		row.AgentState = "working"
		applyRows(s, t0.Add(time.Second), row)

		// At 9m: not stuck yet.
		if a, _ := findAgent(s.Snapshot(t0.Add(9*time.Minute)), "w1"); a.Stuck {
			t.Fatalf("w1 stuck too early at 9m: %+v", a)
		}

		// At 12m: stuck with "silent for 12m".
		at12m := t0.Add(12 * time.Minute)
		snap := s.Snapshot(at12m)
		a, ok := findAgent(snap, "w1")
		if !ok || !a.Stuck || a.StuckReason != "silent for 12m" {
			t.Fatalf("at 12m: w1 = %+v (ok=%v), want stuck with %q", a, ok, "silent for 12m")
		}
		att := attentionOf(snap.Attention, "agent")
		if len(att) != 1 || att[0].Ref != "w1" || !strings.Contains(att[0].Text, "silent for 12m") {
			t.Fatalf("at 12m: attention = %+v", att)
		}

		// Stays past 30 minutes.
		at45m := t0.Add(45 * time.Minute)
		snap = s.Snapshot(at45m)
		a, ok = findAgent(snap, "w1")
		if !ok || !a.Stuck || a.StuckReason != "silent for 45m" {
			t.Fatalf("at 45m: w1 = %+v (ok=%v), want stuck with %q", a, ok, "silent for 45m")
		}

		// Clears when the agent reports a new event (events count as activity too).
		speak := at45m.Add(time.Minute)
		applyEvents(s, speak, model.Event{
			ID: "o1", Time: speak, Type: model.EvAgentOutput,
			Agent: &model.AgentRef{ID: "w1"}, Text: "back on track",
		})
		snap = s.Snapshot(speak)
		a, _ = findAgent(snap, "w1")
		if a.Stuck || a.StuckReason != "" {
			t.Fatalf("w1 still stuck after speaking: (%v, %q)", a.Stuck, a.StuckReason)
		}
		if att := attentionOf(snap.Attention, "agent"); len(att) != 0 {
			t.Fatalf("attention not cleared after speaking: %+v", att)
		}
	})

	t.Run("stopped without reporting (live terminal, Orca reports agent idle > 2m)", func(t *testing.T) {
		s := testStore()
		startLocal(s, t0, "w1")
		idleAt := t0.Add(10 * time.Second)
		row := orcaRow("w1", "ready", "live")
		row.AgentState = "working" // it was at work, or it would be starting
		applyRows(s, idleAt.Add(-time.Second), row)
		row.LastActivity = idleAt
		row.AgentState = "idle"
		row.AgentStateSince = idleAt
		applyRows(s, idleAt.Add(time.Second), row)

		// At 1m50s idle: not stuck yet.
		snapEarly := s.Snapshot(idleAt.Add(110 * time.Second))
		a, ok := findAgent(snapEarly, "w1")
		if !ok {
			t.Fatal("live worker was pruned before idleAfter")
		}
		if a.Stuck {
			t.Fatalf("w1 stuck too early at 1m50s idle: %+v", a)
		}

		// Past idleAfter (2m10s) and past 30m (45m): stuck with "stopped without reporting".
		for _, d := range []time.Duration{130 * time.Second, 45 * time.Minute} {
			at := idleAt.Add(d)
			snap := s.Snapshot(at)
			a, ok := findAgent(snap, "w1")
			if !ok {
				t.Fatalf("at %v: w1 dropped", d)
			}
			if !a.Stuck || a.StuckReason != "stopped without reporting" {
				t.Fatalf("at %v: w1 stuck=(%v, %q), want (true, %q)", d, a.Stuck, a.StuckReason, "stopped without reporting")
			}
			att := attentionOf(snap.Attention, "agent")
			if len(att) != 1 || att[0].Ref != "w1" || !strings.Contains(att[0].Text, "stopped without reporting") {
				t.Fatalf("at %v: attention = %+v", d, att)
			}
		}

		// Clears when Orca reports the agent is working again.
		resume := idleAt.Add(46 * time.Minute)
		workRow := orcaRow("w1", "ready", "live")
		workRow.LastActivity = resume
		workRow.AgentState = "working"
		applyRows(s, resume, workRow)
		if a, _ := findAgent(s.Snapshot(resume), "w1"); a.Stuck {
			t.Fatalf("w1 still stuck after resuming work: %+v", a)
		}

		// Re-enter idle, then finish/stop in Orca: clears stuck and drops after 30s.
		applyRows(s, resume.Add(time.Second), row)
		stopAt := resume.Add(3 * time.Minute)
		applyRows(s, stopAt, orcaRow("w1", "stopped", "exited"))
		snap := s.Snapshot(stopAt)
		a, ok = findAgent(snap, "w1")
		if !ok || a.State != model.StateFailed || a.Stuck {
			t.Fatalf("after stop: w1 = %+v (ok=%v), want failed and not stuck", a, ok)
		}
		if _, ok := findAgent(s.Snapshot(stopAt.Add(31*time.Second)), "w1"); ok {
			t.Fatal("stopped worker did not clear after finishedWindow")
		}
	})
}

// An agent that satisfies multiple stuck conditions (e.g. blocked AND Orca
// waiting for input AND silent > 10m) is listed exactly once in Attention.
func TestStuckAgentListedOnceInAttention(t *testing.T) {
	s := testStore()
	startLocal(s, t0, "w1")
	applyEvents(s, t0.Add(time.Second), stateEvent("b1", "w1", model.EvAgentState, model.StateBlocked, t0.Add(time.Second)))
	applyRows(s, t0.Add(2*time.Second), orcaRow("w1", "ready", "live", "input"))

	snap := s.Snapshot(t0.Add(20 * time.Minute))
	att := attentionOf(snap.Attention, "agent")
	if len(att) != 1 {
		t.Fatalf("agent attention count = %d (%+v), want 1", len(att), att)
	}
	if att[0].Ref != "w1" {
		t.Fatalf("attention Ref = %q, want w1", att[0].Ref)
	}
}

// Real activity rules:
//   - A worker with recent Orca output and no events for an hour is NOT stuck.
//   - A worker with no Orca output for 11 minutes IS stuck ("silent for 11m").
//   - An event about the worker counts as activity too.
//   - A live worker with no Orca activity time at all is NOT called silent and
//     carries zero LastActivity so the page shows "activity unknown".
func TestRealActivitySilentRule(t *testing.T) {
	t.Run("recent Orca output and no events for an hour is not stuck", func(t *testing.T) {
		s := testStore()
		startLocal(s, t0, "busy")
		at1h := t0.Add(time.Hour)
		lastOut := at1h.Add(-20 * time.Second)
		row := orcaRow("busy", "ready", "live")
		row.LastActivity = lastOut
		row.AgentState = "working"
		applyRows(s, at1h, row)

		snap := s.Snapshot(at1h)
		a, ok := findAgent(snap, "busy")
		if !ok {
			t.Fatal("busy worker missing")
		}
		if a.Stuck {
			t.Fatalf("busy worker falsely marked stuck: %+v", a)
		}
		if !a.LastActivity.Equal(lastOut) {
			t.Fatalf("LastActivity = %v, want %v", a.LastActivity, lastOut)
		}
		if att := attentionOf(snap.Attention, "agent"); len(att) != 0 {
			t.Fatalf("attention = %+v, want none", att)
		}
	})

	t.Run("no Orca output for 11 minutes is stuck as silent", func(t *testing.T) {
		s := testStore()
		startLocal(s, t0, "quiet")
		at15m := t0.Add(15 * time.Minute)
		lastOut := at15m.Add(-11 * time.Minute)
		row := orcaRow("quiet", "ready", "live")
		row.LastActivity = lastOut
		row.AgentState = "working"
		applyRows(s, at15m, row)

		snap := s.Snapshot(at15m)
		a, ok := findAgent(snap, "quiet")
		if !ok || !a.Stuck || a.StuckReason != "silent for 11m" {
			t.Fatalf("quiet = %+v (ok=%v), want stuck %q", a, ok, "silent for 11m")
		}
		if !a.LastActivity.Equal(lastOut) {
			t.Fatalf("LastActivity = %v, want %v", a.LastActivity, lastOut)
		}
	})

	t.Run("event newer than Orca output counts as activity too", func(t *testing.T) {
		s := testStore()
		startLocal(s, t0, "ev-act")
		at20m := t0.Add(20 * time.Minute)
		row := orcaRow("ev-act", "ready", "live")
		row.LastActivity = t0.Add(time.Minute) // 19m ago
		row.AgentState = "working"
		applyRows(s, at20m, row)

		evAt := at20m.Add(-2 * time.Minute)
		applyEvents(s, evAt, model.Event{
			ID: "ev-ping", Time: evAt, Type: model.EvAgentOutput,
			Agent: &model.AgentRef{ID: "ev-act"}, Text: "still compiling",
		})
		snap := s.Snapshot(at20m)
		a, _ := findAgent(snap, "ev-act")
		if a.Stuck {
			t.Fatalf("worker with recent event falsely marked stuck: %+v", a)
		}
		if !a.LastActivity.Equal(evAt) {
			t.Fatalf("LastActivity = %v, want %v", a.LastActivity, evAt)
		}
	})

	t.Run("live worker with no activity time at all is not silent", func(t *testing.T) {
		s := testStore()
		startLocal(s, t0, "unknown-act")
		at1h := t0.Add(time.Hour)
		applyRows(s, at1h, orcaRow("unknown-act", "ready", "live"))

		snap := s.Snapshot(at1h)
		a, ok := findAgent(snap, "unknown-act")
		if !ok {
			t.Fatal("unknown-act missing")
		}
		if a.Stuck {
			t.Fatalf("worker with unknown activity must not be stuck: %+v", a)
		}
		if !a.LastActivity.IsZero() {
			t.Fatalf("LastActivity = %v, want zero", a.LastActivity)
		}
		if att := attentionOf(snap.Attention, "agent"); len(att) != 0 {
			t.Fatalf("attention = %+v, want none", att)
		}
	})
}

// Orca idle tracking works even when AgentStateSince is omitted (uses first-seen
// time) and never flags a finished worker whose terminal is still live.
func TestOrcaIdleWithoutTimestampAndFinishedWorker(t *testing.T) {
	s := testStore()
	startLocal(s, t0, "live-idle", "done-idle")

	rLive := orcaRow("live-idle", "ready", "live")
	rLive.AgentState = "done" // raw Orca JSON value normalizes to "idle"
	rDone := orcaRow("done-idle", "succeeded", "live")
	rDone.AgentState = "done"

	first := t0.Add(time.Minute)
	busy := rLive
	busy.AgentState = "working"
	applyRows(s, first.Add(-time.Second), busy, rDone)
	applyRows(s, first, rLive, rDone)

	// At +1m30s: neither is stuck.
	snap1 := s.Snapshot(first.Add(90 * time.Second))
	if a, _ := findAgent(snap1, "live-idle"); a.Stuck {
		t.Fatalf("live-idle stuck too early: %+v", a)
	}

	// Re-applying identical idle row does not reset idleSince.
	at3m := first.Add(3 * time.Minute)
	applyRows(s, at3m, rLive, rDone)
	snap2 := s.Snapshot(at3m)
	if a, _ := findAgent(snap2, "live-idle"); !a.Stuck || a.StuckReason != "stopped without reporting" {
		t.Fatalf("live-idle at 3m = %+v, want stopped without reporting", a)
	}
	if _, ok := findAgent(snap2, "done-idle"); ok {
		t.Fatal("finished worker done-idle should have cleared after 30s, never flagged stuck")
	}
}

// A worker waiting at a permission prompt (agentWait != null) is stuck with
// "waiting for permission" and clears when the wait ends.
func TestWaitingForPermission(t *testing.T) {
	s := testStore()
	startLocal(s, t0, "perm-1")

	row := orcaRow("perm-1", "ready", "live")
	row.LastActivity = t0.Add(time.Second)
	row.AgentState = "working"
	row.WaitingForPermission = true
	applyRows(s, t0.Add(2*time.Second), row)

	snap := s.Snapshot(t0.Add(3 * time.Second))
	a, ok := findAgent(snap, "perm-1")
	if !ok || !a.Stuck || a.StuckReason != "waiting for permission" {
		t.Fatalf("perm-1 = %+v (ok=%v), want stuck %q", a, ok, "waiting for permission")
	}
	att := attentionOf(snap.Attention, "agent")
	if len(att) != 1 || att[0].Ref != "perm-1" || !strings.Contains(att[0].Text, "waiting for permission") {
		t.Fatalf("attention = %+v", att)
	}

	// Clears once the permission prompt is resolved.
	row.WaitingForPermission = false
	row.LastActivity = t0.Add(time.Minute)
	applyRows(s, t0.Add(time.Minute), row)
	snap = s.Snapshot(t0.Add(time.Minute))
	if a, _ := findAgent(snap, "perm-1"); a.Stuck {
		t.Fatalf("perm-1 still stuck after prompt cleared: %+v", a)
	}
}

// ActualModel from Orca's worker-list `agent` field is preserved alongside the
// dispatched Model, ignores bare harness names, and drives compute slot counting.
func TestActualModelFromOrca(t *testing.T) {
	s := testStore()
	applyEvents(s, t0,
		startEvent("e1", "w-mismatch", "eng-tools", localModel, "T-11", "Asked local ran Opus", t0),
		startEvent("e2", "w-bare", "eng-tools", localModel, "T-12", "Opencode harness", t0),
		startEvent("e3", "w-local", "eng-gameplay", "claude-opus-5-6", "T-13", "Asked Opus ran local", t0),
	)
	applyRows(s, t0.Add(time.Second),
		model.OrcaWorker{DispatchID: "w-mismatch", TaskID: "t1", State: "ready", Liveness: "live", Agent: "claude/claude-opus-5-6"},
		model.OrcaWorker{DispatchID: "w-bare", TaskID: "t2", State: "ready", Liveness: "live", Agent: "opencode"},
		model.OrcaWorker{DispatchID: "w-local", TaskID: "t3", State: "ready", Liveness: "live", Agent: localModel},
		model.OrcaWorker{DispatchID: "w-orca-only", TaskID: "t4", State: "ready", Liveness: "live", Agent: "antigravity/gemini-4-flash-high"},
	)

	snap := s.Snapshot(t0.Add(2 * time.Second))
	if a, _ := findAgent(snap, "w-mismatch"); a.Model != localModel || a.ActualModel != "claude/claude-opus-5-6" {
		t.Errorf("w-mismatch models = (%q, %q)", a.Model, a.ActualModel)
	}
	if a, _ := findAgent(snap, "w-bare"); a.Model != localModel || a.ActualModel != "" {
		t.Errorf("w-bare models = (%q, %q), want empty ActualModel for bare harness", a.Model, a.ActualModel)
	}
	if a, _ := findAgent(snap, "w-orca-only"); a.ActualModel != "antigravity/gemini-4-flash-high" {
		t.Errorf("w-orca-only ActualModel = %q", a.ActualModel)
	}
	// Compute slots: w-bare (Model=localModel, ActualModel="") + w-local (ActualModel=localModel) = 2;
	// w-mismatch actually runs Claude so it takes 0 compute slots.
	if snap.Compute.SlotsUsed != 2 {
		t.Errorf("Compute.SlotsUsed = %d, want 2", snap.Compute.SlotsUsed)
	}
}
