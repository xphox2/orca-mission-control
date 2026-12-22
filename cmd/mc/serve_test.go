package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/xphox2/orca-mission-control/internal/collect"
	"github.com/xphox2/orca-mission-control/internal/editorlock"
	"github.com/xphox2/orca-mission-control/internal/eventlog"
	"github.com/xphox2/orca-mission-control/internal/hub"
	"github.com/xphox2/orca-mission-control/internal/model"
	"github.com/xphox2/orca-mission-control/internal/store"
)

// writeRepo makes a checkout the commands can find: the search upward looks
// for tracking/tracker.json.
func writeRepo(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	tracking := filepath.Join(dir, "tracking")
	if err := os.MkdirAll(tracking, 0o755); err != nil {
		t.Fatal(err)
	}
	tracker := `{"version":1,"items":[{"id":"P0","title":"Phase zero"},{"id":"P0.1","title":"Leaf","status":"todo"}]}`
	if err := os.WriteFile(filepath.Join(tracking, "tracker.json"), []byte(tracker), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv(editorlock.DirEnv, locksDir(dir))
	return dir
}

// captureStderr runs fn with os.Stderr replaced by a pipe and returns what
// was written to it.
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	old := os.Stderr
	os.Stderr = w
	done := make(chan string, 1)
	go func() {
		buf := make([]byte, 0, 4096)
		tmp := make([]byte, 1024)
		for {
			n, err := r.Read(tmp)
			if n > 0 {
				buf = append(buf, tmp[:n]...)
			}
			if err != nil {
				break
			}
		}
		done <- string(buf)
	}()
	fn()
	w.Close()
	os.Stderr = old
	return <-done
}

// mc event must write into the log of the checkout it was told about, and
// it must say where that log is: a worker in a worktree would otherwise
// write into a log nobody reads.
func TestRunEventWritesToTheCheckoutItWasToldAbout(t *testing.T) {
	repo := writeRepo(t)
	work := t.TempDir()

	t.Chdir(work)
	var err error
	out := captureStderr(t, func() {
		err = runEvent([]string{"--repo", repo, "--type", "note", "--text", "hello"})
	})
	if err != nil {
		t.Fatalf("runEvent: %v", err)
	}

	want := filepath.Join(repo, "mission-control", "data", "events.jsonl")
	if !strings.Contains(out, want) {
		t.Errorf("the resolved path is not on stderr: %q, want it to name %s", out, want)
	}
	events, _, _, err := eventlog.ReadFrom(want, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Text != "hello" {
		t.Fatalf("the event log holds %+v, want one note", events)
	}
	// Nothing was written next to the working directory.
	if _, err := os.Stat(filepath.Join(work, "mission-control")); err == nil {
		t.Error("runEvent wrote into the working directory instead of the checkout")
	}
}

// MC_REPO points the command at the checkout when no flag does.
func TestRunEventUsesTheRepoFromTheEnvironment(t *testing.T) {
	repo := writeRepo(t)
	t.Setenv("MC_REPO", repo)
	t.Chdir(t.TempDir())

	if err := runEvent([]string{"--type", "note", "--text", "from the environment"}); err != nil {
		t.Fatalf("runEvent: %v", err)
	}
	want := filepath.Join(repo, "mission-control", "data", "events.jsonl")
	events, _, _, err := eventlog.ReadFrom(want, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(events) != 1 || events[0].Text != "from the environment" {
		t.Fatalf("the event log holds %+v, want one note", events)
	}
}

// An agent reference without an id would be dropped on the way in: the
// caller must be told instead of believing it reported.
func TestRunEventNeedsAnAgentID(t *testing.T) {
	repo := writeRepo(t)
	t.Chdir(t.TempDir())
	cases := [][]string{
		{"--type", "note", "--role", "eng-tools"},
		{"--type", "note", "--model", "coder"},
		{"--type", "note", "--item", "P0.1"},
		{"--type", "note", "--title", "something"},
	}
	for _, args := range cases {
		args := append(args, "--repo", repo)
		err := runEvent(args)
		if err == nil {
			t.Errorf("%v: an agent flag without --agent must be an error", args)
			continue
		}
		if !strings.Contains(err.Error(), "--agent") {
			t.Errorf("%v: err = %v, want it to name --agent", args, err)
		}
	}
	// With an agent id it works.
	if err := runEvent([]string{"--type", "note", "--agent", "w1", "--role", "eng-tools", "--repo", repo}); err != nil {
		t.Errorf("runEvent with an agent id: %v", err)
	}
}

// An unknown type is an error and nothing is written.
func TestRunEventRejectsAnUnknownType(t *testing.T) {
	repo := writeRepo(t)
	t.Chdir(t.TempDir())
	err := runEvent([]string{"--type", "bogus", "--repo", repo})
	if err == nil {
		t.Fatal("an unknown type must be an error")
	}
	want := filepath.Join(repo, "mission-control", "data", "events.jsonl")
	if _, err := os.Stat(want); err == nil {
		t.Error("a rejected event must not be written")
	}
}

// The checkout is the flag, else the environment, else the search upward.
func TestResolveRepo(t *testing.T) {
	repo := writeRepo(t)
	nested := filepath.Join(repo, "a", "b")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(nested)

	found, err := resolveRepo("")
	if err != nil {
		t.Fatalf("resolveRepo: %v", err)
	}
	if found != repo {
		t.Errorf("resolveRepo = %q, want %q", found, repo)
	}

	t.Setenv("MC_REPO", "/somewhere/else")
	found, err = resolveRepo("")
	if err != nil {
		t.Fatalf("resolveRepo: %v", err)
	}
	if found != "/somewhere/else" {
		t.Errorf("resolveRepo = %q, want the MC_REPO value", found)
	}

	found, err = resolveRepo(repo)
	if err != nil {
		t.Fatalf("resolveRepo: %v", err)
	}
	if found != repo {
		t.Errorf("resolveRepo = %q, want the flag value %q", found, repo)
	}
}

// findRepo walks up to the checkout that holds tracking/tracker.json.
func TestFindRepoWalksUp(t *testing.T) {
	repo := writeRepo(t)
	nested := filepath.Join(repo, "x", "y", "z")
	if err := os.MkdirAll(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	t.Chdir(nested)
	found, err := findRepo()
	if err != nil {
		t.Fatalf("findRepo: %v", err)
	}
	if found != repo {
		t.Errorf("findRepo = %q, want %q", found, repo)
	}
}

// The server must warn when it listens on something else than the loopback
// interface: the plan and the event feed would be reachable from the
// network.
func TestLoopbackAddr(t *testing.T) {
	for _, addr := range []string{"127.0.0.1:7777", "127.0.0.5:7777", "localhost:7777", "[::1]:7777"} {
		if !loopbackAddr(addr) {
			t.Errorf("loopbackAddr(%q) = false, want true", addr)
		}
	}
	for _, addr := range []string{"0.0.0.0:7777", "203.0.113.10:7777", ":7777", "example.com:7777"} {
		if loopbackAddr(addr) {
			t.Errorf("loopbackAddr(%q) = true, want false", addr)
		}
	}
}

// The broker turns many changes into few publishes.
func TestBrokerCoalescesPublishes(t *testing.T) {
	h := hub.New()
	b := &broker{st: store.New(nil), h: h, wake: make(chan struct{}, 1)}

	// Fifty requests while the broker is not running collapse into one wake.
	for i := 0; i < 50; i++ {
		b.request()
	}
	if len(b.wake) != 1 {
		t.Errorf("the wake channel holds %d entries, want 1", len(b.wake))
	}

	// With a client connected, a burst of requests produces far fewer frames
	// than requests.
	srv := newTestServer(t, h)
	defer srv.Close()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go b.run(ctx)

	frames := countFrames(t, srv.URL, 300*time.Millisecond)
	for i := 0; i < 50; i++ {
		b.request()
	}
	got := countFrames(t, srv.URL, 600*time.Millisecond)
	if got > 5 {
		t.Errorf("50 requests produced %d frames, want them coalesced", got)
	}
	if frames == 0 {
		t.Error("the client received no frame at all")
	}
}

// A collector that panics is logged and retried; it never stops the server.
func TestRunCollectorSurvivesAPanic(t *testing.T) {
	st := store.New(nil)
	b := &broker{st: st, h: hub.New(), wake: make(chan struct{}, 1)}
	c := &panicCollector{}

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	go runCollector(ctx, c, st, b)

	deadline := time.Now().Add(400 * time.Millisecond)
	for time.Now().Before(deadline) {
		if st.Snapshot(time.Now().UTC()).Sources != nil {
			for _, s := range st.Snapshot(time.Now().UTC()).Sources {
				if s.Name == "panicky" && !s.LastOK.IsZero() {
					return // the collector ran again after the panic
				}
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("the collector did not recover from its panic")
}

// panicCollector panics on its first run and works afterwards.
type panicCollector struct{ calls int }

func (c *panicCollector) Name() string            { return "panicky" }
func (c *panicCollector) Interval() time.Duration { return 20 * time.Millisecond }
func (c *panicCollector) Collect(ctx context.Context) (model.Patch, error) {
	c.calls++
	if c.calls == 1 {
		panic("the collector exploded")
	}
	return model.Patch{Source: c.Name()}, nil
}

// freePort returns a port nothing is listening on.
func freePort(t *testing.T) int {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return l.Addr().(*net.TCPAddr).Port
}

// The server must stop promptly and cleanly on SIGTERM, also with a browser
// connected: an open SSE stream never becomes idle, so a shutdown that only
// waits for idle connections would hang until the timeout and then report a
// failure.
func TestServeStopsCleanlyWithAClientConnected(t *testing.T) {
	if testing.Short() {
		t.Skip("the shutdown test starts a server")
	}
	bin := buildMC(t)
	repo := writeRepo(t)
	events := filepath.Join(t.TempDir(), "events.jsonl")
	port := freePort(t)
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	// A lock an older mc took in this checkout: the server says so once.
	oldLocks := filepath.Join(repo, "mission-control", "data", "locks")
	if _, err := editorlock.Acquire(oldLocks, editorlock.Request{Name: model.LockEditor, AgentID: "old-1", TTL: time.Hour}, time.Now()); err != nil {
		t.Fatal(err)
	}

	// main turns a usage error into exit code 2; the binary is at hand here.
	var exit *exec.ExitError
	if err := exec.Command(bin, "event", "--type", "note", "stray", "--repo", repo).Run(); !errors.As(err, &exit) || exit.ExitCode() != 2 {
		t.Errorf("mc event with a stray word: %v, want exit 2", err)
	}

	cmd := exec.Command(bin, "serve", "--addr", addr, "--repo", repo, "--events", events)
	cmd.Dir = t.TempDir()
	var out strings.Builder
	cmd.Stdout = &out
	cmd.Stderr = &out
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
	}()

	// Wait for the server to answer.
	waitForHealth(t, addr, 10*time.Second)

	// A browser connects and stays connected.
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+addr+"/api/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("the stream did not open: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("the stream answered %s", resp.Status)
	}

	// Now the server is asked to stop.
	if err := cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatalf("sending SIGTERM: %v", err)
	}

	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("the server exited with %v, want a clean exit\n%s", err, out.String())
		}
	case <-time.After(8 * time.Second):
		t.Fatalf("the server did not stop within 8s\n%s", out.String())
	}
	if strings.Contains(out.String(), "context deadline exceeded") {
		t.Errorf("the shutdown reported a timeout:\n%s", out.String())
	}
	if strings.Count(out.String(), "the old folder "+oldLocks+" still has: editor (HELD by old-1 until ") != 1 {
		t.Errorf("the server must warn once about the old lock:\n%s", out.String())
	}
}

// With /api/stream open, a new event arrives as a
// "state" event within 3 s. This is the whole live path: a line in the log,
// the events collector, the store, the broker and the hub.
func TestNewEventReachesAnOpenStream(t *testing.T) {
	logPath := filepath.Join(t.TempDir(), "events.jsonl")
	cfg := collect.Config{RepoDir: t.TempDir(), EventsLog: logPath}

	st := store.New(nil)
	h := hub.New()
	b := &broker{st: st, h: h, wake: make(chan struct{}, 1)}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	go b.run(ctx)
	go runCollector(ctx, collect.NewEvents(cfg), st, b)

	srv := newTestServer(t, h)
	defer srv.Close()

	// A browser is watching.
	streamCtx, streamCancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer streamCancel()
	req, err := http.NewRequestWithContext(streamCtx, http.MethodGet, srv.URL+"/api/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("the stream did not open: %v", err)
	}
	defer resp.Body.Close()

	// An event is written to the log.
	if _, err := eventlog.Append(logPath, model.Event{Type: model.EvNote, Text: "the batch started"}); err != nil {
		t.Fatal(err)
	}

	// The frame must arrive within 3 s.
	deadline := time.Now().Add(3 * time.Second)
	body := make([]byte, 4096)
	var seen string
	for time.Now().Before(deadline) {
		n, err := resp.Body.Read(body)
		if n > 0 {
			seen += string(body[:n])
			if strings.Contains(seen, "the batch started") {
				return
			}
		}
		if err != nil {
			break
		}
	}
	t.Fatalf("the event did not reach the stream within 3s; got %q", seen)
}

// buildMC builds the mc binary in a temp directory.
func buildMC(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "mc")
	cmd := exec.Command("go", "build", "-o", bin, ".")
	cmd.Dir = "."
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("building mc: %v\n%s", err, out)
	}
	return bin
}

// waitForHealth waits until the server answers /api/health.
func waitForHealth(t *testing.T, addr string, within time.Duration) {
	t.Helper()
	deadline := time.Now().Add(within)
	for time.Now().Before(deadline) {
		resp, err := http.Get("http://" + addr + "/api/health")
		if err == nil {
			resp.Body.Close()
			if resp.StatusCode == http.StatusOK {
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("the server did not answer on %s within %s", addr, within)
}

// Without a status command the server has no compute source at all, so nothing
// can go stale. With one it shows the mode and the model that the command
// prints, and says at the start which command that is; --no-compute leaves the
// command alone, and so does "enabled": false.
func TestServeComputeStatus(t *testing.T) {
	if testing.Short() {
		t.Skip("this test starts servers")
	}
	bin := buildMC(t)
	status := filepath.Join(t.TempDir(), "rack-status")
	if err := os.WriteFile(status, []byte("#!/bin/sh\necho 'mode: day'\necho 'model: coder-32b'\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tt := range []struct {
		name, config string
		args         []string
		wantStatus   string
		want         model.ComputeView
	}{
		{"no command", `{}`, nil, model.ComputeStatusNone, model.ComputeView{}},
		{"a command", fmt.Sprintf(`{"compute": {"command": %q, "slots": 3}}`, status), nil,
			model.ComputeStatusOn, model.ComputeView{Mode: "day", Model: "coder-32b", SlotsTotal: 3}},
		{"switched off", fmt.Sprintf(`{"compute": {"command": %q}}`, status), []string{"--no-compute"},
			model.ComputeStatusOff, model.ComputeView{}},
		{"not enabled", fmt.Sprintf(`{"compute": {"enabled": false, "command": %q}}`, status), nil,
			model.ComputeStatusOff, model.ComputeView{}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			repo := writeRepo(t)
			if err := os.WriteFile(filepath.Join(repo, ".mission-control.json"), []byte(tt.config), 0o644); err != nil {
				t.Fatal(err)
			}
			addr := fmt.Sprintf("127.0.0.1:%d", freePort(t))
			cmd := exec.Command(bin, append([]string{"serve", "--addr", addr, "--repo", repo}, tt.args...)...)
			var out strings.Builder
			cmd.Stderr = &out
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer func() {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			}()
			waitForHealth(t, addr, 10*time.Second)

			var snap model.Snapshot
			for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(50 * time.Millisecond) {
				resp, err := http.Get("http://" + addr + "/api/state")
				if err != nil {
					t.Fatal(err)
				}
				snap = model.Snapshot{}
				err = json.NewDecoder(resp.Body).Decode(&snap)
				resp.Body.Close()
				if err != nil {
					t.Fatal(err)
				}
				// The other sources have reported, so this one would have too.
				if (len(snap.Sources) >= 3 && snap.Compute == tt.want) || time.Now().After(deadline) {
					break
				}
			}
			if snap.Compute != tt.want || snap.Project.ComputeStatus != tt.wantStatus {
				t.Errorf("compute = %+v, status %q; want %+v, %q", snap.Compute, snap.Project.ComputeStatus, tt.want, tt.wantStatus)
			}
			listed := false
			for _, src := range snap.Sources {
				listed = listed || src.Name == "compute"
			}
			if want := tt.wantStatus == model.ComputeStatusOn; listed != want {
				t.Errorf("a compute source is listed: %t, want %t", listed, want)
			}
			for _, a := range snap.Attention {
				if strings.Contains(a.Text, "compute") {
					t.Errorf("attention: %+v", a)
				}
			}
			_ = cmd.Process.Kill()
			_ = cmd.Wait() // out is complete after this
			wantLines := 0
			if tt.wantStatus == model.ComputeStatusOn {
				wantLines = 1
			}
			line := fmt.Sprintf("running the compute status command %q every 3m0s, as %s says", status, filepath.Join(repo, ".mission-control.json"))
			if strings.Count(out.String(), line) != wantLines || strings.Count(out.String(), "status command") != wantLines {
				t.Errorf("the server must name the command it runs %d times, as in %q:\n%s", wantLines, line, out.String())
			}
		})
	}
}

// newTestServer serves the hub over SSE.
func newTestServer(t *testing.T, h *hub.Hub) *httptest.Server {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/api/stream", h.ServeHTTP)
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return srv
}

// countFrames counts the SSE frames a client receives in a while.
func countFrames(t *testing.T, base string, within time.Duration) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), within)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/api/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0
	}
	defer resp.Body.Close()
	frames := 0
	buf := make([]byte, 4096)
	for {
		n, err := resp.Body.Read(buf)
		if n > 0 {
			frames += strings.Count(string(buf[:n]), "event: state")
		}
		if err != nil {
			return frames
		}
	}
}
