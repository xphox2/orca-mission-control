package collect

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/xphox2/orca-mission-control/internal/model"
	"github.com/xphox2/orca-mission-control/internal/tracker"
)

// trackerTestRepo writes a temporary repository holding tracking/tracker.json
// and, when entries are given, tracking/ledger.jsonl.
func trackerTestRepo(t *testing.T, items []*tracker.Item, entries []tracker.LedgerEntry) string {
	t.Helper()
	dir := t.TempDir()
	td := filepath.Join(dir, trackerDirName)
	if err := os.MkdirAll(td, 0o755); err != nil {
		t.Fatal(err)
	}
	tr := &tracker.Tracker{Version: tracker.Version, Items: items}
	if err := tr.Save(filepath.Join(td, trackerFileName)); err != nil {
		t.Fatal(err)
	}
	ledger := filepath.Join(td, trackerLedgerFileName)
	for _, e := range entries {
		if err := tracker.AppendLedger(ledger, e); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

// trackerTestPlan is the fixture tree used by most tests:
//
//	P0    group      P0.1 done, P0.2 todo
//	P0A   group      P0A.1 building, P0A.2 group {qa, cancelled, done}
func trackerTestPlan() []*tracker.Item {
	return []*tracker.Item{
		{ID: "P0", Title: "First phase", Acceptance: "it exists"},
		{ID: "P0.1", Title: "First item", Status: tracker.Done, Owner: "Executive",
			Model: "lead/architect", QARound: 1, Evidence: []string{"commit abc1234"},
			Started: "2026-12-21T01:00:00Z", Finished: "2026-12-21T01:00:00Z"},
		{ID: "P0.2", Title: "Second item", Status: tracker.Todo},
		{ID: "P0A", Title: "Second phase"},
		{ID: "P0A.1", Title: "Third item", Status: tracker.Building, Owner: "Tools"},
		{ID: "P0A.2", Title: "A group"},
		{ID: "P0A.2.1", Title: "Fourth item", Status: tracker.QA, QARound: 2},
		{ID: "P0A.2.2", Title: "Dropped idea", Status: tracker.Cancelled, Note: "not needed"},
		{ID: "P0A.2.3", Title: "Fifth item", Status: tracker.Done, Evidence: []string{"https://example.test/pr/1"}},
	}
}

func trackerTestCollect(t *testing.T, dir string) model.TrackerView {
	t.Helper()
	c := NewTracker(Config{RepoDir: dir})
	p, err := c.Collect(context.Background())
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if p.Source != c.Name() {
		t.Errorf("patch source = %q, want %q", p.Source, c.Name())
	}
	if p.Tracker == nil {
		t.Fatal("patch carries no tracker view")
	}
	return *p.Tracker
}

func TestTrackerContract(t *testing.T) {
	c := NewTracker(Config{RepoDir: t.TempDir()})
	if c.Name() != "tracker" {
		t.Errorf("Name = %q, want tracker", c.Name())
	}
	if c.Interval() <= 0 {
		t.Errorf("Interval = %v, want a positive duration", c.Interval())
	}
	var _ Collector = c
}

func TestTrackerTree(t *testing.T) {
	view := trackerTestCollect(t, trackerTestRepo(t, trackerTestPlan(), nil))

	if view.Done != 2 || view.Total != 5 || view.Cancelled != 1 {
		t.Errorf("root = %d/%d cancelled %d, want 2/5 cancelled 1", view.Done, view.Total, view.Cancelled)
	}
	if len(view.Phases) != 2 {
		t.Fatalf("phases = %d, want 2", len(view.Phases))
	}
	p0, p0a := view.Phases[0], view.Phases[1]
	if p0.ID != "P0" || p0a.ID != "P0A" {
		t.Fatalf("phases = %q, %q; want P0, P0A in document order", p0.ID, p0a.ID)
	}
	if p0.Status != "" || len(p0.Children) != 2 {
		t.Errorf("P0: status %q with %d children, want no status and 2 children", p0.Status, len(p0.Children))
	}
	if p0.Done != 1 || p0.Total != 2 || p0.Cancelled != 0 {
		t.Errorf("P0 = %d/%d cancelled %d, want 1/2 cancelled 0", p0.Done, p0.Total, p0.Cancelled)
	}
	if p0.Title != "First phase" || p0.Acceptance != "it exists" {
		t.Errorf("P0 title/acceptance = %q / %q", p0.Title, p0.Acceptance)
	}

	leaf := p0.Children[0]
	if leaf.ID != "P0.1" || leaf.Status != tracker.Done || leaf.Owner != "Executive" ||
		leaf.Model != "lead/architect" || leaf.QARound != 1 ||
		len(leaf.Evidence) != 1 || leaf.Done != 1 || leaf.Total != 1 {
		t.Errorf("P0.1 = %+v, want the item's own fields and 1/1", leaf)
	}

	// The three-level part of the tree: P0A -> P0A.2 -> items.
	if p0a.Done != 1 || p0a.Total != 3 || p0a.Cancelled != 1 {
		t.Errorf("P0A = %d/%d cancelled %d, want 1/3 cancelled 1", p0a.Done, p0a.Total, p0a.Cancelled)
	}
	if len(p0a.Children) != 2 || p0a.Children[1].ID != "P0A.2" {
		t.Fatalf("P0A children = %+v, want P0A.1 and P0A.2", p0a.Children)
	}
	sub := p0a.Children[1]
	if sub.Done != 1 || sub.Total != 2 || sub.Cancelled != 1 {
		t.Errorf("P0A.2 = %d/%d cancelled %d, want 1/2 cancelled 1", sub.Done, sub.Total, sub.Cancelled)
	}
	if len(sub.Children) != 3 {
		t.Fatalf("P0A.2 children = %d, want 3", len(sub.Children))
	}
	cancelled := sub.Children[1]
	if cancelled.ID != "P0A.2.2" || cancelled.Status != tracker.Cancelled ||
		cancelled.Done != 0 || cancelled.Total != 0 || cancelled.Cancelled != 1 {
		t.Errorf("cancelled leaf = %+v, want 0/0 cancelled 1", cancelled)
	}
}

func TestTrackerStages(t *testing.T) {
	view := trackerTestCollect(t, trackerTestRepo(t, trackerTestPlan(), nil))

	want := map[string]int{
		tracker.Todo: 1, tracker.Spec: 0, tracker.Building: 1, tracker.QA: 1,
		tracker.Review: 0, tracker.Done: 2, tracker.Blocked: 0, tracker.Cancelled: 1,
	}
	for status, n := range want {
		if view.Stages[status] != n {
			t.Errorf("stages[%s] = %d, want %d", status, view.Stages[status], n)
		}
	}
	if len(view.Stages) != len(tracker.Statuses) {
		t.Errorf("stages has %d keys, want every status (%d)", len(view.Stages), len(tracker.Statuses))
	}
}

func TestTrackerStagesCountUnknownStatus(t *testing.T) {
	items := []*tracker.Item{
		{ID: "P0", Title: "Phase"},
		{ID: "P0.1", Title: "Hand edited", Status: "weird"},
	}
	view := trackerTestCollect(t, trackerTestRepo(t, items, nil))
	if view.Stages["weird"] != 1 {
		t.Errorf("stages[weird] = %d, want 1", view.Stages["weird"])
	}
	if view.Total != 1 {
		t.Errorf("total = %d, want 1", view.Total)
	}
}

// The dashboard must agree with `track summary`, which prints
// tracker.Progress and tracker.CancelledCount for the root and each phase.
func TestTrackerRollupsMatchTrackerPackage(t *testing.T) {
	dir := trackerTestRepo(t, trackerTestPlan(), nil)
	view := trackerTestCollect(t, dir)

	tr, err := tracker.Load(filepath.Join(dir, trackerDirName, trackerFileName))
	if err != nil {
		t.Fatal(err)
	}
	var check func(model.TrackerNode)
	check = func(n model.TrackerNode) {
		t.Helper()
		done, total := tr.Progress(n.ID)
		if n.Done != done || n.Total != total || n.Cancelled != tr.CancelledCount(n.ID) {
			t.Errorf("%s = %d/%d cancelled %d, tracker says %d/%d cancelled %d",
				n.ID, n.Done, n.Total, n.Cancelled, done, total, tr.CancelledCount(n.ID))
		}
		if !tr.IsLeaf(n.ID) && n.Status != "" {
			t.Errorf("%s is a group but carries status %q", n.ID, n.Status)
		}
		if tr.IsLeaf(n.ID) && n.Status == "" {
			t.Errorf("%s is a leaf but carries no status", n.ID)
		}
		for _, kid := range n.Children {
			check(kid)
		}
	}
	for _, n := range view.Phases {
		check(n)
	}
	done, total := tr.Progress("")
	if view.Done != done || view.Total != total || view.Cancelled != tr.CancelledCount("") {
		t.Errorf("root = %d/%d cancelled %d, tracker says %d/%d cancelled %d",
			view.Done, view.Total, view.Cancelled, done, total, tr.CancelledCount(""))
	}
}

// The roll-ups match `track summary` for the tracker of
// this repository, when it has one.
// Somebody may stage items while this runs, so a torn read is retried.
func TestTrackerRealTrackerRollups(t *testing.T) {
	path := filepath.Join("..", "..", "..", trackerDirName, trackerFileName)
	tr, err := tracker.Load(path)
	if err != nil {
		t.Skipf("no readable repo tracker at %s: %v", path, err)
	}
	c := NewTracker(Config{RepoDir: filepath.Join("..", "..", "..")})
	var p model.Patch
	for attempt := range 3 {
		p, err = c.Collect(context.Background())
		if err == nil {
			break
		}
		if attempt == 2 {
			t.Fatalf("Collect on the real repo: %v", err)
		}
		time.Sleep(20 * time.Millisecond)
	}
	view := *p.Tracker
	done, total := tr.Progress("")
	if view.Done != done || view.Total != total || view.Cancelled != tr.CancelledCount("") {
		t.Errorf("root = %d/%d cancelled %d, tracker says %d/%d cancelled %d",
			view.Done, view.Total, view.Cancelled, done, total, tr.CancelledCount(""))
	}
	for _, phase := range view.Phases {
		d, n := tr.Progress(phase.ID)
		if phase.Done != d || phase.Total != n || phase.Cancelled != tr.CancelledCount(phase.ID) {
			t.Errorf("%s = %d/%d cancelled %d, tracker says %d/%d cancelled %d",
				phase.ID, phase.Done, phase.Total, phase.Cancelled, d, n, tr.CancelledCount(phase.ID))
		}
	}
	leaves := 0
	for _, n := range view.Stages {
		leaves += n
	}
	if want := len(tr.Leaves("")); leaves != want {
		t.Errorf("stages sum to %d leaves, tracker has %d", leaves, want)
	}
}

func TestTrackerLedger(t *testing.T) {
	entries := []tracker.LedgerEntry{
		{Time: "2026-12-21T01:00:00Z", ID: "P0.1", From: tracker.Todo, To: tracker.Building, By: tracker.RoleLead},
		{Time: "2026-12-21T02:00:00+02:00", ID: "P0.1", From: tracker.Building, To: tracker.QA, By: tracker.RoleWorker, Note: "round one"},
		{Time: "not a time", ID: "P0.2", From: tracker.Todo, To: tracker.Blocked, By: tracker.RolePM},
	}
	view := trackerTestCollect(t, trackerTestRepo(t, trackerTestPlan(), entries))

	if len(view.Ledger) != 3 {
		t.Fatalf("ledger = %d lines, want 3", len(view.Ledger))
	}
	newest := view.Ledger[0]
	if newest.ID != "P0.2" || newest.To != tracker.Blocked || newest.By != tracker.RolePM {
		t.Errorf("newest line = %+v, want P0.2 blocked", newest)
	}
	if !newest.Time.IsZero() {
		t.Errorf("unparsable time = %v, want the zero time", newest.Time)
	}
	mid := view.Ledger[1]
	if mid.ID != "P0.1" || mid.Note != "round one" || mid.From != tracker.Building {
		t.Errorf("second line = %+v", mid)
	}
	if want := time.Date(2026, 12, 21, 0, 0, 0, 0, time.UTC); !mid.Time.Equal(want) || mid.Time.Location() != time.UTC {
		t.Errorf("time = %v, want %v in UTC", mid.Time, want)
	}
	oldest := view.Ledger[2]
	if oldest.ID != "P0.1" || oldest.To != tracker.Building {
		t.Errorf("oldest line = %+v, want the first entry", oldest)
	}
}

func TestTrackerLedgerCappedAt200Newest(t *testing.T) {
	entries := make([]tracker.LedgerEntry, 0, 250)
	for i := range 250 {
		entries = append(entries, tracker.LedgerEntry{
			Time: time.Date(2026, 12, 21, 0, 0, i, 0, time.UTC).Format(time.RFC3339),
			ID:   "P0.1", From: tracker.Todo, To: tracker.Building, By: tracker.RoleLead,
			Note: string(rune('a' + i%26)),
		})
	}
	view := trackerTestCollect(t, trackerTestRepo(t, trackerTestPlan(), entries))

	if len(view.Ledger) != trackerLedgerLimit {
		t.Fatalf("ledger = %d lines, want %d", len(view.Ledger), trackerLedgerLimit)
	}
	if !view.Ledger[0].Time.After(view.Ledger[1].Time) {
		t.Errorf("ledger is not newest first: %v then %v", view.Ledger[0].Time, view.Ledger[1].Time)
	}
	last := view.Ledger[len(view.Ledger)-1]
	if want := time.Date(2026, 12, 21, 0, 0, 50, 0, time.UTC); !last.Time.Equal(want) {
		t.Errorf("oldest kept line = %v, want %v (the 200 newest)", last.Time, want)
	}
}

func TestTrackerLedgerNeverNull(t *testing.T) {
	// No ledger file at all: the view still carries an empty list.
	view := trackerTestCollect(t, trackerTestRepo(t, trackerTestPlan(), nil))
	if view.Ledger == nil {
		t.Fatal("ledger is nil; the browser would read null")
	}
	if len(view.Ledger) != 0 {
		t.Errorf("ledger = %d lines, want 0", len(view.Ledger))
	}
	if view.Phases == nil || view.Stages == nil {
		t.Error("phases and stages must never be nil")
	}
}

func TestTrackerMissingTrackerFile(t *testing.T) {
	c := NewTracker(Config{RepoDir: t.TempDir()})
	p, err := c.Collect(context.Background())
	if err == nil {
		t.Fatal("Collect with no tracker.json returned no error")
	}
	if p.Tracker != nil {
		t.Errorf("patch carries a tracker view although nothing was read: %+v", p.Tracker)
	}
	if p.Source != c.Name() {
		t.Errorf("patch source = %q, want %q", p.Source, c.Name())
	}
}

func TestTrackerBrokenLedgerKeepsThePlan(t *testing.T) {
	dir := trackerTestRepo(t, trackerTestPlan(), nil)
	ledger := filepath.Join(dir, trackerDirName, trackerLedgerFileName)
	if err := os.WriteFile(ledger, []byte("{\"time\":\"2026-12-21T01:00:00Z\",\"id\":\"P0.1\"}\nnot json\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	c := NewTracker(Config{RepoDir: dir})
	p, err := c.Collect(context.Background())
	if err == nil {
		t.Fatal("a malformed ledger line produced no error")
	}
	if p.Tracker == nil || len(p.Tracker.Phases) != 2 {
		t.Fatalf("the plan should still be reported, got %+v", p.Tracker)
	}
	if len(p.Tracker.Ledger) != 0 {
		t.Errorf("ledger = %d lines, want none from a broken file", len(p.Tracker.Ledger))
	}
}

func TestTrackerOrphanItemStaysVisible(t *testing.T) {
	items := []*tracker.Item{
		{ID: "P0A", Title: "Second phase"},
		{ID: "P0A.1", Title: "Real child", Status: tracker.Done},
		{ID: "P0A.9.1", Title: "Parent missing", Status: tracker.Todo},
	}
	view := trackerTestCollect(t, trackerTestRepo(t, items, nil))

	if len(view.Phases) != 1 || len(view.Phases[0].Children) != 2 {
		t.Fatalf("tree = %+v, want the orphan under P0A", view.Phases)
	}
	if got := view.Phases[0].Children[1].ID; got != "P0A.9.1" {
		t.Errorf("second child = %q, want P0A.9.1", got)
	}
	if view.Total != 2 {
		t.Errorf("total = %d, want 2 (the orphan still counts)", view.Total)
	}
}

func TestTrackerNullItemDoesNotPanic(t *testing.T) {
	dir := t.TempDir()
	td := filepath.Join(dir, trackerDirName)
	if err := os.MkdirAll(td, 0o755); err != nil {
		t.Fatal(err)
	}
	raw := `{"version":1,"items":[{"id":"P0","title":"Phase"},null,{"id":"P0.1","title":"Item","status":"todo"}]}`
	if err := os.WriteFile(filepath.Join(td, trackerFileName), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	view := trackerTestCollect(t, dir)
	if len(view.Phases) != 1 || view.Total != 1 {
		t.Errorf("view = %+v, want one phase with one leaf", view)
	}
}

func TestTrackerEmptyTracker(t *testing.T) {
	view := trackerTestCollect(t, trackerTestRepo(t, nil, nil))
	if view.Done != 0 || view.Total != 0 || view.Cancelled != 0 {
		t.Errorf("root = %d/%d cancelled %d, want zeros", view.Done, view.Total, view.Cancelled)
	}
	if len(view.Phases) != 0 || len(view.Ledger) != 0 {
		t.Errorf("phases %d, ledger %d; want empty", len(view.Phases), len(view.Ledger))
	}
}

func TestTrackerContextCancelled(t *testing.T) {
	dir := trackerTestRepo(t, trackerTestPlan(), nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p, err := NewTracker(Config{RepoDir: dir}).Collect(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	if p.Tracker != nil {
		t.Error("a cancelled run must not report a view")
	}
}

// The browser reads the JSON field names of the contract; make sure the view
// marshals with them and never with nulls where a list is expected.
func TestTrackerViewJSON(t *testing.T) {
	view := trackerTestCollect(t, trackerTestRepo(t, trackerTestPlan(), nil))
	data, err := json.Marshal(view)
	if err != nil {
		t.Fatal(err)
	}
	var decoded map[string]any
	if err := json.Unmarshal(data, &decoded); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"done", "total", "cancelled", "phases", "stages", "ledger"} {
		if _, ok := decoded[key]; !ok {
			t.Errorf("view JSON has no %q field: %s", key, data)
		}
	}
	for _, key := range []string{"phases", "stages", "ledger"} {
		if decoded[key] == nil {
			t.Errorf("%q marshalled as null", key)
		}
	}
	phase := decoded["phases"].([]any)[0].(map[string]any)
	for _, key := range []string{"id", "title", "done", "total", "cancelled", "children"} {
		if _, ok := phase[key]; !ok {
			t.Errorf("phase JSON has no %q field", key)
		}
	}
	leaf := phase["children"].([]any)[0].(map[string]any)
	for _, key := range []string{"id", "title", "status", "owner", "model", "qaRound", "evidence"} {
		if _, ok := leaf[key]; !ok {
			t.Errorf("leaf JSON has no %q field: %v", key, leaf)
		}
	}
}
