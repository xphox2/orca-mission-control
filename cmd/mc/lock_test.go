package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xphox2/orca-mission-control/internal/collect"
	"github.com/xphox2/orca-mission-control/internal/config"
	"github.com/xphox2/orca-mission-control/internal/editorlock"
	"github.com/xphox2/orca-mission-control/internal/eventlog"
	"github.com/xphox2/orca-mission-control/internal/model"
)

// runLockMain calls the command's testable core and captures its streams.
func runLockMain(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := lockMain(args, &stdout, &stderr)
	return code, stdout.String(), stderr.String()
}

// lockEvents reads the event log the commands write into back.
func lockEvents(t *testing.T, repo string) []model.Event {
	t.Helper()
	events, _, _, err := eventlog.ReadFrom(filepath.Join(repo, "mission-control", "data", "events.jsonl"), 0)
	if err != nil {
		t.Fatal(err)
	}
	return events
}

// locksDir is the locks folder writeRepo points the commands at, so that no
// test touches the real locks.
func locksDir(repo string) string { return filepath.Join(repo, "locks") }

// Two checkouts see the same lock: there is one editor, however many
// worktrees there are. Each still gets its own events.
func TestLockIsSharedByAllCheckouts(t *testing.T) {
	one, two := writeRepo(t), writeRepo(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(editorlock.DirEnv, "") // the real default, under a home of our own
	for _, name := range []string{model.LockEditor, model.LockCommandlet} {
		if code, _, errOut := runLockMain(t, "acquire", "--name", name, "--holder", "a", "--repo", one); code != 0 {
			t.Fatalf("%s: acquire in the first checkout exited %d: %s", name, code, errOut)
		}
		code, _, errOut := runLockMain(t, "acquire", "--name", name, "--holder", "b", "--repo", two)
		if code != 3 || !strings.Contains(errOut, "held by a since ") {
			t.Errorf("%s: acquire in the second checkout exited %d (%q), want 3 naming the holder", name, code, errOut)
		}
		if _, out, _ := runLockMain(t, "status", "--name", name, "--repo", two); !strings.HasPrefix(out, name+": a,") {
			t.Errorf("status in the second checkout = %q, want the holder a", out)
		}
	}
	// The dashboard's collector reads the same place, whatever it watches.
	p, err := collect.NewLocks(collect.Config{RepoDir: two}).Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if p.Locks.Editor == nil || p.Locks.Editor.AgentID != "a" || p.Locks.Commandlet == nil {
		t.Errorf("the collector sees %+v, want both locks held by a", p.Locks)
	}
	if n := len(lockEvents(t, one)); n != 2 {
		t.Errorf("the first checkout's event log holds %d events, want 2", n)
	}
	if n := len(lockEvents(t, two)); n != 0 {
		t.Errorf("the second checkout's event log holds %d events, want none", n)
	}
}

// --token keeps a run that lost its lock away from the next one's.
func TestLockToken(t *testing.T) {
	repo := writeRepo(t)
	args := func(cmd, token string) []string {
		return []string{cmd, "--name", "commandlet", "--holder", "a", "--token", token, "--repo", repo}
	}
	if code, _, errOut := runLockMain(t, args("acquire", "run-b")...); code != 0 {
		t.Fatalf("acquire exited %d: %s", code, errOut)
	}
	for _, cmd := range []string{"beat", "release"} {
		code, _, errOut := runLockMain(t, args(cmd, "run-a")...)
		if code != 4 || !strings.Contains(errOut, "another run of a took it") {
			t.Errorf("%s with another token exited %d (%q), want 4 saying so", cmd, code, errOut)
		}
		if code, _, errOut := runLockMain(t, args(cmd, "run-b")...); code != 0 {
			t.Errorf("%s with its own token exited %d: %s", cmd, code, errOut)
		}
	}
}

// acquireExpired holds one lock with a past time and a minimal TTL, so the
// lock is expired by the time the real clock of a command looks at it.
func acquireExpired(t *testing.T, repo, name, agentID string) {
	t.Helper()
	old := time.Now().UTC().Add(-time.Hour)
	_, err := editorlock.Acquire(locksDir(repo), editorlock.Request{
		Name: name, AgentID: agentID, TTL: editorlock.MinTTL,
	}, old)
	if err != nil {
		t.Fatal(err)
	}
}

// The whole acquire / held / beat / release cycle with its events, and the
// exit codes of each step.
func TestLockCycle(t *testing.T) {
	repo := writeRepo(t)

	// acquire as a: exit 0, the lock printed as JSON.
	code, out, errOut := runLockMain(t, "acquire", "--name", "editor", "--holder", "a",
		"--item", "ITEM-7", "--text", "building the level", "--repo", repo)
	if code != 0 {
		t.Fatalf("acquire exited %d, stderr: %s", code, errOut)
	}
	var st editorlock.State
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		t.Fatalf("acquire stdout is not JSON: %q: %v", out, err)
	}
	if st.Name != model.LockEditor || st.AgentID != "a" || st.Item != "ITEM-7" || st.Text != "building the level" {
		t.Fatalf("acquire printed %+v", st)
	}
	if st.TTLSeconds != 600 {
		t.Errorf("the default editor TTL is %ds, want 600 (10m)", st.TTLSeconds)
	}

	// One editor.lock event: the holder, the item and the text.
	events := lockEvents(t, repo)
	if len(events) != 1 {
		t.Fatalf("the event log holds %d events, want 1: %+v", len(events), events)
	}
	if events[0].Type != model.EvEditorLock || events[0].Agent == nil || events[0].Agent.ID != "a" ||
		events[0].Agent.Item != "ITEM-7" || events[0].Text != "building the level" {
		t.Fatalf("editor.lock event = %+v", events[0])
	}

	// acquire as b: exit 3, the holder named on stderr.
	code, _, errOut = runLockMain(t, "acquire", "--name", "editor", "--holder", "b", "--repo", repo)
	if code != 3 {
		t.Fatalf("a refused acquire exited %d, want 3", code)
	}
	if !strings.Contains(errOut, "held by a since ") || !strings.Contains(errOut, "expires ") ||
		!strings.Contains(errOut, "building the level") {
		t.Errorf("stderr = %q, want the holder, the times and the text", errOut)
	}

	// beat as b: exit 4.
	if code, _, _ = runLockMain(t, "beat", "--name", "editor", "--holder", "b", "--repo", repo); code != 4 {
		t.Fatalf("a beat by a non-holder exited %d, want 4", code)
	}

	// beat as a: exit 0, nothing printed, no event.
	code, out, errOut = runLockMain(t, "beat", "--name", "editor", "--holder", "a",
		"--text", "still swapping", "--repo", repo)
	if code != 0 {
		t.Fatalf("a beat by the holder exited %d: %s", code, errOut)
	}
	if out != "" {
		t.Errorf("beat printed %q, want nothing", out)
	}
	if events := lockEvents(t, repo); len(events) != 1 {
		t.Errorf("a beat posted events: %+v", events)
	}

	// release as b: exit 4, and the lock stands.
	if code, _, _ = runLockMain(t, "release", "--name", "editor", "--holder", "b", "--repo", repo); code != 4 {
		t.Fatalf("a release by a non-holder exited %d, want 4", code)
	}
	if st, err := editorlock.ReadRaw(locksDir(repo), model.LockEditor); err != nil || st == nil || st.AgentID != "a" {
		t.Fatalf("the failed release changed the lock: %+v, %v", st, err)
	}

	// release as a: exit 0, and the editor.free event.
	if code, _, errOut = runLockMain(t, "release", "--name", "editor", "--holder", "a", "--repo", repo); code != 0 {
		t.Fatalf("a release by the holder exited %d: %s", code, errOut)
	}
	events = lockEvents(t, repo)
	if len(events) != 2 {
		t.Fatalf("the event log holds %d events, want 2: %+v", len(events), events)
	}
	if events[1].Type != model.EvEditorFree || events[1].Agent == nil || events[1].Agent.ID != "a" {
		t.Fatalf("editor.free event = %+v", events[1])
	}

	// status shows it free again.
	code, out, _ = runLockMain(t, "status", "--repo", repo)
	if code != 0 || out != "editor: free\ncommandlet: free\n" {
		t.Fatalf("status after release = %q (exit %d)", out, code)
	}
}

// A renewal — an acquire by the holder — refreshes the lock and posts
// nothing.
func TestLockRenewalPostsNothing(t *testing.T) {
	repo := writeRepo(t)
	code, out, errOut := runLockMain(t, "acquire", "--name", "editor", "--holder", "a",
		"--text", "first", "--repo", repo)
	if code != 0 {
		t.Fatalf("the first acquire exited %d: %s", code, errOut)
	}
	var first editorlock.State
	if err := json.Unmarshal([]byte(out), &first); err != nil {
		t.Fatal(err)
	}

	code, out, _ = runLockMain(t, "acquire", "--name", "editor", "--holder", "a",
		"--text", "second", "--repo", repo)
	if code != 0 {
		t.Fatalf("the renewal exited %d", code)
	}
	var st editorlock.State
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		t.Fatal(err)
	}
	if st.Text != "second" {
		t.Errorf("the renewal did not update the text: %+v", st)
	}
	// Since keeps the first acquire's time: the renewal did not take the
	// lock afresh.
	if !st.Since.Equal(first.Since) {
		t.Errorf("Since moved on a renewal: %v, want %v", st.Since, first.Since)
	}
	if !st.Heartbeat.After(first.Heartbeat) && !st.Heartbeat.Equal(first.Heartbeat) {
		t.Errorf("Heartbeat went backwards: %v after %v", st.Heartbeat, first.Heartbeat)
	}

	if events := lockEvents(t, repo); len(events) != 1 {
		t.Fatalf("a renewal posted events: %+v", events)
	}
	// The lock is still held by a, with the new text.
	got, err := editorlock.ReadRaw(locksDir(repo), model.LockEditor)
	if err != nil || got == nil || got.AgentID != "a" || got.Text != "second" {
		t.Fatalf("the lock after the renewal = %+v, %v", got, err)
	}
}

// An expired lock is taken over: the old holder is freed first (warn), then
// the new one takes it.
func TestLockTakeOver(t *testing.T) {
	repo := writeRepo(t)
	acquireExpired(t, repo, model.LockEditor, "a")

	code, out, errOut := runLockMain(t, "acquire", "--name", "editor", "--holder", "b",
		"--text", "took over", "--repo", repo)
	if code != 0 {
		t.Fatalf("the take-over exited %d: %s", code, errOut)
	}
	var st editorlock.State
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		t.Fatal(err)
	}
	if st.AgentID != "b" {
		t.Fatalf("the take-over left the lock with %+v", st)
	}

	events := lockEvents(t, repo)
	if len(events) != 2 {
		t.Fatalf("the event log holds %d events, want 2: %+v", len(events), events)
	}
	// First the old holder is freed, with a warning naming them.
	if events[0].Type != model.EvEditorFree || events[0].Level != model.LevelWarn ||
		events[0].Agent == nil || events[0].Agent.ID != "a" {
		t.Fatalf("the expiry event = %+v", events[0])
	}
	if !strings.HasPrefix(events[0].Text, "expired: a silent for ") {
		t.Errorf("the expiry text = %q", events[0].Text)
	}
	// Then the new holder.
	if events[1].Type != model.EvEditorLock || events[1].Agent == nil || events[1].Agent.ID != "b" ||
		events[1].Text != "took over" {
		t.Fatalf("the take event = %+v", events[1])
	}
}

// The commandlet lock posts note events instead of editor events.
func TestLockCommandletEvents(t *testing.T) {
	repo := writeRepo(t)

	// A fresh take.
	code, out, errOut := runLockMain(t, "acquire", "--name", "commandlet", "--holder", "qa",
		"--text", "baking the first level", "--repo", repo)
	if code != 0 {
		t.Fatalf("the commandlet acquire exited %d: %s", code, errOut)
	}
	var st editorlock.State
	if err := json.Unmarshal([]byte(out), &st); err != nil {
		t.Fatal(err)
	}
	if st.TTLSeconds != 2700 {
		t.Errorf("the default commandlet TTL is %ds, want 2700 (45m)", st.TTLSeconds)
	}
	events := lockEvents(t, repo)
	if len(events) != 1 || events[0].Type != model.EvNote ||
		events[0].Text != "commandlet lock taken by qa: baking the first level" {
		t.Fatalf("the commandlet events = %+v", events)
	}

	// A beat posts nothing.
	if code, _, _ = runLockMain(t, "beat", "--name", "commandlet", "--holder", "qa", "--repo", repo); code != 0 {
		t.Fatalf("the commandlet beat exited %d", code)
	}
	if events := lockEvents(t, repo); len(events) != 1 {
		t.Fatalf("a commandlet beat posted events: %+v", events)
	}

	// A release.
	if code, _, errOut = runLockMain(t, "release", "--name", "commandlet", "--holder", "qa", "--repo", repo); code != 0 {
		t.Fatalf("the commandlet release exited %d: %s", code, errOut)
	}
	events = lockEvents(t, repo)
	if len(events) != 2 || events[1].Type != model.EvNote ||
		events[1].Text != "commandlet lock released by qa" {
		t.Fatalf("the release events = %+v", events)
	}

	// An expired commandlet lock is taken over with a warning first.
	acquireExpired(t, repo, model.LockCommandlet, "old")
	if code, _, errOut = runLockMain(t, "acquire", "--name", "commandlet", "--holder", "new", "--repo", repo); code != 0 {
		t.Fatalf("the commandlet take-over exited %d: %s", code, errOut)
	}
	events = lockEvents(t, repo)
	if len(events) != 4 {
		t.Fatalf("the event log holds %d events, want 4: %+v", len(events), events)
	}
	if events[2].Type != model.EvNote || events[2].Level != model.LevelWarn ||
		!strings.HasPrefix(events[2].Text, "commandlet lock expired: old silent for ") {
		t.Fatalf("the commandlet expiry event = %+v", events[2])
	}
	if events[3].Type != model.EvNote || events[3].Text != "commandlet lock taken by new" {
		t.Fatalf("the commandlet take event = %+v", events[3])
	}
}

// status in both forms: free, held and expired.
func TestLockStatusForms(t *testing.T) {
	repo := writeRepo(t)

	// Free.
	code, out, _ := runLockMain(t, "status", "--repo", repo)
	if code != 0 || out != "editor: free\ncommandlet: free\n" {
		t.Fatalf("status (free) = %q (exit %d)", out, code)
	}
	code, out, _ = runLockMain(t, "status", "--json", "--repo", repo)
	if code != 0 || strings.TrimSpace(out) != `{"editor":null,"commandlet":null}` {
		t.Fatalf("status --json (free) = %q (exit %d)", out, code)
	}

	// Held.
	if code, _, errOut := runLockMain(t, "acquire", "--name", "editor", "--holder", "a",
		"--item", "ITEM-7", "--text", "building the level", "--repo", repo); code != 0 {
		t.Fatalf("acquire exited %d: %s", code, errOut)
	}
	code, out, _ = runLockMain(t, "status", "--repo", repo)
	if code != 0 {
		t.Fatalf("status exited %d", code)
	}
	if !strings.Contains(out, "editor: a, item ITEM-7, held ") ||
		!strings.Contains(out, ", expires in ") ||
		!strings.Contains(out, "— building the level") ||
		!strings.Contains(out, "commandlet: free") {
		t.Errorf("status (held) = %q", out)
	}
	code, out, _ = runLockMain(t, "status", "--json", "--repo", repo)
	if code != 0 {
		t.Fatalf("status --json exited %d", code)
	}
	var view struct {
		Editor     *model.EditorLock `json:"editor"`
		Commandlet *model.EditorLock `json:"commandlet"`
	}
	if err := json.Unmarshal([]byte(out), &view); err != nil {
		t.Fatalf("status --json is not JSON: %q: %v", out, err)
	}
	if view.Editor == nil || view.Editor.AgentID != "a" || view.Editor.Item != "ITEM-7" || !view.Editor.Expires.Equal(view.Editor.Heartbeat.Add(10*time.Minute)) {
		t.Fatalf("status --json (held) = %+v", view.Editor)
	}
	if view.Commandlet != nil {
		t.Errorf("the commandlet lock reads as held: %+v", view.Commandlet)
	}

	// Expired: free with a note in the text form, null in the JSON form.
	acquireExpired(t, repo, model.LockCommandlet, "c")
	code, out, _ = runLockMain(t, "status", "--repo", repo)
	if code != 0 {
		t.Fatalf("status exited %d", code)
	}
	if !strings.Contains(out, "commandlet: free (expired: c silent since ") {
		t.Errorf("status (expired) = %q", out)
	}
	if !strings.Contains(out, "editor: a,") {
		t.Errorf("the held editor lock vanished from the status: %q", out)
	}
	code, out, _ = runLockMain(t, "status", "--json", "--repo", repo)
	if err := json.Unmarshal([]byte(out), &view); err != nil {
		t.Fatal(err)
	}
	if view.Commandlet != nil {
		t.Errorf("an expired lock reads as held in JSON: %+v", view.Commandlet)
	}

	// --name shows one lock only.
	code, out, _ = runLockMain(t, "status", "--name", "editor", "--repo", repo)
	if code != 0 || strings.Count(out, "\n") != 1 || !strings.HasPrefix(out, "editor: a, item ITEM-7, held ") {
		t.Fatalf("status --name editor = %q (exit %d)", out, code)
	}
	code, out, _ = runLockMain(t, "status", "--json", "--name", "commandlet", "--repo", repo)
	if code != 0 || strings.TrimSpace(out) != `{"commandlet":null}` {
		t.Fatalf("status --json --name commandlet = %q (exit %d)", out, code)
	}
}

// Every usage error exits 2.
func TestLockUsageErrors(t *testing.T) {
	repo := writeRepo(t)
	cases := [][]string{
		{}, // no subcommand
		{"bogus", "--repo", repo},
		{"acquire", "--repo", repo}, // no --name
		{"acquire", "--name", "bogus", "--holder", "a", "--repo", repo},
		{"acquire", "--name", "editor", "--repo", repo}, // no --holder
		{"acquire", "--name", "editor", "--holder", "a", "--ttl", "5s", "--repo", repo},
		{"acquire", "--name", "editor", "--holder", "a", "--ttl", "5h", "--repo", repo},
		{"acquire", "--name", "editor", "--holder", "a", "--ttl", "0", "--repo", repo}, // not "the default"
		{"acquire", "--name", "editor", "--holder", "a", "--nope", "--repo", repo},
		{"beat", "--repo", repo},
		{"beat", "--name", "editor", "--repo", repo},
		{"release", "--repo", repo},
		{"release", "--name", "editor", "--repo", repo},
		{"status", "--name", "bogus", "--repo", repo},
		{"status", "junk", "--repo", repo},
		{"beat", "--name", "editor", "--holder", "a", "junk", "--repo", repo},
		{"release", "--name", "editor", "--holder", "a", "junk", "--repo", repo},
	}
	for _, args := range cases {
		code, _, errOut := runLockMain(t, args...)
		if code != 2 {
			t.Errorf("%v exited %d, want 2 (stderr: %q)", args, code, errOut)
		}
	}
}

// A corrupt lock file is an error everywhere, and status exits non-zero for
// it alone.
func TestLockCorruptFile(t *testing.T) {
	repo := writeRepo(t)
	dir := locksDir(repo)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(dir, model.LockEditor+".json")
	if err := os.WriteFile(bad, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"acquire", "--name", "editor", "--holder", "a", "--repo", repo},
		{"beat", "--name", "editor", "--holder", "a", "--repo", repo},
		{"release", "--name", "editor", "--holder", "a", "--repo", repo},
		{"status", "--repo", repo},
		{"status", "--json", "--repo", repo},
	} {
		code, _, errOut := runLockMain(t, args...)
		if code != 1 {
			t.Errorf("%v exited %d, want 1", args, code)
		}
		if !strings.Contains(errOut, bad) {
			t.Errorf("%v: stderr %q does not name %s", args, errOut, bad)
		}
	}
}

// A lock whose event cannot be written still stands: the command warns and
// keeps its exit code.
func TestLockEventFailureIsAWarning(t *testing.T) {
	repo := writeRepo(t)
	// A path whose parent is a file: the log cannot be created.
	blocker := filepath.Join(t.TempDir(), "blocker")
	if err := os.WriteFile(blocker, []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}
	eventsPath := filepath.Join(blocker, "events.jsonl")

	code, out, errOut := runLockMain(t, "acquire", "--name", "editor", "--holder", "a",
		"--repo", repo, "--events", eventsPath)
	if code != 0 {
		t.Fatalf("acquire with an unwritable event log exited %d, want 0: %s", code, errOut)
	}
	if !strings.Contains(errOut, "warning") {
		t.Errorf("stderr = %q, want a warning about the event", errOut)
	}
	if !strings.Contains(out, `"agentId":"a"`) {
		t.Errorf("stdout = %q, want the lock as JSON", out)
	}
	// The lock itself was taken.
	st, err := editorlock.ReadRaw(locksDir(repo), model.LockEditor)
	if err != nil || st == nil || st.AgentID != "a" {
		t.Fatalf("the lock was not taken: %+v, %v", st, err)
	}
	// And a release whose event cannot be written also stands.
	if code, _, errOut = runLockMain(t, "release", "--name", "editor", "--holder", "a",
		"--repo", repo, "--events", eventsPath); code != 0 || !strings.Contains(errOut, "warning") {
		t.Fatalf("release with an unwritable event log = %d / %q", code, errOut)
	}
	if st, err := editorlock.ReadRaw(locksDir(repo), model.LockEditor); err != nil || st != nil {
		t.Fatalf("the release did not remove the lock file: %+v, %v", st, err)
	}
}

// The default event log is the one the checkout holds, like for mc event.
func TestLockDefaultEventPath(t *testing.T) {
	repo := writeRepo(t)
	work := t.TempDir()
	t.Chdir(work)
	if code, _, _ := runLockMain(t, "acquire", "--name", "editor", "--holder", "a", "--repo", repo); code != 0 {
		t.Fatalf("acquire exited %d", code)
	}
	want := filepath.Join(repo, "mission-control", "data", "events.jsonl")
	events := lockEvents(t, repo)
	if len(events) != 1 {
		t.Fatalf("the event was not written to %s: %+v", want, events)
	}
}

// --no-renew refuses a renewal even for the holder's own agent id: exit 3
// with the same stderr line as for any other holder. Two runs of a script
// sharing an agent id must not take each other's lock.
func TestLockNoRenew(t *testing.T) {
	repo := writeRepo(t)
	if code, _, errOut := runLockMain(t, "acquire", "--name", "editor", "--holder", "a",
		"--text", "first run", "--repo", repo); code != 0 {
		t.Fatalf("the first acquire exited %d: %s", code, errOut)
	}

	// The same agent with --no-renew: refused, exit 3, the holder named.
	code, _, errOut := runLockMain(t, "acquire", "--name", "editor", "--holder", "a",
		"--no-renew", "--repo", repo)
	if code != 3 {
		t.Fatalf("--no-renew on the holder's own lock exited %d, want 3 (stderr: %q)", code, errOut)
	}
	if !strings.Contains(errOut, "held by a since ") || !strings.Contains(errOut, "expires ") ||
		!strings.Contains(errOut, "first run") {
		t.Errorf("stderr = %q, want the holder, the times and the text", errOut)
	}
	// The lock stands with the first run's text: the refusal changed nothing.
	st, err := editorlock.ReadRaw(locksDir(repo), model.LockEditor)
	if err != nil || st == nil || st.AgentID != "a" || st.Text != "first run" {
		t.Fatalf("the refused acquire changed the lock: %+v, %v", st, err)
	}

	// Without the flag the same agent renews: exit 0, as before.
	if code, _, errOut = runLockMain(t, "acquire", "--name", "editor", "--holder", "a", "--repo", repo); code != 0 {
		t.Fatalf("a plain acquire by the holder exited %d: %s", code, errOut)
	}

	// An expired lock is taken even with --no-renew: the holder is gone.
	if code, _, errOut = runLockMain(t, "release", "--name", "editor", "--holder", "a", "--repo", repo); code != 0 {
		t.Fatalf("the release exited %d: %s", code, errOut)
	}
	acquireExpired(t, repo, model.LockEditor, "c")
	if code, _, errOut = runLockMain(t, "acquire", "--name", "editor", "--holder", "c",
		"--no-renew", "--repo", repo); code != 0 {
		t.Fatalf("--no-renew on an expired lock exited %d: %s", code, errOut)
	}
	st, err = editorlock.ReadRaw(locksDir(repo), model.LockEditor)
	if err != nil || st == nil || st.AgentID != "c" {
		t.Fatalf("the take-over left %+v, want c", st)
	}
}

// The expiry event names a short silence in seconds: a 40
// second silence read as "silent for 0m" looks like "no silence".
func TestLockExpiryEventNamesShortSilence(t *testing.T) {
	repo := writeRepo(t)
	// A lock taken 40 seconds ago with the minimum TTL: expired 10 seconds
	// ago, silent for 40 seconds.
	old := time.Now().UTC().Add(-40 * time.Second)
	if _, err := editorlock.Acquire(locksDir(repo), editorlock.Request{
		Name: model.LockEditor, AgentID: "a", TTL: editorlock.MinTTL,
	}, old); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := runLockMain(t, "acquire", "--name", "editor", "--holder", "b", "--repo", repo); code != 0 {
		t.Fatalf("the editor take-over exited %d: %s", code, errOut)
	}
	events := lockEvents(t, repo)
	if len(events) != 2 {
		t.Fatalf("the event log holds %d events, want 2: %+v", len(events), events)
	}
	if events[0].Type != model.EvEditorFree || events[0].Level != model.LevelWarn {
		t.Fatalf("the expiry event = %+v", events[0])
	}
	if strings.Contains(events[0].Text, "silent for 0m") {
		t.Errorf("a 40-second silence reads as %q", events[0].Text)
	}
	if !strings.Contains(events[0].Text, "silent for ") {
		t.Errorf("the expiry text does not name the silence: %q", events[0].Text)
	}

	// The same for the commandlet expiry text.
	oldC := time.Now().UTC().Add(-40 * time.Second)
	if _, err := editorlock.Acquire(locksDir(repo), editorlock.Request{
		Name: model.LockCommandlet, AgentID: "old", TTL: editorlock.MinTTL,
	}, oldC); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := runLockMain(t, "acquire", "--name", "commandlet", "--holder", "new", "--repo", repo); code != 0 {
		t.Fatalf("the commandlet take-over exited %d: %s", code, errOut)
	}
	events = lockEvents(t, repo)
	if len(events) != 4 {
		t.Fatalf("the event log holds %d events, want 4: %+v", len(events), events)
	}
	if events[2].Type != model.EvNote || events[2].Level != model.LevelWarn {
		t.Fatalf("the commandlet expiry event = %+v", events[2])
	}
	if strings.Contains(events[2].Text, "silent for 0m") {
		t.Errorf("a 40-second silence reads as %q", events[2].Text)
	}
}

// The exit-4 detail is honest when the lock file cannot be re-read:
// it says the re-read failed and names the file, not "the lock is
// free", which is a guess the error does not support.
func TestLockNotHolderDetailHonestWhenReReadFails(t *testing.T) {
	repo := writeRepo(t)
	dir := locksDir(repo)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(dir, model.LockEditor+".json")
	if err := os.WriteFile(bad, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	err := notHolderError(dir, model.LockEditor, "a", "beat", time.Now().UTC())
	if strings.Contains(err.Error(), "the lock is free") {
		t.Errorf("the re-read failed but the detail claims the lock is free: %v", err)
	}
	if !strings.Contains(err.Error(), bad) {
		t.Errorf("the detail does not name the unreadable file %s: %v", bad, err)
	}
	if !errors.Is(err, editorlock.ErrNotHolder) {
		t.Errorf("err = %v, must still wrap ErrNotHolder (exit 4)", err)
	}
}

// A stray argument is refused before anything is written. The flag package
// drops every flag after it, so the command would otherwise post its events to
// the checkout it was started in instead of the one --repo names.
func TestLockTrailingArgumentTouchesNothing(t *testing.T) {
	here, named := writeRepo(t), writeRepo(t)
	t.Setenv("MC_REPO", "")
	t.Chdir(here)
	code, _, errOut := runLockMain(t, "acquire", "--name", "editor", "--holder", "a",
		"--no-renew", "true", "--ttl", "2h", "--repo", named)
	if code != 2 {
		t.Errorf("a trailing argument exited %d, want 2", code)
	}
	if !strings.Contains(errOut, `"true"`) {
		t.Errorf("stderr = %q, want it to name the argument", errOut)
	}
	for _, repo := range []string{here, named} {
		if _, err := os.Stat(locksDir(repo)); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("the refused command touched %s (stat: %v)", locksDir(repo), err)
		}
	}
}

// The same for mc event: unquoted text must not send a cut-off event to the
// default log instead of the one --events names.
func TestEventTrailingArgumentWritesNothing(t *testing.T) {
	repo := writeRepo(t)
	t.Setenv("MC_REPO", "")
	t.Chdir(repo)
	named := filepath.Join(t.TempDir(), "events.jsonl")
	err := runEvent([]string{"--type", "note", "--text", "hello", "world", "--events", named})
	if err == nil || !strings.Contains(err.Error(), `"world"`) {
		t.Errorf("err = %v, want it to name the argument", err)
	}
	if events := lockEvents(t, repo); len(events) != 0 {
		t.Errorf("the refused event was written to the default log: %+v", events)
	}
}

// The locks belong to the machine, so every command works outside a project. Only
// the event needs one: without it the lock changes and the command says so.
func TestLockWithoutAProject(t *testing.T) {
	locks := t.TempDir()
	t.Setenv(editorlock.DirEnv, locks)
	t.Setenv("MC_REPO", "")
	outside := t.TempDir()
	if repo, err := config.FindRepoFrom(outside); err == nil {
		t.Skipf("the temporary folder is inside a project: %s", repo)
	}
	t.Chdir(outside)

	const noEvent = "the lock changed but no event was written"
	const noOld = "no project here, so it is not known whether an mc before 0.3.1 holds this lock"
	for _, name := range []string{model.LockEditor, model.LockCommandlet} {
		code, out, errOut := runLockMain(t, "acquire", "--name", name, "--holder", "a")
		if code != 0 || !strings.Contains(out, `"agentId":"a"`) || strings.Count(errOut, noEvent) != 1 ||
			strings.Count(errOut, noOld) != 1 || strings.Count(errOut, "\n") != 2 {
			t.Fatalf("%s: acquire = %d, %q, %q; want the lock and one warning each about the event and the old folder", name, code, out, errOut)
		}
		// The lock in the new folder holds all the same.
		if code, _, errOut := runLockMain(t, "acquire", "--name", name, "--holder", "b"); code != 3 || !strings.Contains(errOut, "held by a") {
			t.Errorf("%s: acquire by another = %d, %q; want 3", name, code, errOut)
		}
		// A renewal and a beat announce nothing, so no event is missing.
		if code, _, errOut := runLockMain(t, "acquire", "--name", name, "--holder", "a"); code != 0 ||
			strings.Count(errOut, "\n") != 1 || !strings.Contains(errOut, noOld) {
			t.Errorf("%s: renewal = %d, %q", name, code, errOut)
		}
		if code, _, errOut := runLockMain(t, "beat", "--name", name, "--holder", "a"); code != 0 || errOut != "" {
			t.Errorf("%s: beat = %d, %q", name, code, errOut)
		}
		// Which old folder to look in is not known here. Status says so once.
		for _, form := range [][]string{{"status", "--name", name}, {"status", "--name", name, "--json"}} {
			code, out, errOut := runLockMain(t, form...)
			if code != 0 || strings.Count(out, "\n") != 1 || !strings.Contains(out, name) || !strings.Contains(out, "a") ||
				strings.Count(errOut, "\n") != 1 || !strings.Contains(errOut, "no project here") {
				t.Errorf("%v = %d, %q, %q; want the lock and one note", form, code, out, errOut)
			}
		}
		if code, _, _ := runLockMain(t, "release", "--name", name, "--holder", "b"); code != 4 {
			t.Errorf("%s: release by another = %d, want 4", name, code)
		}
		if code, _, errOut := runLockMain(t, "release", "--name", name, "--holder", "a"); code != 0 || strings.Count(errOut, noEvent) != 1 {
			t.Errorf("%s: release = %d, %q; want success and one warning", name, code, errOut)
		}
		if st, err := editorlock.ReadRaw(locks, name); err != nil || st != nil {
			t.Errorf("%s: still held after the release: %+v, %v", name, st, err)
		}
	}
}

// Every command says that an older mc left locks in the checkout, and status
// shows them. The one that is held here is the other one than the commands use.
func TestLockWarnsAboutTheOldFolder(t *testing.T) {
	repo := writeRepo(t)
	old := filepath.Join(repo, "mission-control", "data", "locks")
	now := time.Now().UTC()
	take := func(name, holder string, at time.Time) {
		t.Helper()
		if _, err := editorlock.Acquire(old, editorlock.Request{Name: name, AgentID: holder, TTL: 10 * time.Minute}, at); err != nil {
			t.Fatal(err)
		}
	}
	each := func(want int, texts ...string) {
		t.Helper()
		// The lines of status about the old locks follow the warning.
		shown := func(args []string) int {
			if args[0] != "status" || args[len(args)-1] == "--json" {
				return 0
			}
			n := 0
			for _, name := range []string{"editor.json", "commandlet.json"} {
				if _, err := os.Stat(filepath.Join(old, name)); err == nil {
					n++
				}
			}
			return n
		}
		for _, args := range [][]string{
			{"acquire", "--name", "editor", "--holder", "new"},
			{"beat", "--name", "editor", "--holder", "new"},
			{"status"},
			{"status", "--json"},
			{"release", "--name", "editor", "--holder", "new"},
		} {
			code, _, errOut := runLockMain(t, append(args, "--repo", repo)...)
			if code != 0 || strings.Count(errOut, "warning: ") != want || strings.Count(errOut, "\n") != want+shown(args) {
				t.Errorf("%v = %d, %q; want success and %d warning(s)", args, code, errOut, want)
			}
			for _, text := range texts {
				if !strings.Contains(errOut, text) {
					t.Errorf("%v: the warning lacks %q: %q", args, text, errOut)
				}
			}
		}
	}

	each(0) // no old folder
	if err := os.MkdirAll(old, 0o755); err != nil {
		t.Fatal(err)
	}
	each(0) // nothing in it

	take(model.LockEditor, "old-1", now.Add(-time.Hour))
	take(model.LockCommandlet, "old-2", now)
	each(1, old, locksDir(repo), "editor (expired, was held by old-1)", "commandlet (HELD by old-2 until ", "delete the .json files")

	// A script that reads stdout sees one line per lock.
	_, out, errOut := runLockMain(t, "status", "--repo", repo)
	if out != "editor: free\ncommandlet: free\n" {
		t.Errorf("status = %q", out)
	}
	lines := strings.Split(strings.TrimSpace(errOut), "\n")
	if len(lines) != 3 || !strings.HasPrefix(lines[1], "editor (old location): free (expired: old-1 ") ||
		!strings.HasPrefix(lines[2], "commandlet (old location): old-2, held ") {
		t.Errorf("status on stderr = %q", errOut)
	}
	if _, _, errOut = runLockMain(t, "status", "--name", "commandlet", "--repo", repo); strings.Contains(errOut, "editor (old location)") {
		t.Errorf("status --name commandlet = %q", errOut)
	}
	type answer struct {
		Editor *model.EditorLock      `json:"editor"`
		Old    map[string]oldLockView `json:"oldLocation"`
	}
	asJSON := func() (view answer) {
		t.Helper()
		_, out, _ := runLockMain(t, "status", "--json", "--repo", repo)
		if err := json.Unmarshal([]byte(out), &view); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
		return view
	}
	view := asJSON()
	if e, c := view.Old["editor"], view.Old["commandlet"]; view.Editor != nil || len(view.Old) != 2 ||
		e.EditorLock == nil || e.AgentID != "old-1" || !e.Expired || c.EditorLock == nil || c.AgentID != "old-2" || c.Expired {
		t.Errorf("status --json = %+v", view)
	}

	// Only expired ones left: still there for whoever has to delete them.
	take(model.LockEditor, "old-1", now.Add(-time.Hour))
	if err := os.Remove(filepath.Join(old, "commandlet.json")); err != nil {
		t.Fatal(err)
	}
	if view := asJSON(); len(view.Old) != 1 || !view.Old["editor"].Expired {
		t.Errorf("status --json with an expired old lock only = %+v", view)
	}

	// A damaged one is named and does not stop a command about another lock.
	if err := os.WriteFile(filepath.Join(old, "commandlet.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	each(1, "commandlet (not readable)")
	if _, _, errOut = runLockMain(t, "status", "--repo", repo); !strings.Contains(errOut, "commandlet (old location): not readable: ") {
		t.Errorf("status = %q", errOut)
	}
	if view := asJSON(); view.Old["commandlet"].Error == "" {
		t.Errorf("status --json with a damaged old lock = %+v", view)
	}
	if err := os.Remove(filepath.Join(old, "commandlet.json")); err != nil {
		t.Fatal(err)
	}

	// With MC_LOCK_DIR on the old folder its locks are the current ones.
	t.Setenv(editorlock.DirEnv, old)
	take(model.LockCommandlet, "old-2", now)
	if code, out, errOut := runLockMain(t, "status", "--name", "commandlet", "--repo", repo); code != 0 || errOut != "" || strings.Contains(out, "old location") {
		t.Errorf("status = %d, %q, %q; want no warning", code, out, errOut)
	}
}

// Two agents must not share the workstation because one of them still has an
// older mc: a lock held in the old folder refuses acquire like any held lock.
func TestLockAcquireRefusesAnOldHeldLock(t *testing.T) {
	repo := writeRepo(t)
	old := filepath.Join(repo, "mission-control", "data", "locks")
	hold := func(at time.Time) {
		t.Helper()
		if _, err := editorlock.Acquire(old, editorlock.Request{Name: model.LockEditor, AgentID: "old-1", Text: "lighting", TTL: 10 * time.Minute}, at); err != nil {
			t.Fatal(err)
		}
	}
	acquire := func(name, holder string) (int, string, string) {
		t.Helper()
		return runLockMain(t, "acquire", "--name", name, "--holder", holder, "--repo", repo)
	}
	file := filepath.Join(old, "editor.json")

	hold(time.Now().UTC())
	before, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	for _, holder := range []string{"new", "old-1"} { // its holder has to release it as well
		code, out, errOut := acquire(model.LockEditor, holder)
		if code != 3 || out != "" || !strings.HasPrefix(errOut, "held by old-1 since ") {
			t.Fatalf("acquire by %s = %d, %q, %q; want 3 naming the holder", holder, code, out, errOut)
		}
		for _, want := range []string{": lighting\n", file, "mc lock release --name editor --holder old-1", "delete the file"} {
			if !strings.Contains(errOut, want) {
				t.Errorf("acquire by %s: the message lacks %q: %q", holder, want, errOut)
			}
		}
	}
	if st, err := editorlock.ReadRaw(locksDir(repo), model.LockEditor); err != nil || st != nil {
		t.Errorf("a refused acquire took the lock: %+v, %v", st, err)
	}
	if after, err := os.ReadFile(file); err != nil || !bytes.Equal(before, after) {
		t.Errorf("the old file changed: %s, %v", after, err)
	}
	if n := len(lockEvents(t, repo)); n != 0 {
		t.Errorf("a refused acquire wrote %d events", n)
	}
	// The locks are independent of each other, in the old folder as well.
	if code, _, errOut := acquire(model.LockCommandlet, "new"); code != 0 {
		t.Errorf("acquire of the other lock = %d, %q", code, errOut)
	}

	// Nobody can tell whether a damaged one is held.
	if err := os.WriteFile(file, []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := acquire(model.LockEditor, "new"); code != 1 || !strings.Contains(errOut, file) {
		t.Errorf("acquire beside a damaged old lock = %d, %q; want 1 naming the file", code, errOut)
	}

	// An expired one is only reported.
	if err := os.Remove(file); err != nil {
		t.Fatal(err)
	}
	hold(time.Now().UTC().Add(-time.Hour))
	if code, _, errOut := acquire(model.LockEditor, "new"); code != 0 || !strings.Contains(errOut, "editor (expired, was held by old-1)") {
		t.Errorf("acquire beside an expired old lock = %d, %q; want success and the warning", code, errOut)
	}
}

// Looking at the locks leaves nothing behind.
func TestLockStatusWritesNothing(t *testing.T) {
	repo := writeRepo(t)
	list := func() (paths []string) {
		t.Helper()
		if err := filepath.WalkDir(repo, func(path string, _ os.DirEntry, err error) error {
			paths = append(paths, path)
			return err
		}); err != nil {
			t.Fatal(err)
		}
		return paths
	}
	before := list()
	for _, args := range [][]string{{"status"}, {"status", "--json"}} {
		if code, _, errOut := runLockMain(t, append(args, "--repo", repo)...); code != 0 {
			t.Fatalf("%v = %d, %q", args, code, errOut)
		}
	}
	if after := list(); strings.Join(after, "\n") != strings.Join(before, "\n") {
		t.Errorf("status changed the files from %v to %v", before, after)
	}
}

// Both commands call a wrong command line by the same exit code.
func TestEventUsageErrorsExitTwo(t *testing.T) {
	for _, args := range [][]string{
		{"--type", "note", "stray"},
		{"--text", "no type"},
		{"--type", "note", "--role", "pm"},
		{"--nope"},
		{"--help"},
	} {
		var err error
		captureStderr(t, func() { err = runEvent(args) })
		if err == nil || exitCode(err) != 2 {
			t.Errorf("%v: %v, exit %d, want 2", args, err, exitCode(err))
		}
	}
	if exitCode(errors.New("disk full")) != 1 {
		t.Error("another error must exit 1")
	}
}
