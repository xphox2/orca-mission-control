package store

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/xphox2/orca-mission-control/internal/model"
)

const mins = time.Minute

func stuckAt(s *Store, id string, at time.Time) string {
	a, _ := findAgent(s.Snapshot(at), id)
	return a.StuckReason
}

func unread(snap model.Snapshot) []model.Attention {
	var out []model.Attention
	for _, att := range attentionOf(snap.Attention, "stale") {
		if att.Ref == activityRef {
			out = append(out, att)
		}
	}
	return out
}

// termRow is a live worker whose terminal was read.
func termRow(id, state string, since time.Time) model.OrcaWorker {
	r := orcaRow(id, "ready", "live")
	r.ActivityRead, r.TerminalListed = true, true
	r.AgentState, r.AgentStateSince, r.LastActivity = state, since, since
	return r
}

// Orca says "done" of a session that was only opened, as of one whose turn is
// over. Only a worker that was at work can have stopped.
func TestNewWorkerIsStartingNotStopped(t *testing.T) {
	poll := func(s *Store, from, to time.Time, row model.OrcaWorker) {
		for at := from; !at.After(to); at = at.Add(5 * time.Second) {
			applyRows(s, at, row)
		}
	}
	noState := orcaRow("w1", "ready", "live") // the agent has reported nothing yet
	noState.ActivityRead, noState.TerminalListed = true, true
	for name, row := range map[string]model.OrcaWorker{
		"session start reported": termRow("w1", "done", t0.Add(2*time.Second)),
		"nothing reported yet":   noState,
		"idle since an old job":  func() model.OrcaWorker { r := termRow("w1", "done", t0.Add(-time.Hour)); r.TurnSeen = true; return r }(),
	} {
		t.Run(name, func(t *testing.T) {
			s := testStore()
			startLocal(s, t0, "w1")
			poll(s, t0.Add(5*time.Second), t0.Add(9*mins), row)
			a, _ := findAgent(s.Snapshot(t0.Add(9*mins)), "w1")
			if a.Stuck || !a.Starting {
				t.Fatalf("at 9m: stuck = %q, starting = %v; want starting", a.StuckReason, a.Starting)
			}
			poll(s, t0.Add(9*mins), t0.Add(11*mins), row)
			snap := s.Snapshot(t0.Add(11 * mins))
			att := attentionOf(snap.Attention, "agent")
			if len(att) != 1 || !strings.Contains(att[0].Text, "not started") || !att[0].Since.Equal(t0) {
				t.Fatalf("at 11m: attention = %+v, want not started since the start", att)
			}
			if a, _ := findAgent(snap, "w1"); a.Starting {
				t.Error("at 11m: not started and starting at once")
			}

			// It gets going after all, and then really stops.
			busy := t0.Add(12 * mins)
			applyRows(s, busy, termRow("w1", "working", busy))
			if a, _ := findAgent(s.Snapshot(busy), "w1"); a.Stuck || a.Starting {
				t.Fatalf("at work: %+v, want neither stuck nor starting", a)
			}
			idle := termRow("w1", "done", busy.Add(mins))
			applyRows(s, busy.Add(mins), idle)
			if got := stuckAt(s, "w1", busy.Add(2*mins)); got != "" {
				t.Errorf("a minute after its turn: stuck = %q", got)
			}
			if got := stuckAt(s, "w1", busy.Add(4*mins)); got != "stopped without reporting" {
				t.Errorf("three minutes after its turn: stuck = %q", got)
			}
		})
	}
}

// After a restart the store has not seen the worker at work. The row says that
// a turn has ended since the job began.
func TestStoppedBeforeARestartIsStillFound(t *testing.T) {
	now := t0.Add(20 * mins)
	for name, startEvents := range map[string]bool{"with a start event": true, "known to Orca only": false} {
		s := testStore()
		if startEvents {
			startLocal(s, t0, "w1")
		}
		row := termRow("w1", "done", t0.Add(5*mins))
		row.TurnSeen = true
		applyRows(s, now, row)
		if got := stuckAt(s, "w1", now); got != "stopped without reporting" {
			t.Errorf("%s: stuck = %q", name, got)
		}
	}
}

// Follow-up work begins a new job: what was seen before does not count.
func TestFollowUpWorkIsStartingAgain(t *testing.T) {
	s := testStore()
	startLocal(s, t0, "w1")
	applyRows(s, t0.Add(mins), termRow("w1", "working", t0.Add(mins)))
	over := orcaRow("w1", "succeeded", "live")
	applyRows(s, t0.Add(5*mins), over)
	s.Snapshot(t0.Add(20 * mins)) // cleared
	again := t0.Add(30 * mins)
	row := termRow("w1", "done", t0.Add(5*mins))
	row.TurnSeen = true
	applyRows(s, again, row)
	a, ok := findAgent(s.Snapshot(again.Add(5*mins)), "w1")
	if !ok || a.Stuck {
		t.Errorf("five minutes into the follow-up: %+v (ok=%v), want shown and not stuck", a, ok)
	}
	if got := stuckAt(s, "w1", again.Add(11*mins)); got != "not started" {
		t.Errorf("eleven minutes into the follow-up: stuck = %q", got)
	}
}

// When `orca worktree ps` fails, what was known stays and is marked as old.
// Nobody stops being stuck, nobody becomes stuck for not having been asked.
func TestUnreadActivityKeepsWhatWasKnown(t *testing.T) {
	s := testStore()
	startLocal(s, t0, "perm", "stopped", "busy")
	perm := termRow("perm", "working", t0.Add(mins))
	perm.WaitingForPermission = true
	busy, idle := termRow("busy", "working", t0.Add(5*mins)), termRow("stopped", "done", t0.Add(2*mins))
	applyRows(s, t0.Add(mins), termRow("stopped", "working", t0.Add(mins)), perm, busy)
	applyRows(s, t0.Add(5*mins), perm, idle, busy)

	fail := func(at time.Time) {
		s.Apply(model.Patch{Source: "orca", OrcaActivityError: "orca worktree ps: no answer in 3s", Orca: []model.OrcaWorker{
			orcaRow("perm", "ready", "live"), orcaRow("stopped", "ready", "live"), orcaRow("busy", "ready", "live"),
		}}, nil, 5*time.Second, at)
	}
	fail(t0.Add(5*mins + 5*time.Second))
	if att := unread(s.Snapshot(t0.Add(5*mins + 6*time.Second))); len(att) != 0 {
		t.Errorf("after one failure: %+v, want no alarm yet", att)
	}
	at := t0.Add(40 * mins)
	fail(at)
	snap := s.Snapshot(at)
	want := map[string]string{"perm": "waiting for permission", "stopped": "stopped without reporting", "busy": ""}
	for id, reason := range want {
		a, _ := findAgent(snap, id)
		if a.StuckReason != reason || !a.ActivityOld || a.LastActivity.IsZero() {
			t.Errorf("%s: stuck = %q, old = %v, last activity %v; want %q, old and known", id, a.StuckReason, a.ActivityOld, a.LastActivity, reason)
		}
	}
	for _, att := range attentionOf(snap.Attention, "agent") {
		if att.Ref == "perm" && !att.Since.Equal(t0.Add(mins)) {
			t.Errorf("the prompt counts from %v, want from when it was first seen", att.Since)
		}
	}
	if att := unread(snap); len(att) != 1 || !strings.Contains(att[0].Text, "no answer in 3s") {
		t.Errorf("attention = %+v, want one line that the activity is not known", att)
	}

	// It answers again: the prompt is gone, the data is fresh.
	perm.WaitingForPermission = false
	applyRows(s, at.Add(mins), perm, idle, termRow("busy", "working", at))
	snap = s.Snapshot(at.Add(mins))
	if a, _ := findAgent(snap, "perm"); a.ActivityOld || a.StuckReason == "waiting for permission" {
		t.Errorf("after an answer: %+v", a)
	}
	if att := unread(snap); len(att) != 0 {
		t.Errorf("attention = %+v, want none", att)
	}
}

// The worker listing failing says nothing about the workers either.
func TestOrcaOutageMakesNobodySilent(t *testing.T) {
	s := testStore()
	startLocal(s, t0, "w1")
	applyRows(s, t0.Add(mins), termRow("w1", "working", t0.Add(mins)))
	at := t0.Add(30 * mins)
	s.Apply(model.Patch{Source: "orca"}, errors.New("orca is not running"), 5*time.Second, at)
	if got := stuckAt(s, "w1", at); got != "" {
		t.Errorf("stuck = %q while Orca cannot be asked", got)
	}
}

// An agent known only from events is at work while they are recent, waits when
// it says so, and does not work for ever after its last one.
func TestAgentKnownOnlyFromEvents(t *testing.T) {
	s := testStore()
	lead := func(id, state string, at time.Time) {
		ev := stateEvent(id, "lead", model.EvAgentState, state, at)
		ev.Agent.Role, ev.Agent.Model = "eng-tools", localModel
		applyEvents(s, at, ev)
	}
	lead("a", model.StateWorking, t0)
	applyRows(s, t0.Add(mins)) // Orca lists nobody, which is nothing about the lead
	if a := wantState(t, s, t0.Add(29*mins), "lead", model.StateWorking); a.Stuck {
		t.Errorf("stuck = %q", a.StuckReason)
	}
	wantSlots(t, s, t0.Add(29*mins), 1)
	if a := wantState(t, s, t0.Add(31*mins), "lead", model.StateIdle); a.Stuck {
		t.Errorf("stuck = %q", a.StuckReason)
	}
	wantSlots(t, s, t0.Add(31*mins), 0)
	wantState(t, s, t0.Add(59*mins), "lead", model.StateIdle)
	wantGone(t, s, t0.Add(61*mins), "lead")

	back := t0.Add(70 * mins)
	lead("b", model.StateWorking, back)
	if a := wantState(t, s, back, "lead", model.StateWorking); a.Role != "eng-tools" {
		t.Errorf("back with role %q", a.Role)
	}
	lead("c", model.StateWaiting, back.Add(mins))
	wantState(t, s, back.Add(24*time.Hour), "lead", model.StateWaiting)
	lead("d", model.StateIdle, back.Add(25*time.Hour))
	wantState(t, s, back.Add(25*time.Hour+29*mins), "lead", model.StateIdle)
	wantGone(t, s, back.Add(25*time.Hour+31*mins), "lead")
}

// A worker that Orca dropped before the dashboard was restarted is reported,
// but only when the listing covers every run, and not when it is old.
func TestDispatchNeverListedByOrca(t *testing.T) {
	list := func(s *Store, all bool, at time.Time) {
		s.Apply(model.Patch{Source: "orca", Orca: []model.OrcaWorker{}, OrcaAll: all}, nil, 5*time.Second, at)
	}
	for _, all := range []bool{true, false} {
		s := testStore()
		startLocal(s, t0, "ctx_recent")
		startLocal(s, t0.Add(-5*time.Hour), "ctx_old")
		applyEvents(s, t0, stateEvent("o", "ctx_oldwait", model.EvAgentState, model.StateWaiting, t0.Add(-5*time.Hour)))
		list(s, all, t0.Add(mins))
		list(s, all, t0.Add(4*mins))
		snap := s.Snapshot(t0.Add(4 * mins))
		if len(snap.Agents) != 1 {
			t.Errorf("all=%v: agents = %+v, want only the recent one", all, snap.Agents)
		}
		want := ""
		if all {
			want = "no longer listed by Orca"
		}
		if got := stuckAt(s, "ctx_recent", t0.Add(4*mins)); got != want {
			t.Errorf("all=%v: stuck = %q, want %q", all, got, want)
		}
		if got := stuckAt(s, "ctx_recent", t0.Add(24*time.Hour)); got != want {
			t.Errorf("all=%v: a day later stuck = %q, want %q", all, got, want)
		}
	}
}

// An idle agent that Orca stops listing is reported, not dropped.
func TestIdleAgentMissingFromOrcasList(t *testing.T) {
	s := testStore()
	startLocal(s, t0, "w1")
	applyEvents(s, t0.Add(time.Second), stateEvent("i", "w1", model.EvAgentState, model.StateIdle, t0.Add(time.Second)))
	applyRows(s, t0.Add(2*time.Second), orcaRow("w1", "ready", "live"))
	for at := 5 * time.Second; at <= 135*time.Second; at += 5 * time.Second {
		applyRows(s, t0.Add(at))
		if a, ok := findAgent(s.Snapshot(t0.Add(at)), "w1"); !ok || (a.Stuck && at <= 125*time.Second) {
			t.Fatalf("at %s: %+v (ok=%v), want shown and not stuck", at, a, ok)
		}
	}
	if got := stuckAt(s, "w1", t0.Add(135*time.Second)); got != "no longer listed by Orca" {
		t.Errorf("at 2m15s: stuck = %q", got)
	}
}

// A worker that starts and fails between two listings is news all the same.
func TestWorkerFirstSeenAlreadyFailed(t *testing.T) {
	s := testStore()
	applyRows(s, t0, orcaRow("old", "failed", "exited"))
	now := t0.Add(5 * time.Second)
	applyRows(s, now, orcaRow("old", "failed", "exited"), orcaRow("new", "failed", "exited"))
	snap := s.Snapshot(now)
	if att := attentionOf(snap.Attention, "agent"); len(att) != 1 || att[0].Ref != "new" {
		t.Errorf("attention = %+v, want the new failure only", att)
	}
	if len(doneLines(snap, "new")) != 1 || len(doneLines(snap, "old")) != 0 {
		t.Errorf("feed = %+v, want a line for the new failure only", snap.Feed)
	}
}

// The dashboard was up when the job began, so its failure is news even though
// Orca could not be listed until now.
func TestFailureBeforeTheFirstListingIsNews(t *testing.T) {
	s := testStore()
	applyEvents(s, t0, startEvent("s0", "before", "eng-tools", localModel, "", "old", t0.Add(-time.Hour)))
	startLocal(s, t0.Add(mins), "during")
	now := t0.Add(3 * mins)
	applyRows(s, now, orcaRow("before", "failed", "exited"), orcaRow("during", "failed", "exited"))
	att := attentionOf(s.Snapshot(now).Attention, "agent")
	if len(att) != 1 || att[0].Ref != "during" {
		t.Errorf("attention = %+v, want the job that ran while the dashboard was up", att)
	}
}

// Two jobs of one agent are two lines with their own IDs, and the agent's own
// report replaces the line of its last job only.
func TestCompletionLinesOfTwoJobs(t *testing.T) {
	s := testStore()
	startLocal(s, t0, "w1")
	applyRows(s, t0, orcaRow("w1", "ready", "live"))
	applyRows(s, t0.Add(mins), orcaRow("w1", "failed", "live"))
	applyRows(s, t0.Add(2*mins), orcaRow("w1", "ready", "live"))
	second := t0.Add(3 * mins)
	early := stateEvent("own1", "w1", model.EvAgentDone, model.StateDone, second)
	applyEvents(s, second, early)
	if got := doneLines(s.Snapshot(second), "w1"); len(got) != 2 {
		t.Errorf("lines = %+v, want the first job's and the agent's own", got)
	}
	applyRows(s, second.Add(mins), orcaRow("w1", "succeeded", "live"))
	applyRows(s, second.Add(2*mins), orcaRow("w1", "ready", "live"))
	applyRows(s, second.Add(3*mins), orcaRow("w1", "failed", "live"))
	seen := map[string]bool{}
	lines := doneLines(s.Snapshot(second.Add(3*mins)), "w1")
	for _, ev := range lines {
		seen[ev.ID] = true
	}
	if len(lines) != 3 || len(seen) != 3 {
		t.Errorf("lines = %+v, want three with three IDs", lines)
	}
}

// The harness before a provider is no part of the model's name.
func TestHarnessPrefixIsNoModel(t *testing.T) {
	s := testStore()
	startLocal(s, t0, "w1")
	row := orcaRow("w1", "ready", "live")
	row.Agent = "opencode/" + localModel
	applyRows(s, t0, row)
	if a, _ := findAgent(s.Snapshot(t0), "w1"); a.ActualModel != localModel {
		t.Errorf("actual model = %q, want %q", a.ActualModel, localModel)
	}
	wantSlots(t, s, t0, 1)
}

// The turn of the job before may end after the next job on the same terminal
// has begun. That is no work on the new job, so the new job has not stopped.
func TestTurnOfAnEarlierJobIsNoWorkOnThisOne(t *testing.T) {
	on := func(row model.OrcaWorker) model.OrcaWorker { row.Terminal = "term_1"; return row }
	oldTurn, start := t0.Add(mins), t0.Add(5*mins)
	ended := func(id string, at time.Time) model.OrcaWorker {
		row := on(termRow(id, "done", at))
		row.TurnSeen = true
		return row
	}
	for _, tt := range []struct {
		name     string
		id       string // the worker with the second job
		seenBusy bool   // the old turn is still seen going on during the second job
		cleared  bool   // the first job has left the screen before
	}{
		{"another worker, old turn seen", "w2", true, false},
		{"another worker, old turn just over", "w2", false, false},
		{"another worker, first one cleared", "w2", true, true},
		{"follow-up work, old turn seen", "w1", true, false},
		{"follow-up work, old turn just over", "w1", false, false},
		{"follow-up work, cleared before", "w1", true, true},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := testStore()
			startLocal(s, t0, "w1")
			applyRows(s, oldTurn, on(termRow("w1", "working", oldTurn)))
			over := on(termRow("w1", "working", oldTurn))
			over.State = "succeeded"
			applyRows(s, start.Add(-mins), over)
			if tt.cleared {
				s.Snapshot(start)
			}
			if tt.id != "w1" {
				startLocal(s, start, tt.id)
			}
			at := start.Add(time.Second)
			if tt.seenBusy {
				rows := []model.OrcaWorker{on(termRow(tt.id, "working", oldTurn))}
				if tt.id != "w1" {
					rows = append(rows, over) // Orca still lists the first worker
				}
				applyRows(s, at, rows...)
			}
			row := ended(tt.id, start.Add(5*time.Second))
			for at = start.Add(6 * time.Second); at.Before(start.Add(9 * mins)); at = at.Add(5 * time.Second) {
				applyRows(s, at, row)
			}
			if got := stuckAt(s, tt.id, at); got != "" {
				t.Errorf("nine minutes into the second job: stuck = %q", got)
			}
			if got := stuckAt(s, tt.id, start.Add(11*mins)); got != "not started" {
				t.Errorf("eleven minutes into the second job: stuck = %q", got)
			}
			// A turn of its own, even one that no poll saw going on, does count.
			end := start.Add(12 * mins)
			applyRows(s, end, ended(tt.id, end))
			if got := stuckAt(s, tt.id, end.Add(3*mins)); got != "stopped without reporting" {
				t.Errorf("after its own turn: stuck = %q", got)
			}
		})
	}
}

// The first turn often begins just before the start event is written. It is
// this job's all the same.
func TestTurnFromJustBeforeTheStartEventCounts(t *testing.T) {
	s := testStore()
	startLocal(s, t0, "w1")
	busy := termRow("w1", "working", t0.Add(-3*time.Second))
	busy.Terminal = "term_1"
	applyRows(s, t0.Add(time.Second), busy)
	idle := termRow("w1", "done", t0.Add(mins))
	idle.Terminal, idle.TurnSeen = "term_1", true
	applyRows(s, t0.Add(mins), idle)
	if got := stuckAt(s, "w1", t0.Add(4*mins)); got != "stopped without reporting" {
		t.Errorf("stuck = %q", got)
	}
}

// Orca lists the worker as unfinished, but its terminal is gone from the
// activity listing: nothing else can tell that it is stuck.
func TestTerminalNoLongerListed(t *testing.T) {
	const gone = "terminal no longer listed"
	missing := orcaRow("w1", "ready", "live")
	missing.ActivityRead = true
	lose := func() *Store { // at work at 1m, gone since 2m
		s := testStore()
		startLocal(s, t0, "w1")
		applyRows(s, t0.Add(mins), termRow("w1", "working", t0.Add(mins)))
		applyRows(s, t0.Add(2*mins), missing)
		return s
	}

	s := lose()
	applyRows(s, t0.Add(11*mins), missing)
	if got := stuckAt(s, "w1", t0.Add(11*mins)); got != "" {
		t.Errorf("gone for nine minutes: stuck = %q", got)
	}
	applyRows(s, t0.Add(13*mins), missing)
	att := attentionOf(s.Snapshot(t0.Add(13*mins)).Attention, "agent")
	if len(att) != 1 || !strings.Contains(att[0].Text, gone) || !att[0].Since.Equal(t0.Add(2*mins)) {
		t.Errorf("gone for eleven minutes: attention = %+v", att)
	}
	applyRows(s, t0.Add(14*mins), termRow("w1", "working", t0.Add(14*mins)))
	if got := stuckAt(s, "w1", t0.Add(14*mins)); got != "" {
		t.Errorf("listed again: stuck = %q", got)
	}

	// While the listing cannot be read, the terminal is not known to be gone.
	s = lose()
	applyRows(s, t0.Add(13*mins), orcaRow("w1", "ready", "live"))
	if got := stuckAt(s, "w1", t0.Add(13*mins)); got != "" {
		t.Errorf("not read since: stuck = %q", got)
	}

	// A finished worker's terminal may go; follow-up work counts from its start.
	s = lose()
	over := missing
	over.State = "succeeded"
	applyRows(s, t0.Add(20*mins), over)
	if got := stuckAt(s, "w1", t0.Add(20*mins)); got != "" {
		t.Errorf("finished: stuck = %q", got)
	}
	applyRows(s, t0.Add(21*mins), missing)
	if got := stuckAt(s, "w1", t0.Add(30*mins)); got != "" {
		t.Errorf("nine minutes into follow-up work: stuck = %q", got)
	}
	applyRows(s, t0.Add(32*mins), missing)
	if got := stuckAt(s, "w1", t0.Add(32*mins)); got != gone {
		t.Errorf("eleven minutes into follow-up work: stuck = %q", got)
	}
}

// A terminal that was gone before the dashboard started is never seen at all.
// The worker is stuck for the same reason, counted from the first look at it.
func TestTerminalGoneBeforeTheDashboardStarted(t *testing.T) {
	const gone = "terminal no longer listed"
	for _, liveness := range []string{"live", "unverifiable"} {
		missing := orcaRow("w1", "ready", liveness)
		missing.ActivityRead = true
		s := testStore()
		first := t0.Add(5 * time.Hour) // the job began long before
		startLocal(s, t0, "w1")
		for at := time.Duration(0); at <= 10*mins; at += 5 * time.Second {
			applyRows(s, first.Add(at), missing)
			if got := stuckAt(s, "w1", first.Add(at+4*time.Second)); got != "" {
				t.Fatalf("%s: %s after the first look: stuck = %q", liveness, at, got)
			}
		}
		applyRows(s, first.Add(10*mins+5*time.Second), missing)
		att := attentionOf(s.Snapshot(first.Add(10*mins+5*time.Second)).Attention, "agent")
		if len(att) != 1 || !strings.Contains(att[0].Text, gone) || !att[0].Since.Equal(first) {
			t.Errorf("%s: attention = %+v, want %q since the first look", liveness, att, gone)
		}

		// It says something: not stuck until it has been quiet as long again.
		said := first.Add(11 * mins)
		applyEvents(s, said, stateEvent("said", "w1", model.EvAgentState, model.StateWorking, said))
		applyRows(s, said.Add(9*mins), missing)
		if got := stuckAt(s, "w1", said.Add(9*mins)); got != "" {
			t.Errorf("%s: nine minutes after its event: stuck = %q", liveness, got)
		}
		applyRows(s, said.Add(11*mins), missing)
		if got := stuckAt(s, "w1", said.Add(11*mins)); got != gone {
			t.Errorf("%s: eleven minutes after its event: stuck = %q", liveness, got)
		}
	}
}

// Only a listing shows that a terminal is missing: time that passes without one
// does not count, also when nothing has said yet that the listing is late.
func TestTerminalGoneCountsListingsNotTime(t *testing.T) {
	missing := orcaRow("w1", "ready", "live")
	missing.ActivityRead = true
	s := testStore()
	startLocal(s, t0, "w1")
	applyRows(s, t0.Add(mins), termRow("w1", "working", t0.Add(mins)))
	applyRows(s, t0.Add(2*mins), missing)
	applyRows(s, t0.Add(11*mins), missing)
	if got := stuckAt(s, "w1", t0.Add(13*mins)); got != "" {
		t.Errorf("last looked at after nine minutes: stuck = %q", got)
	}
}

// A terminal that is listed without a state or a time is there all the same.
func TestListedTerminalWithoutStateIsNotGone(t *testing.T) {
	s := testStore()
	startLocal(s, t0, "w1")
	applyRows(s, t0.Add(mins), termRow("w1", "working", t0.Add(mins)))
	bare := orcaRow("w1", "ready", "live")
	bare.ActivityRead, bare.TerminalListed = true, true
	for at := 2 * mins; at <= 30*mins; at += mins {
		applyRows(s, t0.Add(at), bare)
		if got := stuckAt(s, "w1", t0.Add(at)); got != "" {
			t.Fatalf("at %s: stuck = %q", at, got)
		}
	}
}

// A worker that Orca cannot call live and that never begins is found as well.
func TestWorkerThatNeverBecomesLiveIsFound(t *testing.T) {
	s := testStore()
	row := termRow("w1", "done", t0)
	row.State, row.Liveness = "start_unknown", "unverifiable"
	applyRows(s, t0, row)
	applyRows(s, t0.Add(9*mins), row)
	if got := stuckAt(s, "w1", t0.Add(9*mins)); got != "" {
		t.Errorf("after nine minutes: stuck = %q", got)
	}
	applyRows(s, t0.Add(11*mins), row)
	if got := stuckAt(s, "w1", t0.Add(11*mins)); got != "not started" {
		t.Errorf("after eleven minutes: stuck = %q", got)
	}
}

// A worker that is at work when Orca first lists it is not starting.
func TestFirstListedAtWorkIsNotStarting(t *testing.T) {
	s := testStore()
	applyRows(s, t0)
	at := t0.Add(5 * time.Second)
	applyRows(s, at, termRow("w1", "working", at))
	if a, ok := findAgent(s.Snapshot(at), "w1"); !ok || a.Starting {
		t.Errorf("agent = %+v (ok=%v), want shown and not starting", a, ok)
	}
}

// While the worker listing fails, or stops before a worker's row, what is known
// of that worker's terminal is marked as old.
func TestActivityIsOldWhileTheWorkerListingFails(t *testing.T) {
	s := testStore()
	startLocal(s, t0, "w1", "w2")
	rows := func(at time.Time) []model.OrcaWorker {
		return []model.OrcaWorker{termRow("w1", "working", at), termRow("w2", "working", at)}
	}
	old := func(at time.Time, w1, w2 bool) {
		t.Helper()
		snap := s.Snapshot(at)
		for id, want := range map[string]bool{"w1": w1, "w2": w2} {
			if a, _ := findAgent(snap, id); a.ActivityOld != want {
				t.Errorf("%s: activity old = %v, want %v", id, a.ActivityOld, want)
			}
		}
	}
	applyRows(s, t0.Add(mins), rows(t0.Add(mins))...)
	old(t0.Add(mins), false, false)
	s.Apply(model.Patch{Source: "orca"}, errors.New("orca is not running"), 5*time.Second, t0.Add(2*mins))
	old(t0.Add(2*mins), true, true)
	s.Apply(model.Patch{Source: "orca", Orca: rows(t0.Add(3 * mins))[:1]}, errors.New("page 2: timeout"), 5*time.Second, t0.Add(3*mins))
	old(t0.Add(3*mins), false, true)
	applyRows(s, t0.Add(4*mins), rows(t0.Add(4*mins))...)
	old(t0.Add(4*mins), false, false)
}

// An activity listing that was read but lacks unfinished workers, because it was
// cut short or late, is announced like one that failed.
func TestActivityListingThatLacksWorkersIsAnnounced(t *testing.T) {
	for name, tt := range map[string]struct {
		state string
		want  int
	}{"unfinished": {"ready", 1}, "finished": {"succeeded", 0}} {
		s := testStore()
		startLocal(s, t0, "w1")
		row := orcaRow("w1", tt.state, "live")
		row.Terminal = "term_1"
		for at := time.Duration(0); at <= 20*time.Second; at += 5 * time.Second {
			applyRows(s, t0.Add(at), row)
		}
		if att := unread(s.Snapshot(t0.Add(20 * time.Second))); len(att) != tt.want {
			t.Errorf("%s: attention = %+v, want %d line(s)", name, att, tt.want)
		}
	}
}

// The source says when Orca lists the workers of one run only, and when the list
// does not say what it covers.
func TestOneRunOnlyIsSaidAtTheSource(t *testing.T) {
	s := testStore()
	for i, tt := range []struct{ scope, want string }{{"all", ""}, {"bound", "one run only"}, {"flag", "one run only"}, {"", "not every run"}} {
		at := t0.Add(time.Duration(i) * time.Second)
		changed := s.Apply(model.Patch{Source: "orca", Orca: []model.OrcaWorker{}, OrcaAll: tt.scope == "all", OrcaScope: tt.scope}, nil, 5*time.Second, at)
		if got := s.Snapshot(at).Sources[0].Note; got != tt.want {
			t.Errorf("scope %q: note = %q, want %q", tt.scope, got, tt.want)
		}
		if tt.scope == "bound" && !changed {
			t.Error("a new note is not reported as a change")
		}
	}
}

// An agent that is not an Orca worker, such as the lead's own session, has no
// terminal Orca could report on: its last event is its last activity, so the
// pages do not call its activity unknown.
func TestAgentOutsideOrcaShowsItsLastEventAsActivity(t *testing.T) {
	s := testStore()
	applyEvents(s, t0, startEvent("start-lead", "lead", "executive", "some-model", "", "leading", t0))
	applyEvents(s, t0.Add(3*mins), stateEvent("lead-2", "lead", "agent.state", "working", t0.Add(3*mins)))
	a, ok := findAgent(s.Snapshot(t0.Add(4*mins)), "lead")
	if !ok {
		t.Fatal("agent lead missing")
	}
	if !a.LastActivity.Equal(t0.Add(3 * mins)) {
		t.Errorf("last activity = %v, want the time of its last event %v", a.LastActivity, t0.Add(3*mins))
	}
	if a.Stuck {
		t.Errorf("an agent outside Orca must not be called stuck: %q", a.StuckReason)
	}
}

// A worker that Orca cannot call live is found by every rule, like a live one,
// with and without events of its own, and stays on screen until then.
func TestStuckRulesDoNotNeedALiveWorker(t *testing.T) {
	with := func(row model.OrcaWorker, change func(*model.OrcaWorker)) model.OrcaWorker {
		change(&row)
		return row
	}
	busy := termRow("w1", "working", t0.Add(mins))
	ended := with(termRow("w1", "done", t0.Add(2*mins)), func(r *model.OrcaWorker) { r.TurnSeen = true })
	gone := orcaRow("w1", "ready", "live")
	gone.ActivityRead = true
	for _, tt := range []struct {
		want  string
		first model.OrcaWorker // at one minute
		then  model.OrcaWorker // from two minutes on
		after time.Duration    // stuck by then, and not a minute and a half before
	}{
		{"waiting for permission", busy, with(busy, func(r *model.OrcaWorker) { r.WaitingForPermission = true }), 2 * mins},
		{"waiting for an answer", busy, with(busy, func(r *model.OrcaWorker) { r.Attention = []string{"input"} }), 2 * mins},
		{"terminal no longer listed", busy, gone, 13 * mins},
		{"not started", termRow("w1", "done", t0), termRow("w1", "done", t0), 11*mins + 30*time.Second},
		{"stopped without reporting", busy, ended, 5 * mins},
		{"silent for", busy, busy, 12 * mins},
	} {
		for _, liveness := range []string{"live", "unverifiable", ""} {
			for _, events := range []bool{true, false} {
				s := testStore()
				if events {
					startLocal(s, t0, "w1")
				}
				tt.first.Liveness, tt.then.Liveness = liveness, liveness
				applyRows(s, t0.Add(mins), tt.first)
				for at := 2 * mins; at <= tt.after; at += 30 * time.Second {
					applyRows(s, t0.Add(at), tt.then)
					got := stuckAt(s, "w1", t0.Add(at))
					if at <= tt.after-90*time.Second && got != "" {
						t.Errorf("%s, liveness %q, events %v: stuck = %q already at %s", tt.want, liveness, events, got, at)
					}
				}
				if got := stuckAt(s, "w1", t0.Add(tt.after)); !strings.HasPrefix(got, tt.want) {
					t.Errorf("%s, liveness %q, events %v: stuck = %q", tt.want, liveness, events, got)
				}
			}
		}
	}
}

// Orca has the worker and does not say that it is over, so it stays on screen
// however long it works, and is found when it stops. One that had left, because
// only its events were known, comes back with its row.
func TestWorkerThatOrcaCannotCallLiveStaysOnScreen(t *testing.T) {
	at := func(state string, now time.Time) model.OrcaWorker {
		row := termRow("w1", state, now)
		row.Liveness = "unverifiable"
		return row
	}
	for _, left := range []bool{false, true} {
		s, now := testStore(), t0
		if left {
			applyEvents(s, now, stateEvent("i", "w1", model.EvAgentState, model.StateIdle, now))
			now = now.Add(40 * mins)
			wantGone(t, s, now, "w1")
		}
		for end := now.Add(40 * mins); now.Before(end); now = now.Add(mins) {
			applyRows(s, now, at("working", now))
			if a, ok := findAgent(s.Snapshot(now), "w1"); !ok || a.Stuck {
				t.Fatalf("left=%v: at %s: %+v (ok=%v), want shown and not stuck", left, now, a, ok)
			}
		}
		stopped := at("done", now)
		applyRows(s, now, stopped)
		applyRows(s, now.Add(3*mins), stopped)
		if got := stuckAt(s, "w1", now.Add(3*mins)); got != "stopped without reporting" {
			t.Errorf("left=%v: stuck = %q", left, got)
		}
	}
}

// Every poll finds the terminal missing again. That is no news: else the page
// would be drawn again every five seconds.
func TestUnchangedMissingTerminalIsNoNews(t *testing.T) {
	s := testStore()
	startLocal(s, t0, "w1")
	missing := orcaRow("w1", "ready", "live")
	missing.ActivityRead = true
	applyRows(s, t0.Add(mins), missing)
	if applyRows(s, t0.Add(mins+5*time.Second), missing) {
		t.Error("an unchanged row with a missing terminal is reported as a change")
	}
}

// A listing shows that a worker is gone when it covers every run, or the same one
// as the listing that had the worker. Any other says nothing about it: what is
// known of the worker is old, and nobody is stuck for not being in it.
func TestOnlyAListingOfTheSameScopeShowsAWorkerMissing(t *testing.T) {
	type scope struct{ source, run string }
	all, runA, runB, mixed := scope{"all", ""}, scope{"bound", "a"}, scope{"bound", "b"}, scope{model.OrcaScopeMixed, ""}
	flagA, flagNone, boundNone := scope{"flag", "a"}, scope{"flag", ""}, scope{"bound", ""} // the last two do not say which run
	none, newer := scope{"", ""}, scope{"of a newer Orca", "a"}
	for _, tt := range []struct {
		had, lacks scope
		gone       bool
	}{
		{all, all, true}, {runA, all, true}, {runA, runA, true},
		{all, mixed, false}, {all, runA, false}, {runA, runB, false}, {runA, mixed, false}, {mixed, mixed, false},
		{flagA, runA, true}, {flagA, runB, false}, {flagNone, boundNone, false}, {boundNone, boundNone, false}, {boundNone, all, true},
		{none, none, false}, {all, none, false}, {none, runA, false}, {none, all, true}, {newer, newer, false},
	} {
		s := testStore()
		startLocal(s, t0, "ctx_1")
		list := func(at time.Time, sc scope, rows ...model.OrcaWorker) {
			s.Apply(model.Patch{Source: "orca", Orca: append([]model.OrcaWorker{}, rows...),
				OrcaAll: sc == all, OrcaScope: sc.source, OrcaScopeRun: sc.run}, nil, 5*time.Second, at)
		}
		list(t0.Add(mins), tt.had, termRow("ctx_1", "working", t0.Add(mins)))
		end := t0.Add(20 * mins)
		for at := t0.Add(2 * mins); !at.After(end); at = at.Add(mins) {
			list(at, tt.lacks)
		}
		want := ""
		if tt.gone {
			want = "no longer listed by Orca"
		}
		a, ok := findAgent(s.Snapshot(end), "ctx_1")
		if !ok || a.StuckReason != want || a.ActivityOld == tt.gone {
			t.Errorf("had %v, lacks %v: stuck = %q, old = %v (ok=%v); want %q", tt.had, tt.lacks, a.StuckReason, a.ActivityOld, ok, want)
		}
	}
}

// A listing that failed or was cut short does not take the note away; one that
// was read to its end does.
func TestScopeNoteStaysWhileTheListingFails(t *testing.T) {
	s := testStore()
	broken := errors.New("orca is not running")
	for i, tt := range []struct {
		scope string
		rows  []model.OrcaWorker
		err   error
		want  string
	}{
		{"all", nil, broken, ""},
		{"bound", []model.OrcaWorker{}, nil, "one run only"},
		{"", nil, broken, "one run only"}, // nothing was read, so nothing is known of what it covers
		{"all", []model.OrcaWorker{}, broken, "one run only"},
		{model.OrcaScopeMixed, []model.OrcaWorker{}, broken, "not every run"},
		{"of a newer Orca", []model.OrcaWorker{}, nil, "not every run"},
		{"all", []model.OrcaWorker{}, nil, ""},
		{"", []model.OrcaWorker{}, broken, "not every run"},
		{"all", []model.OrcaWorker{}, nil, ""},
		{"", []model.OrcaWorker{}, nil, "not every run"},
	} {
		at := t0.Add(time.Duration(i) * time.Second)
		s.Apply(model.Patch{Source: "orca", Orca: tt.rows, OrcaAll: tt.scope == "all", OrcaScope: tt.scope}, tt.err, 5*time.Second, at)
		if got := s.Snapshot(at).Sources[0].Note; got != tt.want {
			t.Errorf("step %d, scope %q, err %v: note = %q, want %q", i, tt.scope, tt.err, got, tt.want)
		}
	}
}

// Follow-up work for a finished worker that Orca cannot call live is a new job
// like any other: every rule finds it, and the same end as before ends it. The
// start event may come before Orca's first row, after it, or not at all.
func TestFollowUpWorkOrcaCannotCallLive(t *testing.T) {
	const again = 20 * mins // the second job begins
	for _, over := range []string{"succeeded", "failed"} {
		for _, liveness := range []string{"unverifiable", ""} {
			for _, start := range []string{"event first", "row first", "no event"} {
				for _, tt := range []struct {
					want  string
					work  func(at time.Duration) model.OrcaWorker // the row that long into the second job
					found time.Duration                           // stuck by then, and not two minutes before
				}{
					{"waiting for permission", func(at time.Duration) model.OrcaWorker {
						r := termRow("w1", "working", t0.Add(again+at))
						r.WaitingForPermission = at >= 5*mins
						return r
					}, 5 * mins},
					{"terminal no longer listed", func(at time.Duration) model.OrcaWorker {
						r := orcaRow("w1", "ready", "")
						r.ActivityRead = true
						return r
					}, 12 * mins},
					{"not started", func(time.Duration) model.OrcaWorker { return termRow("w1", "done", t0.Add(4*mins)) }, 12 * mins},
					{"stopped without reporting", func(at time.Duration) model.OrcaWorker {
						if at < 3*mins {
							return termRow("w1", "working", t0.Add(again+at))
						}
						return termRow("w1", "done", t0.Add(again+3*mins))
					}, 6 * mins},
					{"silent for", func(at time.Duration) model.OrcaWorker {
						return termRow("w1", "working", t0.Add(again+min(at, 2*mins)))
					}, 13 * mins},
				} {
					t.Run(over+"/"+liveness+"/"+start+"/"+tt.want, func(t *testing.T) {
						row := func(at time.Duration) model.OrcaWorker {
							r := tt.work(at)
							r.Liveness = liveness
							return r
						}
						s := testStore()
						startLocal(s, t0, "w1")
						applyRows(s, t0.Add(mins), termRow("w1", "working", t0.Add(mins)))
						first := termRow("w1", "done", t0.Add(4*mins))
						first.State = over
						applyRows(s, t0.Add(4*mins), first)
						wantGone(t, s, t0.Add(again-mins), "w1")

						if start == "row first" {
							applyRows(s, t0.Add(again-time.Second), row(0))
						}
						if start != "no event" {
							applyEvents(s, t0.Add(again), stateEvent("again", "w1", model.EvAgentStart, "", t0.Add(again)))
							wantSlots(t, s, t0.Add(again), 1)
						}
						if start == "event first" {
							// Orca does not know yet: that is the end of the first job.
							applyRows(s, t0.Add(again+time.Second), first)
							wantState(t, s, t0.Add(again+time.Second), "w1", model.StateWorking)
						}
						for at := 5 * time.Second; at <= tt.found; at += 5 * time.Second {
							applyRows(s, t0.Add(again+at), row(at))
							wantState(t, s, t0.Add(again+at), "w1", model.StateWorking)
							wantSlots(t, s, t0.Add(again+at), 1)
							if got := stuckAt(s, "w1", t0.Add(again+at)); at <= tt.found-2*mins && got != "" {
								t.Fatalf("%s into the second job: stuck = %q", at, got)
							}
						}
						now := t0.Add(again + tt.found)
						if got := stuckAt(s, "w1", now); !strings.HasPrefix(got, tt.want) {
							t.Errorf("stuck = %q", got)
						}

						now = now.Add(5 * time.Second)
						second := row(tt.found)
						second.State = over
						applyRows(s, now, second)
						if a, ok := findAgent(s.Snapshot(now), "w1"); !ok || !isFinished(a.State) || a.Stuck {
							t.Errorf("over again: %+v (ok=%v), want finished and not stuck", a, ok)
						}
						wantSlots(t, s, now, 0)
						if got := doneLines(s.Snapshot(now), "w1"); len(got) != 2 {
							t.Errorf("%d completion lines, want one for each job", len(got))
						}
						wantGone(t, s, now.Add(31*time.Second), "w1")
					})
				}
			}
		}
	}
}

// The terminal of a finished worker may be gone when its next job begins: that
// Orca's state goes from over to not over is enough. After an exit alone it is
// not: that Orca cannot tell any more whether the worker is there is no new job.
func TestUnknownLivenessAfterAnExit(t *testing.T) {
	for _, later := range []time.Duration{5 * time.Second, 2 * mins} { // on screen, and cleared
		for _, firstSeen := range []bool{true, false} {
			s := testStore()
			if !firstSeen {
				applyRows(s, t0, orcaRow("w1", "ready", "live"))
			}
			applyRows(s, t0.Add(mins), orcaRow("w1", "succeeded", "exited"))
			now := t0.Add(mins + later)
			s.Snapshot(now)
			applyRows(s, now, orcaRow("w1", "succeeded", "exited"))
			applyRows(s, now.Add(time.Second), orcaRow("w1", "ready", "unverifiable"))
			wantState(t, s, now.Add(time.Second), "w1", model.StateWorking)
		}

		s := testStore()
		startLocal(s, t0, "w1")
		applyRows(s, t0.Add(mins), orcaRow("w1", "ready", "live"))
		applyRows(s, t0.Add(2*mins), orcaRow("w1", "ready", "exited"))
		now := t0.Add(2*mins + later)
		s.Snapshot(now)
		applyRows(s, now, orcaRow("w1", "ready", "unverifiable"))
		if a, ok := findAgent(s.Snapshot(now), "w1"); ok && a.State != model.StateFailed {
			t.Errorf("%s after the exit: state = %q", later, a.State)
		}
		wantGone(t, s, now.Add(mins), "w1")
	}
}

// A row without a state says nothing about the task, whatever it says about the
// terminal: a worker that is over stays over, with one completion line, and still
// gets its next job when a row says that the task is not over.
func TestRowWithoutAStateIsNoNewJob(t *testing.T) {
	for _, over := range []string{"succeeded", "failed"} {
		for _, liveness := range []string{"", "unverifiable", "live", "exited"} {
			for _, later := range []time.Duration{5 * time.Second, 2 * mins} { // on screen, and cleared
				t.Run(over+"/"+liveness+"/"+later.String(), func(t *testing.T) {
					s := testStore()
					startLocal(s, t0, "w1")
					applyRows(s, t0.Add(mins), orcaRow("w1", "ready", "live"))
					end := orcaRow("w1", over, "live")
					applyRows(s, t0.Add(2*mins), end)
					want := orcaState(end)
					now := t0.Add(2*mins + later)
					s.Snapshot(now)
					still := func(when string) {
						t.Helper()
						snap := s.Snapshot(now)
						if a, ok := findAgent(snap, "w1"); ok != (later < finishedWindow) || (ok && a.State != want) {
							t.Errorf("%s: state = %q (on screen=%v), want %q", when, a.State, ok, want)
						}
						if got := doneLines(snap, "w1"); len(got) != 1 {
							t.Errorf("%s: %d completion lines, want one", when, len(got))
						}
					}
					applyRows(s, now, orcaRow("w1", "", liveness))
					still("a row without a state")
					now = now.Add(time.Second)
					applyRows(s, now, end)
					still("the same end again")

					now = now.Add(time.Second)
					applyRows(s, now, orcaRow("w1", "", liveness))
					applyRows(s, now, orcaRow("w1", "ready", "unverifiable"))
					wantState(t, s, now, "w1", model.StateWorking)
					applyRows(s, now.Add(mins), end)
					if got := doneLines(s.Snapshot(now.Add(mins)), "w1"); len(got) != 2 {
						t.Errorf("%d completion lines after the next job, want two", len(got))
					}
				})
			}
		}
	}

	// Nor does it say that the job an event has begun is known to Orca: the end
	// that Orca then names is still that of the job before.
	for _, liveness := range []string{"", "live"} {
		s := testStore()
		startLocal(s, t0, "w1")
		applyRows(s, t0.Add(mins), orcaRow("w1", "succeeded", "live"))
		again := t0.Add(2 * mins)
		applyEvents(s, again, stateEvent("again", "w1", model.EvAgentStart, "", again))
		applyRows(s, again.Add(5*time.Second), orcaRow("w1", "", liveness))
		applyRows(s, again.Add(10*time.Second), orcaRow("w1", "succeeded", "live"))
		wantState(t, s, again.Add(10*time.Second), "w1", model.StateWorking)
	}

	// Nor is a finished worker one whose activity is missed.
	s := testStore()
	startLocal(s, t0, "w1")
	applyRows(s, t0.Add(mins), orcaRow("w1", "succeeded", "live"))
	bare := orcaRow("w1", "", "")
	bare.Terminal = "term_1"
	for _, at := range []time.Duration{mins + 20*time.Second, 5 * mins, 6 * mins} { // on screen, and cleared
		applyRows(s, t0.Add(at), bare)
		if att := unread(s.Snapshot(t0.Add(at))); len(att) != 0 {
			t.Errorf("at %s: attention = %+v, want none", at, att)
		}
	}
}

// Nor does such a row change which turn belongs to which job: the turn of the job
// before is no work on the next one, and the first turn of the next one is.
func TestRowWithoutAStateKeepsTheTurnsApart(t *testing.T) {
	first, second := t0.Add(mins), t0.Add(5*mins)
	for _, tt := range []struct {
		name       string
		bare, next time.Time // the turn in the row without a state (zero: none) and in the next job's first row
		want       string    // four minutes into the next job, its turn over for three
	}{
		{"the old turn goes on", time.Time{}, first, ""},
		{"the next turn has begun", second, second, "stopped without reporting"},
	} {
		s := testStore()
		startLocal(s, t0, "w1")
		applyRows(s, first, termRow("w1", "working", first))
		over := termRow("w1", "working", first)
		over.State = "succeeded"
		applyRows(s, t0.Add(4*mins), over)
		bare := orcaRow("w1", "", "live")
		if !tt.bare.IsZero() {
			bare = termRow("w1", "working", tt.bare)
			bare.State = ""
		}
		applyRows(s, t0.Add(4*mins+10*time.Second), bare)

		again := t0.Add(4*mins + 20*time.Second)
		applyRows(s, again, termRow("w1", "working", tt.next))
		ended := termRow("w1", "done", again.Add(mins))
		ended.TurnSeen = true
		applyRows(s, again.Add(mins), ended)
		applyRows(s, again.Add(4*mins), ended)
		if got := stuckAt(s, "w1", again.Add(4*mins)); got != tt.want {
			t.Errorf("%s: stuck = %q, want %q", tt.name, got, tt.want)
		}
	}
}

// A finished worker that says it is idle has no new job: it leaves like any other.
func TestIdleReportAfterTheEndIsNoJob(t *testing.T) {
	s := testStore()
	startLocal(s, t0, "w1")
	over := orcaRow("w1", "succeeded", "live")
	applyRows(s, t0.Add(mins), over)
	now := t0.Add(mins + 5*time.Second)
	applyEvents(s, now, stateEvent("i", "w1", model.EvAgentState, model.StateIdle, now))
	applyRows(s, now, over)
	wantGone(t, s, now.Add(mins), "w1")
}

// Whatever is known of an unfinished worker, or not known, some rule finds it: no
// worker stays on screen for ever as if all were well.
func TestEveryUnfinishedWorkerIsFoundInTheEnd(t *testing.T) {
	noTerminal := orcaRow("ctx_1", "start_unknown", "unverifiable")
	unread := orcaRow("ctx_1", "ready", "unverifiable")
	unread.Terminal = "term_1"
	timeless := orcaRow("ctx_1", "ready", "live")
	timeless.ActivityRead, timeless.TerminalListed, timeless.AgentState = true, true, "working"
	all := model.Patch{Source: "orca", OrcaAll: true, OrcaScope: "all"}
	with := func(p model.Patch, rows ...model.OrcaWorker) model.Patch {
		p.Orca = append([]model.OrcaWorker{}, rows...)
		return p
	}
	busy := termRow("ctx_1", "working", t0)
	psFails := with(all, orcaRow("ctx_1", "ready", "live"))
	psFails.OrcaActivityError = "no answer"
	for name, tt := range map[string]struct {
		first, then model.Patch
		err         error
	}{
		"no terminal":                 {with(all, noTerminal), with(all, noTerminal), nil},
		"terminal never read":         {with(all, unread), with(all, unread), nil},
		"at work without a time":      {with(all, timeless), with(all, timeless), nil},
		"activity fails from now on":  {with(all, busy), psFails, nil},
		"in no listing any more":      {with(all, busy), with(model.Patch{Source: "orca", OrcaScope: "bound", OrcaScopeRun: "b"}), nil},
		"on a page that always fails": {with(all, busy), with(all), errors.New("page 2: timeout")},
	} {
		for _, events := range []bool{true, false} {
			s := testStore()
			if events {
				startLocal(s, t0, "ctx_1")
			}
			s.Apply(tt.first, nil, 5*time.Second, t0)
			for at := mins; at <= 62*mins; at += mins {
				s.Apply(tt.then, tt.err, 5*time.Second, t0.Add(at))
				a, ok := findAgent(s.Snapshot(t0.Add(at)), "ctx_1")
				if !ok || (at <= 60*mins && a.Stuck) {
					t.Fatalf("%s, events %v: at %s: stuck = %q (ok=%v), want shown and not stuck yet", name, events, at, a.StuckReason, ok)
				}
			}
			if got := stuckAt(s, "ctx_1", t0.Add(62*mins)); got != "no news for 1h 2m" {
				t.Errorf("%s, events %v: stuck = %q", name, events, got)
			}
			// While Orca lists nobody the time does not grow: nobody was asked.
			s.Apply(model.Patch{Source: "orca"}, errors.New("orca is not running"), 5*time.Second, t0.Add(5*time.Hour))
			if got := stuckAt(s, "ctx_1", t0.Add(5*time.Hour)); got != "no news for 1h 2m" {
				t.Errorf("%s, events %v: after an outage: stuck = %q", name, events, got)
			}
		}
	}

	// News starts the hour again, and no time counts while Orca lists nobody.
	s := testStore()
	s.Apply(with(all, timeless), nil, 5*time.Second, t0)
	changed := timeless
	changed.LastActivity = t0.Add(50 * mins)
	s.Apply(with(all, changed), nil, 5*time.Second, t0.Add(50*mins))
	s.Apply(with(all, timeless), nil, 5*time.Second, t0.Add(51*mins))
	s.Apply(with(all, timeless), nil, 5*time.Second, t0.Add(110*mins))
	s.Apply(model.Patch{Source: "orca"}, errors.New("orca is not running"), 5*time.Second, t0.Add(10*time.Hour))
	if got := stuckAt(s, "ctx_1", t0.Add(10*time.Hour)); got != "" {
		t.Errorf("heard of 59 minutes before the last listing: stuck = %q", got)
	}
}

// An agent that called itself idle, and whose terminal is at work, can be silent.
// One whose terminal says nothing is not called so.
func TestIdleAgentAtWorkCanBeSilent(t *testing.T) {
	for state, want := range map[string]string{"working": "silent for 11m", "": ""} {
		s := testStore()
		startLocal(s, t0, "w1")
		applyRows(s, t0.Add(mins), termRow("w1", "working", t0.Add(mins)))
		applyEvents(s, t0.Add(mins), stateEvent("i", "w1", model.EvAgentState, model.StateIdle, t0.Add(mins)))
		row := termRow("w1", state, t0.Add(mins))
		applyRows(s, t0.Add(10*mins), row)
		if got := stuckAt(s, "w1", t0.Add(10*mins)); got != "" {
			t.Errorf("terminal %q, after nine minutes: stuck = %q", state, got)
		}
		applyRows(s, t0.Add(12*mins), row)
		if got := stuckAt(s, "w1", t0.Add(12*mins)); got != want {
			t.Errorf("terminal %q, after eleven minutes: stuck = %q, want %q", state, got, want)
		}
	}
}

// What a listing says first about a worker is history, unless one that covered as
// much came before. The end of a worker that was listed before is always news.
func TestTheFirstListingOfEachScopeIsHistory(t *testing.T) {
	all, runA := model.Patch{OrcaAll: true, OrcaScope: "all"}, model.Patch{OrcaScope: "bound", OrcaScopeRun: "a"}
	mixed := model.Patch{OrcaScope: model.OrcaScopeMixed}
	list := func(s *Store, p model.Patch, at time.Time, rows ...model.OrcaWorker) {
		p.Source, p.Orca = "orca", append([]model.OrcaWorker{}, rows...)
		s.Apply(p, nil, 5*time.Second, at)
	}
	now := t0.Add(5 * time.Second)
	for _, tt := range []struct {
		name          string
		first, second model.Patch
		news          bool
	}{
		{"all, all", all, all, true}, {"all, one run", all, runA, true}, {"one run, same run", runA, runA, true},
		{"mixed, mixed", mixed, mixed, true}, {"one run, all", runA, all, false}, {"mixed, all", mixed, all, false},
	} {
		s := testStore()
		list(s, tt.first, t0)
		stopped := termRow("idle", "done", t0.Add(-5*mins))
		stopped.TurnSeen = true
		list(s, tt.second, now, orcaRow("bad", "failed", "exited"), stopped)
		snap := s.Snapshot(now)
		alarm := false
		for _, att := range attentionOf(snap.Attention, "agent") {
			alarm = alarm || att.Ref == "bad"
		}
		if lines := len(doneLines(snap, "bad")); alarm != tt.news || (lines == 1) != tt.news {
			t.Errorf("%s: the failure: attention = %v, %d completion lines; want news = %v", tt.name, alarm, lines, tt.news)
		}
		if a, _ := findAgent(snap, "idle"); a.Starting != tt.news || a.Stuck == tt.news {
			t.Errorf("%s: a worker that had stopped: starting = %v, stuck = %q", tt.name, a.Starting, a.StuckReason)
		}

		// Listed before, without a verdict: its end is news in any listing.
		s = testStore()
		list(s, tt.first, t0, orcaRow("w1", "ready", "unverifiable"))
		list(s, tt.second, now, orcaRow("w1", "failed", "unverifiable"))
		if got := doneLines(s.Snapshot(now), "w1"); len(got) != 1 {
			t.Errorf("%s: %d completion lines of a worker listed before, want one", tt.name, len(got))
		}
	}
}

// An event alone begins the new job as well: Orca may go on naming the end of the
// job before. The turn that job was in is no work on the new one, and its
// completion line stays when the agent reports the end of the new one.
func TestNewJobThatOnlyAnEventShows(t *testing.T) {
	for _, typ := range []string{model.EvAgentStart, model.EvAgentState} {
		s := testStore()
		startLocal(s, t0, "w1")
		applyRows(s, t0.Add(mins), termRow("w1", "working", t0.Add(mins)))
		over := termRow("w1", "working", t0.Add(mins))
		over.State = "succeeded"
		applyRows(s, t0.Add(4*mins), over)

		again := t0.Add(5 * mins)
		applyEvents(s, again, stateEvent("again", "w1", typ, model.StateWorking, again))
		over = termRow("w1", "done", again.Add(5*time.Second)) // the first job's turn ends late
		over.State, over.TurnSeen = "succeeded", true
		for at := 10 * time.Second; at <= 9*mins; at += 10 * time.Second {
			applyRows(s, again.Add(at), over)
			if got := stuckAt(s, "w1", again.Add(at)); got != "" {
				t.Fatalf("%s: %s into the second job: stuck = %q", typ, at, got)
			}
		}
		now := again.Add(11 * mins)
		applyRows(s, now, over)
		if got := stuckAt(s, "w1", now); got != "not started" {
			t.Errorf("%s: eleven minutes into the second job: stuck = %q", typ, got)
		}
		applyEvents(s, now, stateEvent("own", "w1", model.EvAgentDone, model.StateDone, now))
		if got := doneLines(s.Snapshot(now), "w1"); len(got) != 2 {
			t.Errorf("%s: %d completion lines, want one for each job", typ, len(got))
		}
	}
}
