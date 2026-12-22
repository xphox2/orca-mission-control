package editorlock

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/xphox2/orca-mission-control/internal/model"
)

var base = time.Date(2026, 12, 21, 17, 0, 0, 0, time.UTC)

// acquireAs is a helper: acquire with a sane TTL and fail the test on error.
func acquireAs(t *testing.T, dir, name, agentID string, at time.Time, ttl time.Duration) Result {
	t.Helper()
	res, err := Acquire(dir, Request{Name: name, AgentID: agentID, TTL: ttl}, at)
	if err != nil {
		t.Fatalf("Acquire(%s, %s): %v", name, agentID, err)
	}
	return res
}

func TestValidName(t *testing.T) {
	if !ValidName(model.LockEditor) || !ValidName(model.LockCommandlet) {
		t.Error("the two lock names must be valid")
	}
	for _, bad := range []string{"", "Editor", "editor ", "foo", "../editor"} {
		if ValidName(bad) {
			t.Errorf("ValidName(%q) = true, want false", bad)
		}
	}
}

func TestAcquireFresh(t *testing.T) {
	dir := t.TempDir()
	res := acquireAs(t, dir, model.LockEditor, "lead", base, 10*time.Minute)

	if res.Renewed || res.TookOver != nil {
		t.Fatalf("a fresh acquire is neither a renewal nor a take-over: %+v", res)
	}
	if res.State.Name != model.LockEditor || res.State.AgentID != "lead" {
		t.Fatalf("state = %+v", res.State)
	}
	if !res.State.Since.Equal(base) || !res.State.Heartbeat.Equal(base) {
		t.Errorf("Since/Heartbeat = %v/%v, want both %v", res.State.Since, res.State.Heartbeat, base)
	}
	if res.State.TTLSeconds != 600 {
		t.Errorf("TTLSeconds = %d, want 600", res.State.TTLSeconds)
	}
	// Times are UTC and the file round-trips.
	got, err := ReadRaw(dir, model.LockEditor)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil {
		t.Fatal("ReadRaw = nil, want the state just written")
	}
	if got.Name != res.State.Name || got.AgentID != res.State.AgentID || got.Item != res.State.Item ||
		!got.Since.Equal(res.State.Since) || !got.Heartbeat.Equal(res.State.Heartbeat) ||
		got.TTLSeconds != res.State.TTLSeconds || got.Text != res.State.Text {
		t.Errorf("ReadRaw = %+v, want %+v", got, res.State)
	}
	if loc := res.State.Since.Location(); loc != time.UTC {
		t.Errorf("Since location = %v, want UTC", loc)
	}
}

func TestAcquireCarriesItemAndText(t *testing.T) {
	dir := t.TempDir()
	res, err := Acquire(dir, Request{
		Name: model.LockCommandlet, AgentID: "qa", Item: "ITEM-7", Text: "baking the first level", TTL: time.Hour,
	}, base)
	if err != nil {
		t.Fatal(err)
	}
	if res.State.Item != "ITEM-7" || res.State.Text != "baking the first level" {
		t.Fatalf("state = %+v, want the item and the text", res.State)
	}
	if res.State.TTLSeconds != 3600 {
		t.Errorf("TTLSeconds = %d, want 3600", res.State.TTLSeconds)
	}
}

func TestAcquireRenewal(t *testing.T) {
	dir := t.TempDir()
	acquireAs(t, dir, model.LockEditor, "lead", base, 10*time.Minute)

	at := base.Add(4 * time.Minute)
	res, err := Acquire(dir, Request{
		Name: model.LockEditor, AgentID: "lead", Item: "ITEM-9", Text: "now reviewing", TTL: 30 * time.Minute,
	}, at)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Renewed {
		t.Error("an acquire by the holder must be a renewal")
	}
	if res.TookOver != nil {
		t.Errorf("a renewal is not a take-over: %+v", res.TookOver)
	}
	if !res.State.Since.Equal(base) {
		t.Errorf("Since = %v, want the original %v", res.State.Since, base)
	}
	if !res.State.Heartbeat.Equal(at) {
		t.Errorf("Heartbeat = %v, want %v", res.State.Heartbeat, at)
	}
	if res.State.Item != "ITEM-9" || res.State.Text != "now reviewing" {
		t.Errorf("renewal did not update item/text: %+v", res.State)
	}
	if res.State.TTLSeconds != 1800 {
		t.Errorf("TTLSeconds = %d, want the new 1800", res.State.TTLSeconds)
	}

	// A renewal without item, text or TTL keeps them.
	at2 := at.Add(time.Minute)
	res2, err := Acquire(dir, Request{Name: model.LockEditor, AgentID: "lead"}, at2)
	if err != nil {
		t.Fatal(err)
	}
	if !res2.Renewed || res2.State.Item != "ITEM-9" || res2.State.Text != "now reviewing" || res2.State.TTLSeconds != 1800 {
		t.Errorf("a bare renewal must keep item, text and TTL: %+v", res2.State)
	}
	if !res2.State.Since.Equal(base) || !res2.State.Heartbeat.Equal(at2) {
		t.Errorf("renewal times = %v/%v, want %v/%v", res2.State.Since, res2.State.Heartbeat, base, at2)
	}
}

func TestAcquireHeldByAnother(t *testing.T) {
	dir := t.TempDir()
	acquireAs(t, dir, model.LockEditor, "lead", base, 10*time.Minute)

	_, err := Acquire(dir, Request{Name: model.LockEditor, AgentID: "worker", TTL: 10 * time.Minute}, base.Add(time.Minute))
	if !errors.Is(err, ErrHeld) {
		t.Fatalf("err = %v, want ErrHeld", err)
	}
	var held *HeldError
	if !errors.As(err, &held) {
		t.Fatalf("err = %v, want a *HeldError", err)
	}
	if held.State.AgentID != "lead" {
		t.Errorf("HeldError names %q, want lead", held.State.AgentID)
	}
	// The holder is untouched.
	got, _ := ReadRaw(dir, model.LockEditor)
	if got == nil || got.AgentID != "lead" {
		t.Fatalf("the refused acquire changed the lock: %+v", got)
	}
}

func TestAcquireTakeOver(t *testing.T) {
	dir := t.TempDir()
	acquireAs(t, dir, model.LockEditor, "lead", base, time.Minute)

	// One second past the time-to-live: the lock is free for the next agent.
	at := base.Add(61 * time.Second)
	res, err := Acquire(dir, Request{Name: model.LockEditor, AgentID: "worker", Text: "took over", TTL: 10 * time.Minute}, at)
	if err != nil {
		t.Fatal(err)
	}
	if res.TookOver == nil {
		t.Fatal("the take-over does not report the old holder")
	}
	if res.TookOver.AgentID != "lead" {
		t.Errorf("TookOver names %q, want lead", res.TookOver.AgentID)
	}
	if res.State.AgentID != "worker" || !res.State.Since.Equal(at) || !res.State.Heartbeat.Equal(at) {
		t.Errorf("take-over state = %+v, want localModel from %v", res.State, at)
	}

	// The same agent may also take over its own expired lock: it must
	// acquire again, not renew.
	dir2 := t.TempDir()
	acquireAs(t, dir2, model.LockEditor, "lead", base, time.Minute)
	res2, err := Acquire(dir2, Request{Name: model.LockEditor, AgentID: "lead", TTL: time.Minute}, base.Add(2*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if res2.Renewed {
		t.Error("an acquire after expiry must not be a renewal")
	}
	if res2.TookOver == nil || res2.TookOver.AgentID != "lead" {
		t.Errorf("an own-expiry take-over must report the old state: %+v", res2.TookOver)
	}
}

func TestExpiryBoundary(t *testing.T) {
	st := State{Heartbeat: base, TTLSeconds: 60}
	if !st.Expires().Equal(base.Add(time.Minute)) {
		t.Errorf("Expires = %v, want %v", st.Expires(), base.Add(time.Minute))
	}
	if st.Expired(base.Add(59 * time.Second)) {
		t.Error("a lock one second before its expiry is held")
	}
	if !st.Expired(base.Add(time.Minute)) {
		t.Error("now == Expires() must be expired")
	}
	if !st.Expired(base.Add(2 * time.Minute)) {
		t.Error("a lock past its expiry is expired")
	}
}

func TestBeat(t *testing.T) {
	dir := t.TempDir()
	acquireAs(t, dir, model.LockEditor, "lead", base, 10*time.Minute)

	at := base.Add(3 * time.Minute)
	st, err := Beat(dir, model.LockEditor, "lead", "", "still dressing the first level", at)
	if err != nil {
		t.Fatal(err)
	}
	if !st.Heartbeat.Equal(at) {
		t.Errorf("Heartbeat = %v, want %v", st.Heartbeat, at)
	}
	if st.Text != "still dressing the first level" {
		t.Errorf("Text = %q, want the new text", st.Text)
	}
	if !st.Since.Equal(base) {
		t.Errorf("Since moved: %v", st.Since)
	}

	// A beat without text keeps the old one.
	st2, err := Beat(dir, model.LockEditor, "lead", "", "", at.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if st2.Text != "still dressing the first level" {
		t.Errorf("an empty beat text must keep the old text: %q", st2.Text)
	}
}

func TestBeatAfterExpiryFails(t *testing.T) {
	dir := t.TempDir()
	acquireAs(t, dir, model.LockEditor, "lead", base, time.Minute)

	_, err := Beat(dir, model.LockEditor, "lead", "", "", base.Add(2*time.Minute))
	if !errors.Is(err, ErrNotHolder) {
		t.Fatalf("a beat after expiry = %v, want ErrNotHolder", err)
	}
	// The file is still there, expired: the next acquire takes it over.
	got, err := ReadRaw(dir, model.LockEditor)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.AgentID != "lead" {
		t.Fatalf("the expired file must stay for the take-over: %+v", got)
	}
}

func TestBeatOtherRules(t *testing.T) {
	dir := t.TempDir()
	// No file at all.
	if _, err := Beat(dir, model.LockEditor, "lead", "", "", base); !errors.Is(err, ErrNotHolder) {
		t.Errorf("beat on a free lock = %v, want ErrNotHolder", err)
	}
	// Another holder.
	acquireAs(t, dir, model.LockEditor, "lead", base, 10*time.Minute)
	if _, err := Beat(dir, model.LockEditor, "worker", "", "", base); !errors.Is(err, ErrNotHolder) {
		t.Errorf("beat by a non-holder = %v, want ErrNotHolder", err)
	}
	// The file is untouched.
	got, _ := ReadRaw(dir, model.LockEditor)
	if got == nil || got.AgentID != "lead" {
		t.Fatalf("a failed beat changed the lock: %+v", got)
	}
}

func TestRelease(t *testing.T) {
	dir := t.TempDir()
	acquireAs(t, dir, model.LockEditor, "lead", base, 10*time.Minute)

	st, err := Release(dir, model.LockEditor, "lead", "", base.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if st.AgentID != "lead" {
		t.Errorf("released state = %+v, want the holder", st)
	}
	got, err := ReadRaw(dir, model.LockEditor)
	if err != nil || got != nil {
		t.Fatalf("after release ReadRaw = %+v, %v, want no file", got, err)
	}
	// Releasing again: nobody holds it.
	if _, err := Release(dir, model.LockEditor, "lead", "", base); !errors.Is(err, ErrNotHolder) {
		t.Errorf("release of a free lock = %v, want ErrNotHolder", err)
	}
}

func TestReleaseByNonHolderLeavesTheFile(t *testing.T) {
	dir := t.TempDir()
	acquireAs(t, dir, model.LockEditor, "lead", base, 10*time.Minute)

	if _, err := Release(dir, model.LockEditor, "worker", "", base.Add(time.Second)); !errors.Is(err, ErrNotHolder) {
		t.Fatalf("release by a non-holder = %v, want ErrNotHolder", err)
	}
	got, err := ReadRaw(dir, model.LockEditor)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.AgentID != "lead" {
		t.Fatalf("a failed release must leave the file alone: %+v", got)
	}

	// An expired holder may still release its own lock.
	dir2 := t.TempDir()
	acquireAs(t, dir2, model.LockEditor, "lead", base, time.Minute)
	if _, err := Release(dir2, model.LockEditor, "lead", "", base.Add(2*time.Minute)); err != nil {
		t.Fatalf("releasing one's own expired lock: %v", err)
	}
	got2, err := ReadRaw(dir2, model.LockEditor)
	if err != nil || got2 != nil {
		t.Fatalf("the expired lock was not removed: %+v, %v", got2, err)
	}
}

func TestReadAndReadRaw(t *testing.T) {
	dir := t.TempDir()
	// Free: no file.
	st, err := Read(dir, model.LockEditor, base)
	if err != nil || st != nil {
		t.Fatalf("Read on a free lock = %+v, %v", st, err)
	}
	// Read creates nothing: the directory stays as it was.
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Errorf("Read created %d file(s) on a free lock", len(entries))
	}

	// Held.
	acquireAs(t, dir, model.LockEditor, "lead", base, 10*time.Minute)
	st, err = Read(dir, model.LockEditor, base.Add(5*time.Minute))
	if err != nil || st == nil || st.AgentID != "lead" {
		t.Fatalf("Read on a held lock = %+v, %v", st, err)
	}

	// Expired: Read says free, ReadRaw says it as it is.
	st, err = Read(dir, model.LockEditor, base.Add(20*time.Minute))
	if err != nil || st != nil {
		t.Fatalf("Read on an expired lock = %+v, %v, want nil", st, err)
	}
	raw, err := ReadRaw(dir, model.LockEditor)
	if err != nil || raw == nil || raw.AgentID != "lead" {
		t.Fatalf("ReadRaw on an expired lock = %+v, %v", raw, err)
	}
	if !raw.Expired(base.Add(20 * time.Minute)) {
		t.Error("ReadRaw returned a state that is not expired")
	}
}

func TestCorruptFileIsAnErrorEverywhere(t *testing.T) {
	for _, body := range []string{"{not json", "", `{"name":"bogus"}`, `{"name":"editor"}`, `[]`,
		// Valid JSON that is not a whole lock. Without its times or its
		// time-to-live a file would read as long expired, which is free.
		`{"name":"editor","agentId":"a"}`,
		`{"name":"editor","agentId":"a","since":"2026-12-21T17:00:00Z","ttlSeconds":600}`,
		`{"name":"editor","agentId":"a","heartbeat":"2026-12-21T17:00:00Z","ttlSeconds":600}`,
		`{"name":"editor","agentId":"a","since":"2026-12-21T17:00:00Z","heartbeat":"2026-12-21T17:00:00Z"}`,
		`{"name":"editor","agentId":"a","since":"2026-12-21T17:00:00Z","heartbeat":"2026-12-21T17:00:00Z","ttlSeconds":14401}`,
		// The other lock's content under this lock's name.
		`{"name":"commandlet","agentId":"a","since":"2026-12-21T17:00:00Z","heartbeat":"2026-12-21T17:00:00Z","ttlSeconds":600}`,
	} {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, model.LockEditor+".json"), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		file := filepath.Join(dir, model.LockEditor+".json")

		if _, err := Acquire(dir, Request{Name: model.LockEditor, AgentID: "a", TTL: time.Minute}, base); err == nil {
			t.Errorf("body %q: Acquire accepted a corrupt file", body)
		} else if !strings.Contains(err.Error(), file) {
			t.Errorf("body %q: Acquire error %q does not name %s", body, err, file)
		}
		if _, err := Beat(dir, model.LockEditor, "a", "", "", base); err == nil {
			t.Errorf("body %q: Beat accepted a corrupt file", body)
		} else if !strings.Contains(err.Error(), file) {
			t.Errorf("body %q: Beat error %q does not name %s", body, err, file)
		}
		if _, err := Release(dir, model.LockEditor, "a", "", base); err == nil {
			t.Errorf("body %q: Release accepted a corrupt file", body)
		} else if !strings.Contains(err.Error(), file) {
			t.Errorf("body %q: Release error %q does not name %s", body, err, file)
		}
		if _, err := Read(dir, model.LockEditor, base); err == nil {
			t.Errorf("body %q: Read accepted a corrupt file", body)
		} else if !strings.Contains(err.Error(), file) {
			t.Errorf("body %q: Read error %q does not name %s", body, err, file)
		}
		if _, err := ReadRaw(dir, model.LockEditor); err == nil {
			t.Errorf("body %q: ReadRaw accepted a corrupt file", body)
		} else if !strings.Contains(err.Error(), file) {
			t.Errorf("body %q: ReadRaw error %q does not name %s", body, err, file)
		}
	}
}

func TestTTLlimits(t *testing.T) {
	dir := t.TempDir()
	for _, ttl := range []time.Duration{0, -time.Second, 29 * time.Second, 4*time.Hour + time.Second, 24 * time.Hour} {
		_, err := Acquire(dir, Request{Name: model.LockEditor, AgentID: "a", TTL: ttl}, base)
		if err == nil {
			t.Errorf("TTL %s on a fresh acquire must be an error", ttl)
		}
	}
	// The bounds themselves are fine.
	for _, ttl := range []time.Duration{MinTTL, MaxTTL} {
		if _, err := Acquire(dir, Request{Name: model.LockEditor, AgentID: "a", TTL: ttl}, base); err != nil {
			t.Errorf("TTL %s must be accepted: %v", ttl, err)
		}
		acquireAs(t, dir, model.LockEditor, "a", base, time.Minute)
		// A renewal with an out-of-range TTL is an error too; with zero it
		// keeps the old one (covered in TestAcquireRenewal).
		if _, err := Acquire(dir, Request{Name: model.LockEditor, AgentID: "a", TTL: time.Second}, base); err == nil {
			t.Error("a renewal with TTL below the minimum must be an error")
		}
	}
}

func TestValidationOfNameAndAgent(t *testing.T) {
	dir := t.TempDir()
	if _, err := Acquire(dir, Request{Name: "bogus", AgentID: "a", TTL: time.Minute}, base); err == nil {
		t.Error("an unknown lock name must be an error")
	}
	if _, err := Acquire(dir, Request{Name: model.LockEditor, TTL: time.Minute}, base); err == nil {
		t.Error("an empty agent id must be an error")
	}
	if _, err := Beat(dir, "bogus", "a", "", "", base); err == nil {
		t.Error("Beat with an unknown lock name must be an error")
	}
	if _, err := Beat(dir, model.LockEditor, "", "", "", base); err == nil {
		t.Error("Beat with an empty agent id must be an error")
	}
	if _, err := Release(dir, "bogus", "a", "", base); err == nil {
		t.Error("Release with an unknown lock name must be an error")
	}
	if _, err := Release(dir, model.LockEditor, "", "", base); err == nil {
		t.Error("Release with an empty agent id must be an error")
	}
	if _, err := Read(dir, "bogus", base); err == nil {
		t.Error("Read with an unknown lock name must be an error")
	}
	if _, err := ReadRaw(dir, "bogus"); err == nil {
		t.Error("ReadRaw with an unknown lock name must be an error")
	}
}

func TestTheTwoLocksAreIndependent(t *testing.T) {
	dir := t.TempDir()
	acquireAs(t, dir, model.LockEditor, "lead", base, 10*time.Minute)
	acquireAs(t, dir, model.LockCommandlet, "worker", base, 45*time.Minute)

	ed, err := Read(dir, model.LockEditor, base)
	if err != nil || ed == nil || ed.AgentID != "lead" {
		t.Fatalf("editor lock = %+v, %v", ed, err)
	}
	cl, err := Read(dir, model.LockCommandlet, base)
	if err != nil || cl == nil || cl.AgentID != "worker" {
		t.Fatalf("commandlet lock = %+v, %v", cl, err)
	}

	// Releasing one leaves the other alone, also for a different holder.
	if _, err := Release(dir, model.LockEditor, "lead", "", base); err != nil {
		t.Fatal(err)
	}
	ed2, err := Read(dir, model.LockEditor, base)
	if err != nil || ed2 != nil {
		t.Fatalf("the editor lock must be free after its release: %+v, %v", ed2, err)
	}
	cl2, err := Read(dir, model.LockCommandlet, base)
	if err != nil || cl2 == nil || cl2.AgentID != "worker" {
		t.Fatalf("releasing the editor lock changed the commandlet lock: %+v, %v", cl2, err)
	}
	// And the commandlet holder cannot release the editor lock.
	if _, err := Release(dir, model.LockEditor, "worker", "", base); !errors.Is(err, ErrNotHolder) {
		t.Errorf("releasing another's editor lock = %v, want ErrNotHolder", err)
	}
}

func TestAcquireCreatesTheDirectory(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "locks") // does not exist yet
	acquireAs(t, dir, model.LockEditor, "lead", base, time.Minute)
	if _, err := os.Stat(dir); err != nil {
		t.Fatalf("Acquire did not create the directory: %v", err)
	}
	// The lock file is the documented name.
	if _, err := os.Stat(filepath.Join(dir, "editor.json")); err != nil {
		t.Errorf("editor.json is missing: %v", err)
	}
}

// Two runs that share an agent id are told apart by their tokens: the one
// whose lock expired can neither beat nor release the one that took over.
func TestTokenTellsTwoRunsApart(t *testing.T) {
	dir := t.TempDir()
	req := Request{Name: model.LockCommandlet, AgentID: "lead", TTL: time.Minute, Token: "run-a"}
	if _, err := Acquire(dir, req, base); err != nil {
		t.Fatal(err)
	}
	if _, err := Beat(dir, model.LockCommandlet, "lead", "run-a", "", base.Add(30*time.Second)); err != nil {
		t.Fatalf("the run's own beat: %v", err)
	}
	later := base.Add(5 * time.Minute)
	req.Token = "run-b"
	if _, err := Acquire(dir, req, later); err != nil {
		t.Fatal(err)
	}
	if _, err := Beat(dir, model.LockCommandlet, "lead", "run-a", "", later); !errors.Is(err, ErrNotHolder) {
		t.Errorf("run a beat run b's lock: %v", err)
	}
	if _, err := Release(dir, model.LockCommandlet, "lead", "run-a", later); !errors.Is(err, ErrNotHolder) {
		t.Errorf("run a released run b's lock: %v", err)
	}
	req.Token = "run-c"
	if _, err := Acquire(dir, req, later); !errors.Is(err, ErrHeld) {
		t.Errorf("run c renewed run b's lock: %v", err)
	}
	// Without a token the agent id is enough, as it always was.
	if _, err := Release(dir, model.LockCommandlet, "lead", "", later); err != nil {
		t.Errorf("a release without a token: %v", err)
	}
}

// The folder does not depend on the checkout or the working directory.
func TestDefaultDir(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv(DirEnv, "")
	want := filepath.Join(home, ".orca-mission-control", "locks")
	if dir, err := DefaultDir(); err != nil || dir != want {
		t.Errorf("DefaultDir = %q, %v, want %q", dir, err, want)
	}
	other := t.TempDir()
	t.Setenv(DirEnv, other)
	if dir, err := DefaultDir(); err != nil || dir != other {
		t.Errorf("with %s: %q, %v, want %q", DirEnv, dir, err, other)
	}
	t.Setenv(DirEnv, "locks")
	if dir, err := DefaultDir(); err == nil {
		t.Errorf("a relative %s was accepted: %q", DirEnv, dir)
	}
}

func TestStateJSONShape(t *testing.T) {
	dir := t.TempDir()
	res, err := Acquire(dir, Request{
		Name: model.LockEditor, AgentID: "lead", Item: "ITEM-7", Text: "building the level", TTL: 600 * time.Second,
	}, base)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(filepath.Join(dir, "editor.json"))
	if err != nil {
		t.Fatal(err)
	}
	var raw map[string]any
	if err := json.Unmarshal(data, &raw); err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"name", "agentId", "item", "since", "heartbeat", "ttlSeconds", "text"} {
		if _, ok := raw[key]; !ok {
			t.Errorf("the lock file has no %q key: %s", key, data)
		}
	}
	if raw["name"] != model.LockEditor || raw["agentId"] != "lead" {
		t.Errorf("lock file = %s", data)
	}
	// Since and heartbeat are RFC 3339 in UTC.
	if raw["since"] != "2026-12-21T17:00:00Z" {
		t.Errorf("since = %v, want 2026-12-21T17:00:00Z", raw["since"])
	}
	if res.State.TTLSeconds != 600 {
		t.Errorf("TTLSeconds = %d", res.State.TTLSeconds)
	}
}

// TestConcurrentAcquireOneWinner runs 50 goroutines against one free lock
// at the same instant: exactly one may win, the rest must be told ErrHeld.
// Run under -race.
func TestConcurrentAcquireOneWinner(t *testing.T) {
	dir := t.TempDir()
	const n = 50
	var (
		wg      sync.WaitGroup
		mu      sync.Mutex
		winners []string
		start   = make(chan struct{})
		errs    = make([]error, n)
	)
	for i := 0; i < n; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			<-start
			_, err := Acquire(dir, Request{
				Name: model.LockEditor, AgentID: fmt.Sprintf("a%02d", i), TTL: 10 * time.Minute,
			}, base)
			mu.Lock()
			if err == nil {
				winners = append(winners, fmt.Sprintf("a%02d", i))
			}
			errs[i] = err
			mu.Unlock()
		}(i)
	}
	close(start)
	wg.Wait()

	if len(winners) != 1 {
		t.Fatalf("%d goroutines won the free lock, want exactly 1: %v", len(winners), winners)
	}
	for i, err := range errs {
		if err == nil {
			continue
		}
		if !errors.Is(err, ErrHeld) {
			t.Errorf("goroutine %d: err = %v, want ErrHeld", i, err)
		}
	}
	// The file names the one winner.
	got, err := ReadRaw(dir, model.LockEditor)
	if err != nil {
		t.Fatal(err)
	}
	if got == nil || got.AgentID != winners[0] {
		t.Fatalf("the lock file holds %+v, want %s", got, winners[0])
	}
}

// NoRenew refuses a renewal even for the holder's own agent id: two
// separate runs that share an agent id must not take each other's lock.
func TestAcquireNoRenew(t *testing.T) {
	dir := t.TempDir()
	acquireAs(t, dir, model.LockEditor, "lead", base, 10*time.Minute)

	// The same agent asking again with NoRenew is refused like anyone else.
	_, err := Acquire(dir, Request{Name: model.LockEditor, AgentID: "lead", TTL: 10 * time.Minute, NoRenew: true}, base.Add(time.Minute))
	if !errors.Is(err, ErrHeld) {
		t.Fatalf("the same agent with NoRenew on a held lock = %v, want ErrHeld", err)
	}
	var held *HeldError
	if !errors.As(err, &held) || held.State.AgentID != "lead" {
		t.Fatalf("err = %v, want a *HeldError naming lead", err)
	}
	// The holder is untouched: the refusal did not renew it.
	got, _ := ReadRaw(dir, model.LockEditor)
	if got == nil || got.AgentID != "lead" || !got.Heartbeat.Equal(base) {
		t.Fatalf("the refused acquire changed the lock: %+v", got)
	}

	// Without NoRenew the same call renews, as before.
	res, err := Acquire(dir, Request{Name: model.LockEditor, AgentID: "lead", TTL: 10 * time.Minute}, base.Add(time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	if !res.Renewed {
		t.Errorf("without NoRenew the same call must renew: %+v", res)
	}

	// An expired lock is taken afresh even with NoRenew: the holder is
	// gone, the lock is free, and the take-over is reported.
	dir2 := t.TempDir()
	acquireAs(t, dir2, model.LockEditor, "lead", base, time.Minute)
	res2, err := Acquire(dir2, Request{Name: model.LockEditor, AgentID: "lead", TTL: 10 * time.Minute, NoRenew: true}, base.Add(2*time.Minute))
	if err != nil {
		t.Fatalf("NoRenew on an expired lock: %v", err)
	}
	if res2.Renewed {
		t.Error("NoRenew on an expired lock must not be a renewal")
	}
	if res2.TookOver == nil || res2.TookOver.AgentID != "lead" {
		t.Errorf("NoRenew on an expired lock must take over and report the old holder: %+v", res2.TookOver)
	}
	if !res2.State.Heartbeat.Equal(base.Add(2 * time.Minute)) {
		t.Errorf("the take-over state = %+v", res2.State)
	}
}

// A refused request leaves nothing behind: a zero TTL on a
// free lock is refused before the directory and the guard file are created,
// and a refused take-over leaves the expired file as it was.
func TestRefusedAcquireLeavesNothingBehind(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "locks") // does not exist yet
	if _, err := Acquire(dir, Request{Name: model.LockEditor, AgentID: "a", TTL: 0}, base); err == nil {
		t.Fatal("a zero TTL on a free lock must be refused")
	}
	if _, err := os.Stat(dir); err == nil {
		entries, _ := os.ReadDir(dir)
		names := make([]string, 0, len(entries))
		for _, e := range entries {
			names = append(names, e.Name())
		}
		t.Errorf("the refused acquire created the directory with %v, want nothing", names)
	}

	// A zero TTL take-over is refused the same way, and the expired file
	// is left exactly as it was.
	dir2 := t.TempDir()
	acquireAs(t, dir2, model.LockEditor, "a", base, time.Minute)
	before, _ := ReadRaw(dir2, model.LockEditor)
	if _, err := Acquire(dir2, Request{Name: model.LockEditor, AgentID: "b", TTL: 0}, base.Add(2*time.Minute)); err == nil {
		t.Fatal("a zero TTL take-over must be refused")
	}
	after, _ := ReadRaw(dir2, model.LockEditor)
	if !reflect.DeepEqual(before, after) {
		t.Errorf("the refused take-over changed the lock: %+v -> %+v", before, after)
	}
}

// The lock file carries the mode the rest of the data directory uses
// : CreateTemp makes 0600 files, and the guard file and the
// event log are 0644, so the temp file is chmod-ed before the rename.
func TestLockFileMode(t *testing.T) {
	dir := t.TempDir()
	acquireAs(t, dir, model.LockEditor, "lead", base, 10*time.Minute)
	info, err := os.Stat(filepath.Join(dir, model.LockEditor+".json"))
	if err != nil {
		t.Fatal(err)
	}
	if mode := info.Mode().Perm(); mode != 0o644 {
		t.Errorf("the lock file mode = %o, want 0644 like the guard file", mode)
	}
}
