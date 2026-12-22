package tracker

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A plan section is written by hand, by a person who may type anything in
// it: a pipe, an asterisk, a newline. The generated phase page must stay
// well formed, so the section is escaped like every other text that comes
// from the tracker.
func TestPlanSectionIsSafeForMarkdown(t *testing.T) {
	tr := sample()
	for _, it := range tr.Items {
		if it.ID == "P0" {
			it.Section = "Phase 0 | **bold**\nand a second line"
		}
	}

	dir := t.TempDir()
	if err := tr.WriteGenerated(dir); err != nil {
		t.Fatal(err)
	}
	phase, err := os.ReadFile(filepath.Join(dir, "phases", "P0.md"))
	if err != nil {
		t.Fatal(err)
	}

	var section string
	for _, line := range strings.Split(string(phase), "\n") {
		if strings.HasPrefix(line, "**") && strings.Contains(line, "Plan section:") {
			section = line
			break
		}
	}
	if section == "" {
		t.Fatalf("no Plan section line in:\n%s", phase)
	}
	// A pipe that is not escaped would break the table it sits in.
	withoutEscaped := strings.ReplaceAll(section, `\|`, "")
	if strings.Contains(withoutEscaped, "|") {
		t.Errorf("the plan section has a raw pipe: %q", section)
	}
	if strings.Contains(section, "**bold**") {
		t.Errorf("the plan section has raw emphasis: %q", section)
	}
	if !strings.Contains(section, `\|`) {
		t.Errorf("the plan section pipe was not escaped: %q", section)
	}
	// The newline of the section must not have made a second line.
	if strings.Contains(section, "and a second line\n") {
		t.Errorf("the plan section broke the line in two: %q", section)
	}
	if !strings.Contains(section, "and a second line") {
		t.Errorf("the plan section text is missing: %q", section)
	}
}

// The ledger can be shortened while it is read: the tail that was asked for
// is then shorter than it was. That is a short read, not an error, and the
// bytes that were read are the tail of the file as it is now.
func TestReadLedgerTailSurvivesAShortRead(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "ledger.jsonl")
	entry := LedgerEntry{Time: "2026-12-20T12:00:00Z", ID: "P0.1.1", From: "todo", To: "building", By: "worker"}
	if err := AppendLedger(path, entry); err != nil {
		t.Fatal(err)
	}

	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		t.Fatal(err)
	}
	// The file is cut shorter after it was measured.
	if err := os.Truncate(path, info.Size()/2); err != nil {
		t.Fatal(err)
	}

	tail, err := readTail(f, 0, info.Size())
	if err != nil {
		t.Fatalf("readTail: %v", err)
	}
	if len(tail) == 0 {
		t.Fatal("readTail read nothing")
	}
	if len(tail) > int(info.Size()) {
		t.Errorf("readTail read %d bytes, want at most %d", len(tail), info.Size())
	}
	// The bytes that were read are the file as it is now: no zero bytes.
	for i, b := range tail {
		if b == 0 {
			t.Fatalf("byte %d is zero: the short read was not cut back", i)
		}
	}
}
