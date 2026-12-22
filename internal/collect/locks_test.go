package collect

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xphox2/orca-mission-control/internal/editorlock"
	"github.com/xphox2/orca-mission-control/internal/model"
)

// locksFolder points the collector at an empty locks folder and returns it.
func locksFolder(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	t.Setenv(editorlock.DirEnv, dir)
	return dir
}

func TestLocksNameAndInterval(t *testing.T) {
	c := NewLocks(Config{})
	if c.Name() != "locks" {
		t.Errorf("Name = %q, want locks", c.Name())
	}
	if c.Interval() != 2*time.Second {
		t.Errorf("Interval = %s, want 2s", c.Interval())
	}
}

// A free pair: no lock files at all. The view is there, both locks nil.
func TestLocksFree(t *testing.T) {
	locksFolder(t)
	c := NewLocks(Config{})
	p, err := c.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if p.Source != "locks" {
		t.Errorf("Source = %q, want locks", p.Source)
	}
	if p.Locks == nil {
		t.Fatal("Patch.Locks is nil, want an empty view")
	}
	if p.Locks.Editor != nil || p.Locks.Commandlet != nil {
		t.Errorf("locks = %+v, want both nil", p.Locks)
	}
}

// A missing locks directory is not an error: both locks are free.
func TestLocksMissingDirectory(t *testing.T) {
	t.Setenv(editorlock.DirEnv, filepath.Join(t.TempDir(), "never", "made"))
	c := NewLocks(Config{})
	p, err := c.Collect(context.Background())
	if err != nil {
		t.Fatalf("a missing locks directory must not be an error: %v", err)
	}
	if p.Locks == nil || p.Locks.Editor != nil || p.Locks.Commandlet != nil {
		t.Fatalf("locks = %+v, want both nil", p.Locks)
	}
}

// A held lock is reported with its times, the expiry computed.
func TestLocksHeld(t *testing.T) {
	dir := locksFolder(t)
	base := time.Now().UTC() // held for the next ten minutes
	_, err := editorlock.Acquire(dir, editorlock.Request{
		Name: model.LockEditor, AgentID: "lead", Item: "ITEM-7", Text: "building the level", TTL: 10 * time.Minute,
	}, base)
	if err != nil {
		t.Fatal(err)
	}

	c := NewLocks(Config{})
	p, err := c.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	ed := p.Locks.Editor
	if ed == nil {
		t.Fatal("the editor lock is missing from the view")
	}
	if ed.Name != model.LockEditor || ed.AgentID != "lead" || ed.Item != "ITEM-7" || ed.Text != "building the level" {
		t.Errorf("editor lock = %+v", ed)
	}
	if !ed.Since.Equal(base) || !ed.Heartbeat.Equal(base) {
		t.Errorf("since/heartbeat = %v/%v, want %v", ed.Since, ed.Heartbeat, base)
	}
	if !ed.Expires.Equal(base.Add(10 * time.Minute)) {
		t.Errorf("expires = %v, want %v", ed.Expires, base.Add(10*time.Minute))
	}
	if p.Locks.Commandlet != nil {
		t.Errorf("commandlet = %+v, want nil", p.Locks.Commandlet)
	}
}

// An expired lock is free.
func TestLocksExpired(t *testing.T) {
	dir := locksFolder(t)
	old := time.Now().UTC().Add(-2 * time.Hour)
	_, err := editorlock.Acquire(dir, editorlock.Request{
		Name: model.LockCommandlet, AgentID: "qa", TTL: time.Minute,
	}, old)
	if err != nil {
		t.Fatal(err)
	}

	c := NewLocks(Config{})
	p, err := c.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if p.Locks.Commandlet != nil {
		t.Fatalf("an expired lock reads as held: %+v", p.Locks.Commandlet)
	}
}

// Both locks held by different agents at the same time.
func TestLocksBothHeld(t *testing.T) {
	dir := locksFolder(t)
	base := time.Now().UTC().Add(-time.Minute)
	if _, err := editorlock.Acquire(dir, editorlock.Request{
		Name: model.LockEditor, AgentID: "lead", TTL: 10 * time.Minute,
	}, base); err != nil {
		t.Fatal(err)
	}
	if _, err := editorlock.Acquire(dir, editorlock.Request{
		Name: model.LockCommandlet, AgentID: "qa", TTL: 45 * time.Minute,
	}, base); err != nil {
		t.Fatal(err)
	}

	c := NewLocks(Config{})
	p, err := c.Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if p.Locks.Editor == nil || p.Locks.Editor.AgentID != "lead" {
		t.Errorf("editor = %+v, want lead", p.Locks.Editor)
	}
	if p.Locks.Commandlet == nil || p.Locks.Commandlet.AgentID != "qa" {
		t.Errorf("commandlet = %+v, want qa", p.Locks.Commandlet)
	}
}

// A corrupt lock file is an error naming the file; no partial view is
// returned, because an unknown lock must not read as free.
func TestLocksCorruptFile(t *testing.T) {
	dir := locksFolder(t)
	bad := filepath.Join(dir, model.LockEditor+".json")
	if err := os.WriteFile(bad, []byte("{not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	// The other lock is fine; it must not hide the corrupt one.
	if _, err := editorlock.Acquire(dir, editorlock.Request{
		Name: model.LockCommandlet, AgentID: "qa", TTL: 45 * time.Minute,
	}, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}

	c := NewLocks(Config{})
	p, err := c.Collect(context.Background())
	if err == nil {
		t.Fatal("a corrupt lock file must be an error")
	}
	if !strings.Contains(err.Error(), bad) {
		t.Errorf("err = %v, want it to name %s", err, bad)
	}
	if p.Locks != nil {
		t.Errorf("Patch.Locks = %+v, want nil with an error", p.Locks)
	}
}

// The collector never writes: a Collect on an empty folder leaves it empty —
// no locks directory, no .lock files.
func TestLocksNeverWrites(t *testing.T) {
	parent := locksFolder(t)
	t.Setenv(editorlock.DirEnv, filepath.Join(parent, "locks"))
	c := NewLocks(Config{})
	if _, err := c.Collect(context.Background()); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(parent)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Errorf("Collect created %v, want nothing", names)
	}
}
