package tracker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var now = time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC)

func sample() *Tracker {
	return &Tracker{Version: 1, Items: []*Item{
		{ID: "P0", Title: "Phase zero"},
		{ID: "P0.1", Title: "Group"},
		{ID: "P0.1.1", Title: "First", Status: Todo, Acceptance: "it works"},
		{ID: "P0.1.2", Title: "Second", Status: Todo},
		{ID: "P0.2", Title: "Leaf under phase", Status: Todo},
		{ID: "M8", Title: "Later phase", Status: Todo},
	}}
}

func mustApply(t *testing.T, tr *Tracker, id, to string, c Change) LedgerEntry {
	t.Helper()
	e, err := tr.Apply(id, to, c, now)
	if err != nil {
		t.Fatalf("Apply(%s -> %s): %v", id, to, err)
	}
	return e
}

func TestValidateSample(t *testing.T) {
	if err := sample().Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestValidateCatchesProblems(t *testing.T) {
	cases := map[string]func(*Tracker){
		"duplicate ID":          func(tr *Tracker) { tr.Items = append(tr.Items, &Item{ID: "P0.2", Title: "dup", Status: Todo}) },
		"invalid ID":            func(tr *Tracker) { tr.Items[5].ID = "m8" },
		"parent M9 does not":    func(tr *Tracker) { tr.Items = append(tr.Items, &Item{ID: "M9.1", Title: "orphan", Status: Todo}) },
		"group must not carry":  func(tr *Tracker) { tr.Items[1].Status = Done },
		"invalid status":        func(tr *Tracker) { tr.Items[2].Status = "finished" },
		"done without evidenc":  func(tr *Tracker) { tr.Items[2].Status = Done; tr.Items[2].Finished = "x" },
		"missing title":         func(tr *Tracker) { tr.Items[4].Title = " " },
		"cancelled without":     func(tr *Tracker) { tr.Items[4].Status = Cancelled },
		"is null":               func(tr *Tracker) { tr.Items = append(tr.Items, nil) },
		"invalid prev_status":   func(tr *Tracker) { tr.Items[4].Status = Blocked; tr.Items[4].Note = "x"; tr.Items[4].PrevStatus = Done },
		"only for blocked":      func(tr *Tracker) { tr.Items[4].PrevStatus = QA },
		"must not carry item":   func(tr *Tracker) { tr.Items[1].Owner = "someone" },
		"empty evidence":        func(tr *Tracker) { tr.Items[4].Evidence = []string{" "} },
		"\"P0.1.1.1\": invalid": func(tr *Tracker) { tr.Items = append(tr.Items, &Item{ID: "P0.1.1.1", Title: "too deep", Status: Todo}) },
	}
	for want, mutate := range cases {
		tr := sample()
		mutate(tr)
		err := tr.Validate()
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("want error containing %q, got %v", want, err)
		}
	}
}

func TestFullPipeline(t *testing.T) {
	tr := sample()
	mustApply(t, tr, "P0.1.1", Spec, Change{By: RoleLead})
	mustApply(t, tr, "P0.1.1", Building, Change{By: RoleWorker, Owner: "gameplay", Model: "coder"})
	mustApply(t, tr, "P0.1.1", QA, Change{By: RoleWorker})
	mustApply(t, tr, "P0.1.1", Building, Change{By: RoleQA, Note: "tests fail"})
	mustApply(t, tr, "P0.1.1", QA, Change{By: RoleWorker})
	mustApply(t, tr, "P0.1.1", Review, Change{By: RoleQA})
	e := mustApply(t, tr, "P0.1.1", Done, Change{By: RoleLead, Evidence: []string{"PR #1"}})

	it := tr.Find("P0.1.1")
	if it.Status != Done || it.QARound != 2 || it.Finished == "" || it.Started == "" {
		t.Fatalf("unexpected item after pipeline: %+v", it)
	}
	if it.Owner != "gameplay" || it.Model != "coder" {
		t.Errorf("owner/model not kept: %+v", it)
	}
	if e.From != Review || e.To != Done || e.QARound != 2 {
		t.Errorf("unexpected ledger entry: %+v", e)
	}
	if err := tr.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestRulesAreEnforced(t *testing.T) {
	type step struct {
		to string
		c  Change
	}
	cases := []struct {
		name  string
		setup []step
		to    string
		c     Change
		want  string
	}{
		{"worker cannot mark done", []step{{Building, Change{By: RoleWorker}}, {QA, Change{By: RoleWorker}}, {Review, Change{By: RoleQA}}},
			Done, Change{By: RoleWorker, Evidence: []string{"x"}}, "may not move"},
		{"qa cannot mark done", []step{{Building, Change{By: RoleWorker}}, {QA, Change{By: RoleWorker}}, {Review, Change{By: RoleQA}}},
			Done, Change{By: RoleQA, Evidence: []string{"x"}}, "may not move"},
		{"done needs evidence", []step{{Building, Change{By: RoleWorker}}, {QA, Change{By: RoleWorker}}, {Review, Change{By: RoleQA}}},
			Done, Change{By: RoleLead}, "needs --evidence"},
		{"cannot skip qa", []step{{Building, Change{By: RoleWorker}}},
			Review, Change{By: RoleLead}, "cannot go from building to review"},
		{"cannot skip review", []step{{Building, Change{By: RoleWorker}}, {QA, Change{By: RoleWorker}}},
			Done, Change{By: RoleLead, Evidence: []string{"x"}}, "cannot go from qa to done"},
		{"worker cannot pass its own qa", []step{{Building, Change{By: RoleWorker}}, {QA, Change{By: RoleWorker}}},
			Review, Change{By: RoleWorker}, "may not move"},
		{"unknown role", nil, Building, Change{By: "intern"}, "--by must be"},
		{"cannot go back to todo", []step{{Building, Change{By: RoleWorker}}}, Todo, Change{By: RoleLead}, "cannot move"},
		{"block needs reason", nil, Blocked, Change{By: RoleWorker}, "blocking needs"},
		{"cancel needs reason", nil, Cancelled, Change{By: RoleLead}, "needs --note"},
		{"worker cannot cancel", nil, Cancelled, Change{By: RoleWorker, Note: "bored"}, "may not move"},
		{"worker cannot cancel by blocking first", []step{{Blocked, Change{By: RoleWorker, Note: "x"}}},
			Cancelled, Change{By: RoleWorker, Note: "y"}, "may not move"},
		{"worker cannot unblock into review", []step{{Building, Change{By: RoleWorker}}, {QA, Change{By: RoleWorker}}, {Review, Change{By: RoleQA}}, {Blocked, Change{By: RoleWorker, Note: "x"}}},
			Review, Change{By: RoleWorker}, "may not move"},
		{"blank evidence is not evidence", []step{{Building, Change{By: RoleWorker}}, {QA, Change{By: RoleWorker}}, {Review, Change{By: RoleQA}}},
			Done, Change{By: RoleLead, Evidence: []string{"", "  "}}, "needs --evidence"},
		{"evidence given earlier does not satisfy done", []step{{Building, Change{By: RoleWorker, Evidence: []string{"junk"}}}, {QA, Change{By: RoleWorker}}, {Review, Change{By: RoleQA}}},
			Done, Change{By: RoleLead}, "needs --evidence"},
		{"blank note is not a reason", nil, Blocked, Change{By: RoleWorker, Note: "   "}, "blocking needs"},
	}
	for _, tc := range cases {
		tr := sample()
		for _, s := range tc.setup {
			mustApply(t, tr, "P0.2", s.to, s.c)
		}
		before := *tr.Find("P0.2")
		_, err := tr.Apply("P0.2", tc.to, tc.c, now)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: want error containing %q, got %v", tc.name, tc.want, err)
		}
		after := *tr.Find("P0.2")
		if before.Status != after.Status || before.QARound != after.QARound {
			t.Errorf("%s: a rejected change modified the item", tc.name)
		}
	}
}

func TestGroupsCannotBeStaged(t *testing.T) {
	tr := sample()
	if _, err := tr.Apply("P0.1", Building, Change{By: RoleLead}, now); err == nil || !strings.Contains(err.Error(), "is a group") {
		t.Fatalf("want group error, got %v", err)
	}
	if _, err := tr.Apply("NOPE", Building, Change{By: RoleLead}, now); err == nil {
		t.Fatal("want error for unknown ID")
	}
}

func TestBlockAndUnblock(t *testing.T) {
	tr := sample()
	mustApply(t, tr, "P0.2", Building, Change{By: RoleWorker})
	mustApply(t, tr, "P0.2", QA, Change{By: RoleWorker})
	mustApply(t, tr, "P0.2", Blocked, Change{By: RoleQA, BlockedBy: []string{"P0.1.1"}})
	it := tr.Find("P0.2")
	if it.Status != Blocked || it.PrevStatus != QA {
		t.Fatalf("unexpected blocked item: %+v", it)
	}
	if err := tr.Validate(); err != nil {
		t.Fatal(err)
	}
	if _, err := tr.Apply("P0.2", Review, Change{By: RoleQA}, now); err == nil {
		t.Fatal("a blocked item must return to its previous status first")
	}
	mustApply(t, tr, "P0.2", QA, Change{By: RoleWorker})
	if it.Status != QA || it.QARound != 1 || len(it.BlockedBy) != 0 || it.PrevStatus != "" {
		t.Fatalf("unblock did not restore the item cleanly: %+v", it)
	}
}

func TestReopenAndCancel(t *testing.T) {
	tr := sample()
	for _, s := range []struct {
		to string
		c  Change
	}{
		{Building, Change{By: RoleWorker}}, {QA, Change{By: RoleWorker}}, {Review, Change{By: RoleQA}},
		{Done, Change{By: RoleLead, Evidence: []string{"PR #2"}}},
	} {
		mustApply(t, tr, "P0.2", s.to, s.c)
	}
	if _, err := tr.Apply("P0.2", Building, Change{By: RolePM, Note: "regression"}, now); err == nil {
		t.Fatal("only lead or owner may reopen")
	}
	if _, err := tr.Apply("P0.2", Building, Change{By: RoleLead}, now); err == nil {
		t.Fatal("reopening needs a note")
	}
	mustApply(t, tr, "P0.2", Building, Change{By: RoleLead, Note: "regression"})
	if it := tr.Find("P0.2"); it.Finished != "" || len(it.Evidence) != 1 {
		t.Fatalf("reopen should clear finished and keep evidence: %+v", it)
	}

	// Reopened work needs fresh evidence, and finished work cannot be cancelled.
	mustApply(t, tr, "P0.2", QA, Change{By: RoleWorker})
	mustApply(t, tr, "P0.2", Review, Change{By: RoleQA})
	if _, err := tr.Apply("P0.2", Done, Change{By: RoleLead}, now); err == nil {
		t.Fatal("a reopened item needs new evidence to be done again")
	}
	mustApply(t, tr, "P0.2", Done, Change{By: RoleLead, Evidence: []string{"PR #3"}})
	if _, err := tr.Apply("P0.2", Cancelled, Change{By: RoleLead, Note: "oops"}, now); err == nil {
		t.Fatal("a done item must not be cancellable")
	}

	mustApply(t, tr, "M8", Cancelled, Change{By: RoleOwner, Note: "out of scope"})
	if _, err := tr.Apply("M8", Building, Change{By: RoleLead}, now); err == nil {
		t.Fatal("a cancelled item must stay cancelled")
	}
	if err := tr.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestProgressRollsUp(t *testing.T) {
	tr := sample()
	finish := func(id string) {
		mustApply(t, tr, id, Building, Change{By: RoleWorker})
		mustApply(t, tr, id, QA, Change{By: RoleWorker})
		mustApply(t, tr, id, Review, Change{By: RoleQA})
		mustApply(t, tr, id, Done, Change{By: RoleLead, Evidence: []string{"e"}})
	}
	finish("P0.1.1")
	if d, n := tr.Progress("P0.1"); d != 1 || n != 2 {
		t.Errorf("P0.1 = %d/%d, want 1/2", d, n)
	}
	if d, n := tr.Progress("P0"); d != 1 || n != 3 {
		t.Errorf("P0 = %d/%d, want 1/3", d, n)
	}
	if d, n := tr.Progress(""); d != 1 || n != 4 {
		t.Errorf("all = %d/%d, want 1/4", d, n)
	}
	mustApply(t, tr, "P0.1.2", Cancelled, Change{By: RoleLead, Note: "dropped"})
	if d, n := tr.Progress("P0.1"); d != 1 || n != 1 {
		t.Errorf("cancelled items must leave the total: got %d/%d", d, n)
	}
	// "P0" must not match an unrelated ID that merely starts with the same letters.
	tr.Items = append(tr.Items, &Item{ID: "P0A", Title: "Other", Status: Todo})
	if _, n := tr.Progress("P0"); n != 2 {
		t.Errorf("P0 total = %d, want 2 (P0A must not be counted)", n)
	}
}

func TestAdd(t *testing.T) {
	tr := sample()
	if err := tr.Add(&Item{ID: "P0.1.3", Title: "Third"}); err != nil {
		t.Fatal(err)
	}
	if tr.Items[4].ID != "P0.1.3" {
		t.Errorf("new item not placed after its siblings: %s", tr.Items[4].ID)
	}
	// Adding under a todo leaf turns that leaf into a group.
	if err := tr.Add(&Item{ID: "M8.1", Title: "Breakdown"}); err != nil {
		t.Fatal(err)
	}
	tr.Find("P0.2").Acceptance = "the whole thing works"
	if err := tr.Add(&Item{ID: "P0.2.1", Title: "Part"}); err != nil {
		t.Fatal(err)
	}
	if got := tr.Find("P0.2"); got.Status != "" || got.Acceptance != "the whole thing works" {
		t.Errorf("a leaf that becomes a group must keep its acceptance: %+v", got)
	}
	if tr.Find("M8").Status != "" {
		t.Error("parent should have become a group")
	}
	if err := tr.Add(&Item{ID: "P0.1.9", Title: "Skips numbers"}); err == nil || !strings.Contains(err.Error(), "next free ID under P0.1 is P0.1.4") {
		t.Errorf("add must take the next free number, got %v", err)
	}
	if err := tr.Add(&Item{ID: "P0.1.3", Title: "Again"}); err == nil {
		t.Error("duplicate add must fail")
	}
	if err := tr.Add(&Item{ID: "Z9.1", Title: "Orphan"}); err == nil {
		t.Error("add under a missing parent must fail")
	}
	if err := tr.Validate(); err != nil {
		t.Fatal(err)
	}
}

func TestGenerateAndCheck(t *testing.T) {
	tr := sample()
	dir := t.TempDir()
	if err := tr.WriteGenerated(dir); err != nil {
		t.Fatal(err)
	}
	drift, err := tr.CheckGenerated(dir)
	if err != nil || len(drift) != 0 {
		t.Fatalf("fresh output should be current: %v %v", drift, err)
	}

	overview, _ := os.ReadFile(filepath.Join(dir, "TRACKING.md"))
	if !strings.Contains(string(overview), "0 of 4 items done (0%)") {
		t.Errorf("overview missing totals:\n%s", overview)
	}
	phase, _ := os.ReadFile(filepath.Join(dir, "phases", "P0.md"))
	for _, want := range []string{"- [ ] **P0.1 Group** — 0/2 (0%)", "  - [ ] **P0.1.1** First — todo", "_Done when:_ it works"} {
		if !strings.Contains(string(phase), want) {
			t.Errorf("phase file missing %q:\n%s", want, phase)
		}
	}

	// A status change makes the phase file and the overview (whose State column
	// moves to "in progress") stale until regenerated; other phases stay current.
	mustApply(t, tr, "P0.2", Building, Change{By: RoleWorker, Owner: "tools", Model: "coder"})
	drift, _ = tr.CheckGenerated(dir)
	if len(drift) != 2 || drift[0] != "TRACKING.md" || drift[1] != filepath.Join("phases", "P0.md") {
		t.Errorf("want TRACKING.md and phases/P0.md stale, got %v", drift)
	}

	// The overview shows work in flight, not only what is done.
	if err := tr.WriteGenerated(dir); err != nil {
		t.Fatal(err)
	}
	overview, _ = os.ReadFile(filepath.Join(dir, "TRACKING.md"))
	for _, want := range []string{
		"## In flight",
		"| **P0.2** | Leaf under phase | building | tools | coder | 0 | 2026-12-20T12:00:00Z |",
		"Last change: 2026-12-20T12:00:00Z — **P0.2** Leaf under phase is `building`",
		"| [P0](phases/P0.md) | Phase zero | 2 | 0 | 1 | 0 | 0 | 0 | 0 | 3 | 0% | 0 | in progress |",
	} {
		if !strings.Contains(string(overview), want) {
			t.Errorf("overview missing %q:\n%s", want, overview)
		}
	}

	// A hand edit and a leftover file are both reported.
	if err := tr.WriteGenerated(dir); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(dir, "TRACKING.md"), []byte("edited by hand"), 0o644)
	os.WriteFile(filepath.Join(dir, "phases", "OLD.md"), []byte("left over"), 0o644)
	drift, _ = tr.CheckGenerated(dir)
	if len(drift) != 2 {
		t.Errorf("want 2 drifted files, got %v", drift)
	}
	if err := tr.WriteGenerated(dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(dir, "phases", "OLD.md")); !os.IsNotExist(err) {
		t.Error("leftover phase file should have been removed")
	}
}

func TestSaveLoadAndLedger(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "tracker.json")
	tr := sample()
	e := mustApply(t, tr, "P0.2", Building, Change{By: RoleWorker})
	if err := tr.Save(file); err != nil {
		t.Fatal(err)
	}
	loaded, err := Load(file)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Find("P0.2").Status != Building || len(loaded.Items) != len(tr.Items) {
		t.Error("round trip lost data")
	}
	ledger := filepath.Join(dir, "ledger.jsonl")
	for range 2 {
		if err := AppendLedger(ledger, e); err != nil {
			t.Fatal(err)
		}
	}
	data, _ := os.ReadFile(ledger)
	if got := strings.Count(string(data), "\n"); got != 2 {
		t.Errorf("ledger has %d lines, want 2", got)
	}

	for name, content := range map[string]string{
		"unknown fields": `{"version":1,"items":[],"extra":true}`,
		"wrong version":  `{"version":99,"items":[]}`,
		"trailing data":  `{"version":1,"items":[]} GARBAGE`,
	} {
		os.WriteFile(file, []byte(content), 0o644)
		if _, err := Load(file); err == nil {
			t.Errorf("%s must be rejected", name)
		}
	}
}

func TestNoteKeepsStatus(t *testing.T) {
	tr := sample()
	mustApply(t, tr, "P0.2", Building, Change{By: RoleWorker})
	e, err := tr.Note("P0.2", RoleWorker, "  half the files written  ", now.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	it := tr.Find("P0.2")
	if it.Status != Building || it.Note != "half the files written" || it.Updated != "2026-12-20T12:01:00Z" {
		t.Errorf("unexpected item after note: %+v", it)
	}
	if e.From != Building || e.To != Building {
		t.Errorf("a note must not change status in the ledger: %+v", e)
	}
	if err := tr.CheckLedger([]LedgerEntry{{ID: "P0.2", To: Building}, e}); err != nil {
		t.Errorf("ledger check after a note: %v", err)
	}
	for name, call := range map[string]func() error{
		"blank":   func() error { _, err := tr.Note("P0.2", RoleWorker, " ", now); return err },
		"group":   func() error { _, err := tr.Note("P0.1", RoleWorker, "x", now); return err },
		"unknown": func() error { _, err := tr.Note("NOPE", RoleWorker, "x", now); return err },
		"role":    func() error { _, err := tr.Note("P0.2", "intern", "x", now); return err },
	} {
		if call() == nil {
			t.Errorf("note with %s input must fail", name)
		}
	}
	files := tr.Generate()
	if p := files[filepath.Join("phases", "P0.md")]; !strings.Contains(p, "Last change: 2026-12-20T12:01:00Z — **P0.2** is `building` — half the files written") ||
		!strings.Contains(p, "| 2 | 0 | 1 | 0 | 0 | 0 | 0 |") {
		t.Errorf("phase page should show stage counts and the last change:\n%s", p)
	}
}

func TestCheckLedger(t *testing.T) {
	tr := sample()
	var entries []LedgerEntry
	entries = append(entries, mustApply(t, tr, "P0.2", Building, Change{By: RoleWorker}))
	entries = append(entries, mustApply(t, tr, "P0.2", QA, Change{By: RoleWorker}))
	if err := tr.CheckLedger(entries); err != nil {
		t.Fatalf("tracker and ledger should agree: %v", err)
	}
	// A hand edit to the tracker is caught, in either direction.
	tr.Find("P0.2").Status = Review
	if err := tr.CheckLedger(entries); err == nil || !strings.Contains(err.Error(), "tracker says review but the ledger says qa") {
		t.Errorf("want mismatch error, got %v", err)
	}
	tr.Find("P0.2").Status = QA
	tr.Find("M8").Status = Building
	if err := tr.CheckLedger(entries); err == nil || !strings.Contains(err.Error(), "M8: tracker says building but the ledger says todo") {
		t.Errorf("want unlogged-change error, got %v", err)
	}
}

func TestLockSerialises(t *testing.T) {
	dir := t.TempDir()
	unlock, err := Lock(dir, time.Second)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Lock(dir, 100*time.Millisecond); err == nil {
		t.Fatal("a second lock must wait and then time out while the first is held")
	}
	unlock()
	unlock2, err := Lock(dir, time.Second)
	if err != nil {
		t.Fatalf("lock should be free after unlock: %v", err)
	}
	unlock2()
}
