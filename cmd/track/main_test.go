package main

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

const seed = `{
  "version": 1,
  "items": [
    {"id": "P0", "title": "Phase zero"},
    {"id": "P0.1", "title": "First", "status": "todo", "acceptance": "it works"},
    {"id": "P0.2", "title": "Second", "status": "todo"}
  ]
}
`

func track(t *testing.T, dir string, args ...string) (string, error) {
	t.Helper()
	var out bytes.Buffer
	err := run(append(args, "--dir", dir), &out, time.Date(2026, 12, 20, 12, 0, 0, 0, time.UTC))
	return out.String(), err
}

func TestCommandFlow(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "tracker.json"), []byte(seed), 0o644); err != nil {
		t.Fatal(err)
	}

	if _, err := track(t, dir, "validate"); err != nil {
		t.Fatal(err)
	}
	if _, err := track(t, dir, "gen", "--check"); err == nil {
		t.Fatal("check must fail before the checklists exist")
	}
	if _, err := track(t, dir, "gen"); err != nil {
		t.Fatal(err)
	}
	if _, err := track(t, dir, "gen", "--check"); err != nil {
		t.Fatal(err)
	}

	steps := [][]string{
		{"stage", "P0.1", "building", "--by", "worker", "--owner", "tools", "--model", "coder"},
		{"stage", "P0.1", "qa", "--by", "worker"},
		{"stage", "P0.1", "review", "--by", "qa"},
	}
	for _, s := range steps {
		if _, err := track(t, dir, s...); err != nil {
			t.Fatalf("%v: %v", s, err)
		}
	}
	if _, err := track(t, dir, "done", "P0.1", "--by", "worker", "--evidence", "PR #1"); err == nil {
		t.Fatal("a worker must not be able to mark work done")
	}
	if _, err := track(t, dir, "done", "P0.1", "--by", "lead"); err == nil {
		t.Fatal("done without evidence must fail")
	}
	if _, err := track(t, dir, "done", "P0.1", "--by", "lead", "--evidence", "PR #1"); err != nil {
		t.Fatal(err)
	}

	// Every accepted change regenerates the checklists and logs one ledger line.
	if _, err := track(t, dir, "gen", "--check"); err != nil {
		t.Fatalf("checklists should be current after track commands: %v", err)
	}
	phase, _ := os.ReadFile(filepath.Join(dir, "phases", "P0.md"))
	if !strings.Contains(string(phase), "- [x] **P0.1** First — done · tools (coder) · QA round 1 · evidence: PR #1") {
		t.Errorf("unexpected phase file:\n%s", phase)
	}
	ledger, _ := os.ReadFile(filepath.Join(dir, "ledger.jsonl"))
	if got := strings.Count(string(ledger), "\n"); got != 4 {
		t.Errorf("ledger has %d lines, want 4 (rejected changes must not be logged)", got)
	}

	// An unwritable ledger stops the change before the tracker is touched.
	before, _ := os.ReadFile(filepath.Join(dir, "tracker.json"))
	os.Chmod(filepath.Join(dir, "ledger.jsonl"), 0o444)
	if _, err := track(t, dir, "stage", "P0.2", "building", "--by", "worker"); err == nil && os.Getuid() != 0 {
		t.Error("a read-only ledger must fail the command")
	}
	after, _ := os.ReadFile(filepath.Join(dir, "tracker.json"))
	if string(before) != string(after) && os.Getuid() != 0 {
		t.Error("tracker.json changed although the ledger could not be written")
	}
	os.Chmod(filepath.Join(dir, "ledger.jsonl"), 0o644)

	if _, err := track(t, dir, "block", "P0.2", "--by", "pm", "--note", "waiting on owner"); err != nil {
		t.Fatal(err)
	}
	if _, err := track(t, dir, "unblock", "P0.2", "--by", "pm"); err != nil {
		t.Fatal(err)
	}
	if _, err := track(t, dir, "add", "P0.3", "--title", "Third"); err == nil {
		t.Fatal("add without a role must fail")
	}
	if _, err := track(t, dir, "add", "P0.3", "--title", "Third", "--by", "pm"); err != nil {
		t.Fatal(err)
	}
	// validate cross-checks the tracker against the ledger, add included.
	if out, err := track(t, dir, "validate"); err != nil || !strings.Contains(out, "agrees with the ledger") {
		t.Fatalf("validate = %q, %v", out, err)
	}
	if _, err := track(t, dir, "done", "P0.2", "--by", "owner", "--evidence", "x"); err == nil {
		t.Fatal("--by owner must be refused unless TRACK_ROLE says so")
	}
	out, err := track(t, dir, "summary")
	if err != nil || !strings.Contains(out, "Overall: 1/3 done") {
		t.Errorf("summary = %q, %v", out, err)
	}
	// Flags may come before the positional argument, as the README shows.
	out, err = track(t, dir, "list", "--status", "todo", "P0")
	if err != nil {
		t.Fatalf("list with flags before the ID: %v", err)
	}
	if !strings.Contains(out, "P0.2") || !strings.Contains(out, "P0.3") || strings.Contains(out, "P0.1 ") {
		t.Errorf("list --status todo = %q", out)
	}
	if _, err := track(t, dir, "nonsense"); err == nil {
		t.Error("unknown command must fail")
	}
}

func TestRolePinnedByEnvironment(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "tracker.json"), []byte(seed), 0o644)
	t.Setenv("TRACK_ROLE", "worker")
	if _, err := track(t, dir, "stage", "P0.1", "building"); err != nil {
		t.Fatalf("TRACK_ROLE should supply the role: %v", err)
	}
	if _, err := track(t, dir, "stage", "P0.1", "qa", "--by", "lead"); err == nil {
		t.Fatal("--by must not override TRACK_ROLE")
	}
}

// Eight agents changing different items at once must all land: this is the
// swarm case the lock exists for.
func TestConcurrentCommandsDoNotLoseChanges(t *testing.T) {
	dir := t.TempDir()
	var items strings.Builder
	const n = 8
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&items, `,{"id":"P0.%d","title":"Item %d","status":"todo"}`, i, i)
	}
	os.WriteFile(filepath.Join(dir, "tracker.json"), []byte(`{"version":1,"items":[{"id":"P0","title":"Phase"}`+items.String()+`]}`), 0o644)

	var wg sync.WaitGroup
	errs := make([]error, n)
	for i := 1; i <= n; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			_, errs[i-1] = track(t, dir, "stage", fmt.Sprintf("P0.%d", i), "building", "--by", "worker")
		}()
	}
	wg.Wait()
	for i, err := range errs {
		if err != nil {
			t.Fatalf("command %d: %v", i+1, err)
		}
	}
	out, err := track(t, dir, "list", "--status", "building")
	if err != nil || strings.Count(out, "building") != n {
		t.Errorf("want %d items building, got:\n%s (%v)", n, out, err)
	}
	if _, err := track(t, dir, "validate"); err != nil {
		t.Errorf("tracker and ledger disagree after concurrent runs: %v", err)
	}
	if _, err := track(t, dir, "gen", "--check"); err != nil {
		t.Errorf("checklists stale after concurrent runs: %v", err)
	}
}
