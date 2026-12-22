package tracker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// A note may hold anything an agent typed: a newline, a pipe, a pair of
// asterisks. The generated Markdown must stay well formed: one line per
// list item, no table broken in half and no heading invented by a note.
func TestNoteWithNewlineKeepsMarkdownWellFormed(t *testing.T) {
	tr := sample()
	mustApply(t, tr, "P0.1.1", Building, Change{By: RoleWorker, Owner: "tools", Model: "coder"})
	note := "round 2 findings:\n- T-1 vet failure\n\n**fake heading** | pipe |"
	if _, err := tr.Note("P0.1.1", RoleQA, note, now); err != nil {
		t.Fatalf("Note: %v", err)
	}

	dir := t.TempDir()
	if err := tr.WriteGenerated(dir); err != nil {
		t.Fatal(err)
	}
	overview, err := os.ReadFile(filepath.Join(dir, "TRACKING.md"))
	if err != nil {
		t.Fatal(err)
	}
	phase, err := os.ReadFile(filepath.Join(dir, "phases", "P0.md"))
	if err != nil {
		t.Fatal(err)
	}

	// The "Last change" line is one line and the note text is on it.
	var last string
	for _, line := range strings.Split(string(overview), "\n") {
		if strings.HasPrefix(line, "Last change:") {
			last = line
			break
		}
	}
	if last == "" {
		t.Fatalf("no Last change line in:\n%s", overview)
	}
	if strings.Contains(last, "\n") {
		t.Errorf("the Last change line is not one line: %q", last)
	}
	for _, want := range []string{"round 2 findings:", "- T-1 vet failure", "fake heading"} {
		if !strings.Contains(last, want) {
			t.Errorf("the Last change line is missing %q: %q", want, last)
		}
	}
	// The emphasis the note asked for is escaped, so the line cannot turn
	// into a heading or emphasis.
	if strings.Contains(last, "**fake heading**") {
		t.Errorf("the note's asterisks were not escaped: %q", last)
	}
	if !strings.Contains(last, `\|`) {
		t.Errorf("the note's pipe was not escaped: %q", last)
	}

	// The checklist item is one line and its acceptance line still hangs
	// under it.
	items := 0
	for _, line := range strings.Split(string(phase), "\n") {
		if strings.Contains(line, "P0.1.1") && strings.Contains(line, "note:") {
			items++
			if strings.Contains(line, "**fake heading**") {
				t.Errorf("the note's asterisks were not escaped: %q", line)
			}
		}
	}
	if items != 1 {
		t.Errorf("want one checklist line for P0.1.1, got %d:\n%s", items, phase)
	}
	if !strings.Contains(string(phase), "  - _Done when:_ it works") {
		t.Errorf("the acceptance line detached from its item:\n%s", phase)
	}
	// No line of the generated page is a heading that a note invented. The
	// first line is the page's own title.
	for i, line := range strings.Split(string(phase), "\n") {
		if i == 0 {
			continue
		}
		if strings.HasPrefix(strings.TrimSpace(line), "#") {
			t.Errorf("a note made a heading: %q", line)
		}
	}
}

// A note on a blocked item must not destroy the record of why it is blocked:
// the block reason may live only in the note.
func TestNoteOnBlockedItemKeepsTheReason(t *testing.T) {
	tr := sample()
	mustApply(t, tr, "P0.1.1", Building, Change{By: RoleWorker})
	mustApply(t, tr, "P0.1.1", Blocked, Change{By: RoleWorker, Note: "waiting for the art pack"})

	it := tr.Find("P0.1.1")
	if it.Status != Blocked || it.Note != "waiting for the art pack" {
		t.Fatalf("the item was not blocked with a reason: %+v", it)
	}

	if _, err := tr.Note("P0.1.1", RoleQA, "still waiting", now.Add(time.Minute)); err != nil {
		t.Fatalf("Note: %v", err)
	}
	it = tr.Find("P0.1.1")
	if !strings.Contains(it.Note, "waiting for the art pack") {
		t.Errorf("the note destroyed the reason of the block: %q", it.Note)
	}
	if !strings.Contains(it.Note, "still waiting") {
		t.Errorf("the new note is missing: %q", it.Note)
	}
	if it.Status != Blocked {
		t.Errorf("a note changed the status to %q", it.Status)
	}

	// The generated page carries the reason too, on one line.
	dir := t.TempDir()
	if err := tr.WriteGenerated(dir); err != nil {
		t.Fatal(err)
	}
	phase, err := os.ReadFile(filepath.Join(dir, "phases", "P0.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(phase), "waiting for the art pack") {
		t.Errorf("the reason of the block is not on the page:\n%s", phase)
	}
	for _, line := range strings.Split(string(phase), "\n") {
		if strings.Contains(line, "still waiting") && strings.Contains(line, "\n") {
			t.Errorf("the note is not on one line: %q", line)
		}
	}
}

// Every ledger entry says what it is: a status change, a note or an added
// item. Old entries without a kind are still read as they were.
func TestLedgerEntriesCarryAKind(t *testing.T) {
	tr := sample()
	change := mustApply(t, tr, "P0.1.1", Building, Change{By: RoleWorker})
	if change.Kind != KindChange {
		t.Errorf("a status change has kind %q, want %q", change.Kind, KindChange)
	}
	note, err := tr.Note("P0.1.1", RoleQA, "working on it", now)
	if err != nil {
		t.Fatal(err)
	}
	if note.Kind != KindNote {
		t.Errorf("a note has kind %q, want %q", note.Kind, KindNote)
	}
	if !note.IsNote() {
		t.Error("a note must be read as a note")
	}
	if change.IsNote() {
		t.Error("a status change must not be read as a note")
	}

	// An entry written before the kind field existed is read by its shape.
	old := LedgerEntry{ID: "P0.1.1", From: "building", To: "building"}
	if !old.IsNote() {
		t.Error("an old entry with from == to must be read as a note")
	}
	oldChange := LedgerEntry{ID: "P0.1.1", From: "todo", To: "building"}
	if oldChange.IsNote() {
		t.Error("an old entry with a different from and to is a change")
	}

	// A note is not a status change: the ledger check still agrees with the
	// tracker.
	entries := []LedgerEntry{change, note}
	if err := tr.CheckLedger(entries); err != nil {
		t.Errorf("CheckLedger: %v", err)
	}
}

// The ledger grows for ever; only its tail is read.
func TestReadLedgerTailReadsOnlyTheNewestEntries(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ledger.jsonl")
	var all []LedgerEntry
	for i := 0; i < 50; i++ {
		e := LedgerEntry{Time: "2026-12-20T12:00:00Z", ID: "P0.1.1", From: "todo", To: "building", By: "worker"}
		all = append(all, e)
	}
	if err := AppendLedger(path, all[0]); err != nil {
		t.Fatal(err)
	}
	l, err := OpenLedger(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range all[1:] {
		if err := l.Append(e); err != nil {
			t.Fatal(err)
		}
	}
	l.Close()

	tail, err := ReadLedgerTail(path, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(tail) != 10 {
		t.Fatalf("ReadLedgerTail returned %d entries, want 10", len(tail))
	}
	all, err = ReadLedger(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(all) != 50 {
		t.Fatalf("ReadLedger returned %d entries, want 50", len(all))
	}
	if tail[0].Time != all[40].Time {
		t.Errorf("the tail starts at the wrong entry")
	}

	// A missing file is empty, not an error.
	tail, err = ReadLedgerTail(filepath.Join(dir, "nothing.jsonl"), 10)
	if err != nil || len(tail) != 0 {
		t.Errorf("ReadLedgerTail on a missing file = %v, %v", tail, err)
	}
}
