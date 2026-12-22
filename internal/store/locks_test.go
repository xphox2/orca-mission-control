package store

import (
	"testing"
	"time"

	"github.com/xphox2/orca-mission-control/internal/model"
)

// Until the first Locks patch arrives, the events set and clear the editor
// lock as before, and the commandlet lock stays nil.
func TestLocksEventsWorkBeforeAnyLocksPatch(t *testing.T) {
	s := testStore()
	now := t0
	s.Apply(model.Patch{Source: "events", Events: []model.Event{
		{ID: "l1", Time: now, Type: model.EvEditorLock, Agent: &model.AgentRef{ID: "lead"}, Text: "baking"},
	}}, nil, time.Second, now)
	snap := s.Snapshot(now)
	if snap.EditorLock == nil || snap.EditorLock.AgentID != "lead" || snap.EditorLock.Text != "baking" {
		t.Fatalf("the editor.lock event did not set the lock: %+v", snap.EditorLock)
	}
	if snap.CommandletLock != nil {
		t.Errorf("commandletLock = %+v, want nil until the first Locks patch", snap.CommandletLock)
	}

	// editor.free clears it.
	at := now.Add(time.Minute)
	s.Apply(model.Patch{Source: "events", Events: []model.Event{
		{ID: "l2", Time: at, Type: model.EvEditorFree, Agent: &model.AgentRef{ID: "lead"}},
	}}, nil, time.Second, at)
	if snap := s.Snapshot(at); snap.EditorLock != nil {
		t.Fatalf("editor.free did not clear the lock: %+v", snap.EditorLock)
	}
}

// From the first Locks patch on, the patch is authoritative: later
// editor.lock and editor.free events stay in the feed but no longer change
// the lock.
func TestLocksPatchOverridesTheEvents(t *testing.T) {
	s := testStore()
	now := t0
	// An event sets the editor lock first (the old behaviour).
	s.Apply(model.Patch{Source: "events", Events: []model.Event{
		{ID: "l1", Time: now, Type: model.EvEditorLock, Agent: &model.AgentRef{ID: "lead"}, Text: "baking"},
	}}, nil, time.Second, now)

	// The Locks patch takes over.
	at := now.Add(time.Minute)
	s.Apply(model.Patch{Source: "locks", Locks: &model.LocksView{
		Editor: &model.EditorLock{Name: model.LockEditor, AgentID: "worker", Since: at, Text: "building"},
	}}, nil, 2*time.Second, at)
	if snap := s.Snapshot(at); snap.EditorLock == nil || snap.EditorLock.AgentID != "worker" {
		t.Fatalf("the Locks patch did not take over: %+v", snap.EditorLock)
	}

	// A later editor.lock event is in the feed but does not change the lock.
	at2 := at.Add(time.Minute)
	s.Apply(model.Patch{Source: "events", Events: []model.Event{
		{ID: "l2", Time: at2, Type: model.EvEditorLock, Agent: &model.AgentRef{ID: "someone"}},
	}}, nil, time.Second, at2)
	snap := s.Snapshot(at2)
	if snap.EditorLock == nil || snap.EditorLock.AgentID != "worker" {
		t.Fatalf("a later editor.lock event changed the lock: %+v", snap.EditorLock)
	}
	found := false
	for _, ev := range snap.Feed {
		if ev.ID == "l2" {
			found = true
		}
	}
	if !found {
		t.Error("the later editor.lock event is not in the feed")
	}

	// editor.free likewise: in the feed, but the lock stands.
	at3 := at2.Add(time.Minute)
	s.Apply(model.Patch{Source: "events", Events: []model.Event{
		{ID: "l3", Time: at3, Type: model.EvEditorFree, Agent: &model.AgentRef{ID: "worker"}},
	}}, nil, time.Second, at3)
	snap = s.Snapshot(at3)
	if snap.EditorLock == nil || snap.EditorLock.AgentID != "worker" {
		t.Fatalf("an editor.free event cleared the lock after the Locks patch: %+v", snap.EditorLock)
	}
	found = false
	for _, ev := range snap.Feed {
		if ev.ID == "l3" {
			found = true
		}
	}
	if !found {
		t.Error("the later editor.free event is not in the feed")
	}
}

// A Locks patch that says a lock is free clears it in the snapshot.
func TestLocksPatchWithNilClears(t *testing.T) {
	s := testStore()
	now := t0
	s.Apply(model.Patch{Source: "locks", Locks: &model.LocksView{
		Editor:     &model.EditorLock{Name: model.LockEditor, AgentID: "a", Since: now},
		Commandlet: &model.EditorLock{Name: model.LockCommandlet, AgentID: "b", Since: now},
	}}, nil, 2*time.Second, now)
	snap := s.Snapshot(now)
	if snap.EditorLock == nil || snap.EditorLock.AgentID != "a" || snap.CommandletLock == nil || snap.CommandletLock.AgentID != "b" {
		t.Fatalf("the Locks patch did not set both locks: %+v / %+v", snap.EditorLock, snap.CommandletLock)
	}

	later := now.Add(2 * time.Second)
	s.Apply(model.Patch{Source: "locks", Locks: &model.LocksView{}}, nil, 2*time.Second, later)
	snap = s.Snapshot(later)
	if snap.EditorLock != nil || snap.CommandletLock != nil {
		t.Fatalf("a Locks patch with nil locks did not clear them: %+v / %+v", snap.EditorLock, snap.CommandletLock)
	}
}

// Apply reports a change when a lock's holder, item, text or since changes,
// or when a lock appears or goes away — but not when only the heartbeat or
// the expiry moved: that would republish every two seconds for nothing.
func TestLocksApplyChanged(t *testing.T) {
	s := testStore()
	now := t0

	// The first Locks patch is the source's first run: it reports a change.
	if !s.Apply(model.Patch{Source: "locks", Locks: &model.LocksView{}}, nil, 2*time.Second, now) {
		t.Fatal("the first Locks patch must report a change")
	}

	// A lock appears: a change.
	appears := now.Add(time.Second)
	if !s.Apply(model.Patch{Source: "locks", Locks: &model.LocksView{
		Editor: &model.EditorLock{Name: model.LockEditor, AgentID: "a", Since: appears, Heartbeat: appears, Text: "x"},
	}}, nil, 2*time.Second, appears) {
		t.Error("a lock appearing must report a change")
	}

	// The same lock, one heartbeat later: no change.
	beats := appears.Add(2 * time.Second)
	if s.Apply(model.Patch{Source: "locks", Locks: &model.LocksView{
		Editor: &model.EditorLock{Name: model.LockEditor, AgentID: "a", Since: appears, Heartbeat: beats, Text: "x"},
	}}, nil, 2*time.Second, beats) {
		t.Error("a heartbeat-only refresh must not report a change")
	}

	// A different holder: a change.
	swaps := beats.Add(time.Second)
	if !s.Apply(model.Patch{Source: "locks", Locks: &model.LocksView{
		Editor: &model.EditorLock{Name: model.LockEditor, AgentID: "b", Since: appears, Heartbeat: swaps, Text: "x"},
	}}, nil, 2*time.Second, swaps) {
		t.Error("a new holder must report a change")
	}

	// A new text on the same holder: a change.
	texts := swaps.Add(time.Second)
	if !s.Apply(model.Patch{Source: "locks", Locks: &model.LocksView{
		Editor: &model.EditorLock{Name: model.LockEditor, AgentID: "b", Since: appears, Heartbeat: texts, Text: "y"},
	}}, nil, 2*time.Second, texts) {
		t.Error("a new text must report a change")
	}

	// A lock going away: a change.
	gone := texts.Add(time.Second)
	if !s.Apply(model.Patch{Source: "locks", Locks: &model.LocksView{}}, nil, 2*time.Second, gone) {
		t.Error("a lock going away must report a change")
	}
}

// The attention rules: the editor lock past 30 minutes and the commandlet
// lock past 90 minutes, each just under and just over its limit.
func TestLocksAttention(t *testing.T) {
	s := testStore()
	now := t0
	apply := func(locks *model.LocksView, at time.Time) {
		s.Apply(model.Patch{Source: "locks", Locks: locks}, nil, 2*time.Second, at)
	}

	// Editor lock just under the limit: none.
	apply(&model.LocksView{
		Editor: &model.EditorLock{Name: model.LockEditor, AgentID: "lead", Since: now.Add(-29 * time.Minute)},
	}, now)
	if atts := attentionOf(s.Snapshot(now).Attention, "lock"); len(atts) != 0 {
		t.Fatalf("an editor lock held 29m needs no attention: %+v", atts)
	}

	// Commandlet lock just under its limit: none.
	apply(&model.LocksView{
		Commandlet: &model.EditorLock{Name: model.LockCommandlet, AgentID: "qa", Since: now.Add(-89 * time.Minute)},
	}, now)
	if atts := attentionOf(s.Snapshot(now).Attention, "lock"); len(atts) != 0 {
		t.Fatalf("a commandlet lock held 89m needs no attention: %+v", atts)
	}

	// Both just over: both are named, each saying which lock it is.
	apply(&model.LocksView{
		Editor:     &model.EditorLock{Name: model.LockEditor, AgentID: "lead", Since: now.Add(-31 * time.Minute)},
		Commandlet: &model.EditorLock{Name: model.LockCommandlet, AgentID: "qa", Since: now.Add(-91 * time.Minute)},
	}, now)
	atts := attentionOf(s.Snapshot(now).Attention, "lock")
	if len(atts) != 2 {
		t.Fatalf("attention = %+v, want both locks", atts)
	}
	want := map[string]string{
		"editor locked by lead for 31m":      "",
		"commandlet locked by qa for 1h 31m": "",
	}
	for _, a := range atts {
		if _, ok := want[a.Text]; !ok {
			t.Errorf("attention text %q is not one of the expected ones", a.Text)
		}
		if a.Level != model.LevelWarn {
			t.Errorf("attention %q has level %q, want warn", a.Text, a.Level)
		}
		delete(want, a.Text)
	}
	if len(want) != 0 {
		t.Errorf("missing attention entries: %v", want)
	}

	// Both released: the attention clears.
	apply(&model.LocksView{}, now.Add(time.Minute))
	if atts := attentionOf(s.Snapshot(now.Add(time.Minute)).Attention, "lock"); len(atts) != 0 {
		t.Fatalf("released locks still raise attention: %+v", atts)
	}
}

// A heartbeat-only patch is no change to publish, but the store must keep the
// new times: the next periodic publish shows them. Otherwise the page counts
// down to the expiry of the first acquire while the holder keeps beating.
func TestLocksHeartbeatReachesTheSnapshot(t *testing.T) {
	s := testStore()
	view := func(beat time.Time) *model.LocksView {
		return &model.LocksView{
			Editor:     &model.EditorLock{Name: model.LockEditor, AgentID: "a", Since: t0, Heartbeat: beat, Expires: beat.Add(10 * time.Minute)},
			Commandlet: &model.EditorLock{Name: model.LockCommandlet, AgentID: "b", Since: t0, Heartbeat: beat, Expires: beat.Add(45 * time.Minute)},
		}
	}
	s.Apply(model.Patch{Source: "locks", Locks: view(t0)}, nil, 2*time.Second, t0)
	beat := t0.Add(2 * time.Second)
	if s.Apply(model.Patch{Source: "locks", Locks: view(beat)}, nil, 2*time.Second, beat) {
		t.Error("a heartbeat-only refresh must not report a change")
	}
	snap := s.Snapshot(beat)
	want := view(beat)
	if snap.EditorLock == nil || *snap.EditorLock != *want.Editor {
		t.Errorf("editor lock = %+v, want the newest patch's %+v", snap.EditorLock, want.Editor)
	}
	if snap.CommandletLock == nil || *snap.CommandletLock != *want.Commandlet {
		t.Errorf("commandlet lock = %+v, want the newest patch's %+v", snap.CommandletLock, want.Commandlet)
	}
}

// Item and since count as content on their own, for either lock.
func TestLocksItemAndSinceAreChanges(t *testing.T) {
	s := testStore()
	at := t0
	step := func(what string, l model.EditorLock) {
		t.Helper()
		at = at.Add(2 * time.Second)
		if !s.Apply(model.Patch{Source: "locks", Locks: &model.LocksView{Commandlet: &l}}, nil, 2*time.Second, at) {
			t.Errorf("%s must report a change", what)
		}
	}
	step("a lock appearing", model.EditorLock{AgentID: "a", Since: t0})
	step("a new item", model.EditorLock{AgentID: "a", Since: t0, Item: "ITEM-7"})
	step("a new since", model.EditorLock{AgentID: "a", Since: t0.Add(time.Second), Item: "ITEM-7"})
}

// Until the lock files are read, the editor lock comes from the event; it must
// show the same item.
func TestEditorLockFromAnEventKeepsTheItem(t *testing.T) {
	s := testStore()
	s.Apply(model.Patch{Source: "events", Events: []model.Event{
		{ID: "l1", Time: t0, Type: model.EvEditorLock, Agent: &model.AgentRef{ID: "lead", Item: "ITEM-7"}},
	}}, nil, time.Second, t0)
	if lock := s.Snapshot(t0).EditorLock; lock == nil || lock.Item != "ITEM-7" {
		t.Errorf("editor lock = %+v, want item ITEM-7", lock)
	}
}
