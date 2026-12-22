package store

import (
	"encoding/json"
	"fmt"
	"testing"
	"time"

	"github.com/xphox2/orca-mission-control/internal/model"
)

const localModel = "local/coder-32b"

func orcaRow(id, state, liveness string, attention ...string) model.OrcaWorker {
	return model.OrcaWorker{DispatchID: id, TaskID: "task-" + id, State: state, Liveness: liveness, Attention: attention}
}

// applyRows applies a complete listing of every run. No rows is an empty list, as the
// collector sends it; nil would mean that nothing was listed at all. A row that
// says something about the terminal counts as read and listed.
func applyRows(s *Store, now time.Time, rows ...model.OrcaWorker) bool {
	rows = append([]model.OrcaWorker{}, rows...)
	for i := range rows {
		r := &rows[i]
		r.TerminalListed = r.TerminalListed || r.AgentState != "" || !r.LastActivity.IsZero() || r.WaitingForPermission
		r.ActivityRead = r.ActivityRead || r.TerminalListed
	}
	return s.Apply(model.Patch{Source: "orca", Orca: rows, OrcaAll: true, OrcaScope: "all"}, nil, 5*time.Second, now)
}

func applyEvents(s *Store, now time.Time, events ...model.Event) {
	s.Apply(model.Patch{Source: "events", Events: events}, nil, time.Second, now)
}

func startLocal(s *Store, now time.Time, ids ...string) {
	for _, id := range ids {
		applyEvents(s, now, startEvent("start-"+id, id, "eng-tools", localModel, "", "task "+id, now))
	}
}

func stateEvent(id, agentID, typ, state string, at time.Time) model.Event {
	return model.Event{ID: id, Time: at, Type: typ, Agent: &model.AgentRef{ID: agentID}, State: state}
}

func wantState(t *testing.T, s *Store, now time.Time, id, want string) model.Agent {
	t.Helper()
	a, ok := findAgent(s.Snapshot(now), id)
	if !ok {
		t.Fatalf("agent %s missing", id)
	}
	if a.State != want {
		t.Fatalf("%s state = %q, want %q (orca %s/%s)", id, a.State, want, a.OrcaState, a.Liveness)
	}
	return a
}

func wantSlots(t *testing.T, s *Store, now time.Time, want int) {
	t.Helper()
	if got := s.Snapshot(now).Compute.SlotsUsed; got != want {
		t.Fatalf("slotsUsed = %d, want %d", got, want)
	}
}

// Every Orca state that means the task is over finishes the agent at once,
// whatever its terminal does, whether or not an event ever mentioned it.
func TestOrcaFinishedStateDecidesWhateverTheLiveness(t *testing.T) {
	states := map[string]string{
		"succeeded":    model.StateDone,
		"completed":    model.StateDone,
		"failed":       model.StateFailed,
		"stopped":      model.StateFailed,
		"stopping":     model.StateFailed,
		"stop_unknown": model.StateFailed,
		"abandoned":    model.StateFailed,
	}
	for state, want := range states {
		for _, liveness := range []string{"live", "unverifiable", "exited", ""} {
			t.Run(state+"/"+liveness, func(t *testing.T) {
				s := testStore()
				startLocal(s, t0, "w1")
				applyRows(s, t0.Add(time.Second), orcaRow("w1", "ready", "live"))
				wantState(t, s, t0.Add(time.Second), "w1", model.StateWorking)
				wantSlots(t, s, t0.Add(time.Second), 1)

				end := t0.Add(time.Minute)
				if !applyRows(s, end, orcaRow("w1", state, liveness), orcaRow("only-orca", state, liveness)) {
					t.Fatal("the end of the task must change the snapshot")
				}
				a := wantState(t, s, end, "w1", want)
				if !a.Updated.Equal(end) {
					t.Errorf("updated = %v, want the moment Orca reported the end", a.Updated)
				}
				wantState(t, s, end, "only-orca", want)
				wantSlots(t, s, end, 0)

				// The next identical row is no news.
				if applyRows(s, end.Add(5*time.Second), orcaRow("w1", state, liveness)) {
					t.Error("an unchanged row changed the snapshot")
				}
			})
		}
	}
}

// States of a task that is not over keep a live worker working.
func TestOrcaUnfinishedStatesStayWorking(t *testing.T) {
	for _, state := range []string{"starting", "start_unknown", "ready", "something-new"} {
		s := testStore()
		startLocal(s, t0, "w1")
		applyRows(s, t0.Add(time.Second), orcaRow("w1", state, "live"))
		wantState(t, s, t0.Add(time.Second), "w1", model.StateWorking)
		wantSlots(t, s, t0.Add(time.Second), 1)
	}
}

// A finished worker whose terminal is still open takes no slot: of ten workers
// eight are running.
func TestSlotsWithoutTheFinished(t *testing.T) {
	s := testStore()
	var rows []model.OrcaWorker
	for i := 0; i < 10; i++ {
		id := fmt.Sprintf("w%d", i)
		startLocal(s, t0, id)
		rows = append(rows, orcaRow(id, "ready", "live"))
	}
	rows[3].State, rows[7].State = "succeeded", "succeeded"
	applyRows(s, t0.Add(time.Minute), rows...)
	wantSlots(t, s, t0.Add(time.Minute), 8)
}

// Only working agents on a local model take a slot.
func TestSlotsWithAMix(t *testing.T) {
	s := testStore()
	startLocal(s, t0, "run1", "run2", "ok", "stopping", "stopped", "failed", "gone", "asks")
	applyEvents(s, t0, startEvent("e-claude", "claude", "eng-tools", "claude-opus-5-6", "", "", t0))
	now := t0.Add(time.Minute)
	applyRows(s, now,
		orcaRow("run1", "ready", "live"),
		orcaRow("run2", "starting", "live"),
		orcaRow("ok", "succeeded", "live"),
		orcaRow("stopping", "stopping", "live"),
		orcaRow("stopped", "stopped", "live"),
		orcaRow("failed", "failed", "live"),
		orcaRow("gone", "ready", "exited"),
		orcaRow("asks", "ready", "live", "input"),
		orcaRow("claude", "ready", "live"),
	)
	wantSlots(t, s, now, 2)
}

// A finished worker that Orca reports live and unfinished again is working
// again, also when an event had finished it; a stop that did not go through
// is the same case.
func TestOrcaFollowUpWorkReopensAFinishedWorker(t *testing.T) {
	for _, over := range []string{"succeeded", "stopping"} {
		for _, doneEvent := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s/event=%v", over, doneEvent), func(t *testing.T) {
				s := testStore()
				startLocal(s, t0, "w1")
				applyRows(s, t0.Add(time.Second), orcaRow("w1", "ready", "live"))
				if doneEvent {
					applyEvents(s, t0.Add(50*time.Second), stateEvent("d1", "w1", model.EvAgentDone, model.StateDone, t0.Add(50*time.Second)))
				}
				applyRows(s, t0.Add(time.Minute), orcaRow("w1", over, "live"))
				wantSlots(t, s, t0.Add(time.Minute), 0)

				// Later than silentAfter, so a stale update time would show.
				again := t0.Add(20 * time.Minute)
				if !applyRows(s, again, orcaRow("w1", "ready", "live")) {
					t.Fatal("follow-up work must change the snapshot")
				}
				wantState(t, s, again, "w1", model.StateWorking)
				wantSlots(t, s, again, 1)
				if att := attentionOf(s.Snapshot(again).Attention, "agent"); len(att) != 0 {
					t.Errorf("attention = %+v, want none: the worker only just went on", att)
				}

				applyRows(s, again.Add(time.Minute), orcaRow("w1", "succeeded", "live"))
				wantState(t, s, again.Add(time.Minute), "w1", model.StateDone)
			})
		}
	}
}

// Orca's list shows an unanswered question ("input") and a pending decision
// gate ("approval"); other needs are not a wait.
func TestOrcaWaitingForAnAnswer(t *testing.T) {
	for _, need := range []string{"input", "approval"} {
		s := testStore()
		startLocal(s, t0, "w1")
		applyRows(s, t0.Add(time.Second), orcaRow("w1", "ready", "live", need))
		wantState(t, s, t0.Add(time.Second), "w1", model.StateWaiting)
		wantSlots(t, s, t0.Add(time.Second), 0)
		applyRows(s, t0.Add(time.Minute), orcaRow("w1", "ready", "live"))
		wantState(t, s, t0.Add(time.Minute), "w1", model.StateWorking)
		// A finished worker is over even with a question left open.
		applyRows(s, t0.Add(2*time.Minute), orcaRow("w1", "succeeded", "live", need))
		wantState(t, s, t0.Add(2*time.Minute), "w1", model.StateDone)
	}

	s := testStore()
	applyRows(s, t0, orcaRow("w1", "ready", "live", "guidance"))
	wantState(t, s, t0, "w1", model.StateWorking)

	// The collector decodes Orca's rows straight into the model.
	var row model.OrcaWorker
	if err := json.Unmarshal([]byte(`{"dispatchId":"w1","state":"ready","liveness":"live","attention":["input"]}`), &row); err != nil {
		t.Fatal(err)
	}
	if got := orcaState(row); got != model.StateWaiting {
		t.Fatalf("decoded row = %q, want waiting", got)
	}
}

// An event newer than Orca's verdict wins; an older one, such as a replay of
// the log after a restart, does not.
func TestEventsAgainstOrcasVerdict(t *testing.T) {
	at := func(d time.Duration) time.Time { return t0.Add(d) }

	t.Run("done event before Orca knows", func(t *testing.T) {
		s := testStore()
		startLocal(s, t0, "w1")
		applyRows(s, at(time.Second), orcaRow("w1", "ready", "live"))
		applyEvents(s, at(time.Minute), stateEvent("e", "w1", model.EvAgentDone, model.StateDone, at(time.Minute)))
		applyRows(s, at(61*time.Second), orcaRow("w1", "ready", "live"))
		wantState(t, s, at(61*time.Second), "w1", model.StateDone)
	})
	t.Run("the outcome an event reported stays", func(t *testing.T) {
		s := testStore()
		startLocal(s, t0, "w1")
		applyEvents(s, at(time.Minute), stateEvent("e", "w1", model.EvAgentDone, model.StateFailed, at(time.Minute)))
		applyRows(s, at(75*time.Second), orcaRow("w1", "succeeded", "live"))
		wantState(t, s, at(75*time.Second), "w1", model.StateFailed)
	})
	t.Run("a newer state event stands until the exit", func(t *testing.T) {
		s := testStore()
		startLocal(s, t0, "w1")
		applyRows(s, at(time.Minute), orcaRow("w1", "succeeded", "live"))
		applyEvents(s, at(2*time.Minute), stateEvent("e", "w1", model.EvAgentState, model.StateWorking, at(2*time.Minute)))
		applyRows(s, at(3*time.Minute), orcaRow("w1", "succeeded", "live"))
		wantState(t, s, at(3*time.Minute), "w1", model.StateWorking)
		applyRows(s, at(4*time.Minute), orcaRow("w1", "succeeded", "exited"))
		wantState(t, s, at(4*time.Minute), "w1", model.StateDone)
	})
	t.Run("an event after the exit does not keep the worker at its desk", func(t *testing.T) {
		for state, want := range map[string]string{"succeeded": model.StateDone, "failed": model.StateFailed, "ready": model.StateFailed} {
			s := testStore()
			applyRows(s, t0, orcaRow("w1", state, "exited"))
			startLocal(s, at(time.Second), "w1") // the start is logged late
			applyRows(s, at(5*time.Second), orcaRow("w1", state, "exited"))
			wantState(t, s, at(5*time.Second), "w1", want)
			wantSlots(t, s, at(5*time.Second), 0)
		}
	})
	t.Run("an event from before the exit that arrives after it changes nothing", func(t *testing.T) {
		s := testStore()
		startLocal(s, t0, "w1")
		applyRows(s, at(time.Minute), orcaRow("w1", "succeeded", "live"))
		applyRows(s, at(70*time.Second), orcaRow("w1", "succeeded", "exited"))
		applyEvents(s, at(75*time.Second), stateEvent("e", "w1", model.EvAgentState, model.StateWorking, at(65*time.Second)))
		wantState(t, s, at(75*time.Second), "w1", model.StateDone)
	})
	t.Run("a working event newer than the open question stands", func(t *testing.T) {
		s := testStore()
		startLocal(s, t0, "w1")
		applyRows(s, at(time.Minute), orcaRow("w1", "ready", "live", "input"))
		applyEvents(s, at(2*time.Minute), stateEvent("e", "w1", model.EvAgentState, model.StateWorking, at(2*time.Minute)))
		applyRows(s, at(3*time.Minute), orcaRow("w1", "ready", "live", "input"))
		wantState(t, s, at(3*time.Minute), "w1", model.StateWorking)
	})
	t.Run("a replayed log does not seat a finished worker", func(t *testing.T) {
		s := testStore()
		applyRows(s, at(time.Hour), orcaRow("w1", "succeeded", "live"))
		startLocal(s, t0, "w1")
		wantState(t, s, at(time.Second), "w1", model.StateDone)
	})
	t.Run("reviewing and blocked stay while the task is open", func(t *testing.T) {
		for _, state := range []string{model.StateReviewing, model.StateBlocked} {
			s := testStore()
			startLocal(s, t0, "w1")
			applyEvents(s, at(time.Second), stateEvent("e", "w1", model.EvAgentState, state, at(time.Second)))
			applyRows(s, at(time.Minute), orcaRow("w1", "ready", "live", "input"))
			wantState(t, s, at(time.Minute), "w1", state)
			applyRows(s, at(2*time.Minute), orcaRow("w1", "succeeded", "live"))
			wantState(t, s, at(2*time.Minute), "w1", model.StateDone)
		}
	})
}

// The silent rule and the 30-second finished window work together for Orca workers.
func TestOrcaFinishedKeepsSilentRuleAndRosterWindow(t *testing.T) {
	s := testStore()
	startLocal(s, t0, "quiet", "ended")
	quietRow := orcaRow("quiet", "ready", "live")
	quietRow.LastActivity = t0
	quietRow.AgentState = "working"
	rows := []model.OrcaWorker{quietRow, orcaRow("ended", "succeeded", "live")}
	applyRows(s, t0.Add(time.Second), rows...)

	// Within the 30-second finished window, the finished worker is still on the roster.
	within := t0.Add(20 * time.Second)
	applyRows(s, within, rows...)
	snap := s.Snapshot(within)
	if ids := roleIDs(snap, "eng-tools"); len(ids) != 2 {
		t.Fatalf("roster at 20s = %v, want both workers inside finishedWindow", ids)
	}

	// Past the 30-second finished window, the finished worker is dropped even
	// though its terminal is still live, and the unchanged row does not bring
	// it back.
	afterWindow := t0.Add(35 * time.Second)
	s.Snapshot(afterWindow)
	applyRows(s, afterWindow, rows...)
	snap = s.Snapshot(afterWindow)
	if _, ok := findAgent(snap, "ended"); ok {
		t.Fatal("a worker finished longer ago than finishedWindow is still shown")
	}
	if ids := roleIDs(snap, "eng-tools"); len(ids) != 1 || ids[0] != "quiet" {
		t.Fatalf("roster at 35s = %v, want only the quiet worker", ids)
	}

	// Past silentAfter, the quiet worker is flagged stuck and stays on the roster.
	late := t0.Add(12 * time.Minute)
	applyRows(s, late, rows...)
	snap = s.Snapshot(late)
	att := attentionOf(snap.Attention, "agent")
	if len(att) != 1 || att[0].Ref != "quiet" {
		t.Fatalf("attention = %+v, want only the quiet worker as stuck/silent", att)
	}
	if ids := roleIDs(snap, "eng-tools"); len(ids) != 1 || ids[0] != "quiet" {
		t.Fatalf("roster at 12m = %v, want only the quiet worker", ids)
	}
}
