package scripts_test

import (
	"bytes"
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
	"testing"
	"time"
)

// stuckSnapshot mirrors the JSON fields of GET /api/state that scripts/mc-stuck.sh reads.
type stuckSnapshot struct {
	GeneratedAt time.Time        `json:"generatedAt"`
	Agents      []stuckAgent     `json:"agents"`
	Attention   []stuckAttention `json:"attention"`
	Sources     []stuckSource    `json:"sources"`
}

type stuckSource struct {
	Name string `json:"name"`
	Note string `json:"note,omitempty"`
}

type stuckAgent struct {
	ID          string    `json:"id"`
	Role        string    `json:"role"`
	Model       string    `json:"model"`
	ActualModel string    `json:"actualModel,omitempty"`
	Title       string    `json:"title"`
	State       string    `json:"state"`
	Updated     time.Time `json:"updated"`
	Stuck       bool      `json:"stuck,omitempty"`
	StuckReason string    `json:"stuckReason,omitempty"`
}

type stuckAttention struct {
	Level string    `json:"level"`
	Kind  string    `json:"kind"`
	Text  string    `json:"text"`
	Ref   string    `json:"ref,omitempty"`
	Since time.Time `json:"since"`
}

// stuckResult holds separated stdout, stderr and exit code from scripts/mc-stuck.sh.
type stuckResult struct {
	stdout string
	stderr string
	code   int
}

// stuckRun invokes scripts/mc-stuck.sh with the given environment overrides.
func stuckRun(t *testing.T, env ...string) stuckResult {
	t.Helper()
	for _, tool := range []string{"bash", "curl", "python3"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not installed: mc-stuck.sh is not checked here", tool)
		}
	}
	script, err := filepath.Abs("mc-stuck.sh")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(script)
	cmd.Dir = t.TempDir()
	cmd.Env = append(os.Environ(), env...)
	var outBuf, errBuf bytes.Buffer
	cmd.Stdout = &outBuf
	cmd.Stderr = &errBuf
	err = cmd.Run()
	res := stuckResult{stdout: outBuf.String(), stderr: errBuf.String()}
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			res.code = exit.ExitCode()
		} else {
			t.Fatalf("running mc-stuck.sh: %v\nstderr: %s", err, res.stderr)
		}
	}
	return res
}

// stuckServe starts a fake dashboard serving snap at /api/state and returns
// its host:port address.
func stuckServe(t *testing.T, snap stuckSnapshot) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/state" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(snap)
	}))
	t.Cleanup(srv.Close)
	return strings.TrimPrefix(srv.URL, "http://")
}

// stuckUnusedAddr finds a loopback host:port that nothing is listening on.
func stuckUnusedAddr(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}

func TestStuckScriptExitZeroWhenNone(t *testing.T) {
	now := time.Date(2026, 12, 21, 18, 0, 0, 0, time.UTC)
	addr := stuckServe(t, stuckSnapshot{
		GeneratedAt: now,
		Agents: []stuckAgent{
			{ID: "w1", Role: "eng-tools", Model: "local/coder-32b", State: "working", Updated: now.Add(-2 * time.Minute), Title: "Active job"},
		},
	})

	res := stuckRun(t, "MC_ADDR="+addr, "MC_DATA="+t.TempDir())
	if res.code != 0 {
		t.Fatalf("exit code = %d, want 0 (stdout=%q stderr=%q)", res.code, res.stdout, res.stderr)
	}
	if res.stdout != "" {
		t.Fatalf("stdout = %q, want empty when nobody is stuck", res.stdout)
	}
}

func TestStuckScriptExitOneWithStuckAgents(t *testing.T) {
	now := time.Date(2026, 12, 21, 18, 0, 0, 0, time.UTC)
	addr := stuckServe(t, stuckSnapshot{
		GeneratedAt: now,
		Agents: []stuckAgent{
			{ID: "ok-1", Role: "eng-tools", Model: "local/coder-32b", State: "working", Updated: now.Add(-time.Minute), Title: "Healthy worker"},
			{ID: "stk-1", Role: "eng-ui", Model: "local/coder-32b", ActualModel: "claude/claude-opus-5-6", State: "blocked", Updated: now.Add(-15 * time.Minute), Title: "Settings page", Stuck: true, StuckReason: "blocked"},
			{ID: "stk-2", Role: "qa-lead", Model: "minimax/m3", State: "working", Updated: now.Add(-22 * time.Minute), Title: "Stalled review", Stuck: true, StuckReason: "silent for 22m"},
		},
		Attention: []stuckAttention{
			{Level: "warn", Kind: "agent", Ref: "stk-1", Text: "agent stk-1 blocked: Settings page", Since: now.Add(-15 * time.Minute)},
			{Level: "warn", Kind: "agent", Ref: "stk-2", Text: "agent stk-2 silent for 22m: Stalled review", Since: now.Add(-22 * time.Minute)},
		},
	})

	res := stuckRun(t, "MC_ADDR="+addr, "MC_DATA="+t.TempDir())
	if res.code != 1 {
		t.Fatalf("exit code = %d, want 1 (stdout=%q stderr=%q)", res.code, res.stdout, res.stderr)
	}
	lines := strings.Split(strings.TrimSpace(res.stdout), "\n")
	if len(lines) != 2 {
		t.Fatalf("got %d lines (%q), want 2", len(lines), res.stdout)
	}
	// Longest stuck first: stk-2 (22m), then stk-1 (15m).
	want0 := "stk-2\tqa-lead\tminimax/m3\t22m\tsilent for 22m\tStalled review"
	want1 := "stk-1\teng-ui\tclaude/claude-opus-5-6\t15m\tblocked\tSettings page"
	if lines[0] != want0 {
		t.Errorf("line[0] = %q, want %q", lines[0], want0)
	}
	if lines[1] != want1 {
		t.Errorf("line[1] = %q, want %q", lines[1], want1)
	}
	if strings.Contains(res.stdout, "ok-1") {
		t.Errorf("healthy agent ok-1 leaked into output: %q", res.stdout)
	}
}

func TestStuckScriptExitTwoWhenUnreachable(t *testing.T) {
	addr := stuckUnusedAddr(t)
	res := stuckRun(t, "MC_ADDR="+addr, "MC_DATA="+t.TempDir())
	if res.code != 2 {
		t.Fatalf("exit code = %d, want 2 (stdout=%q stderr=%q)", res.code, res.stdout, res.stderr)
	}
	if res.stdout != "" {
		t.Fatalf("stdout = %q, want empty on unreachable dashboard", res.stdout)
	}
}

func TestStuckScriptReadsListenAddrFile(t *testing.T) {
	now := time.Date(2026, 12, 21, 18, 0, 0, 0, time.UTC)
	addr := stuckServe(t, stuckSnapshot{
		GeneratedAt: now,
		Agents: []stuckAgent{
			{ID: "w-file", Role: "eng-world", Model: "local/coder-32b", State: "waiting", Updated: now.Add(-5 * time.Minute), Title: "Waiting task", Stuck: true, StuckReason: "waiting for an answer"},
		},
	})
	_, port, err := net.SplitHostPort(addr)
	if err != nil {
		t.Fatal(err)
	}
	dataDir := t.TempDir()
	// Wildcard address in listen-addr must map to 127.0.0.1:<port>, just like mc-daemon.sh.
	if err := os.WriteFile(filepath.Join(dataDir, "listen-addr"), []byte("0.0.0.0:"+port+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	res := stuckRun(t, "MC_ADDR=", "MC_DATA="+dataDir)
	if res.code != 1 {
		t.Fatalf("exit code = %d, want 1 (stdout=%q stderr=%q)", res.code, res.stdout, res.stderr)
	}
	if !strings.Contains(res.stdout, "w-file\teng-world\tlocal/coder-32b\t5m\twaiting for an answer\tWaiting task") {
		t.Fatalf("unexpected output: %q", res.stdout)
	}
}

// A title is written by another agent: it must not reach the terminal of the
// lead agent as control codes, nor break the one line per agent.
func TestStuckScriptPrintsNoControlCharacters(t *testing.T) {
	addr := stuckServe(t, stuckSnapshot{
		GeneratedAt: time.Now().UTC(),
		Agents:      []stuckAgent{{ID: "w1", Title: "a\x1b[2J\x07b\tc\nd", Stuck: true, StuckReason: "blocked"}},
	})
	res := stuckRun(t, "MC_ADDR="+addr, "MC_DATA="+t.TempDir())
	if res.code != 1 || !strings.HasSuffix(res.stdout, "\tblocked\ta [2J b c d\n") {
		t.Fatalf("exit %d, stdout %q", res.code, res.stdout)
	}
}

// Another program on the port must not read as "nobody is stuck".
func TestStuckScriptRefusesAnotherServersAnswer(t *testing.T) {
	for _, body := range []string{"{}", "[]", "<html>", ""} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }))
		res := stuckRun(t, "MC_ADDR="+strings.TrimPrefix(srv.URL, "http://"), "MC_DATA="+t.TempDir())
		srv.Close()
		if res.code != 2 || res.stdout != "" || res.stderr == "" {
			t.Errorf("answer %q: exit %d, stdout %q, stderr %q; want 2 and a message", body, res.code, res.stdout, res.stderr)
		}
	}
}

// Without MC_ADDR and MC_DATA the project in MC_REPO says where its dashboard
// listens, whatever directory the script is run from.
func TestStuckScriptFindsTheProjectsDashboard(t *testing.T) {
	addr := stuckServe(t, stuckSnapshot{
		GeneratedAt: time.Now().UTC(),
		Agents:      []stuckAgent{{ID: "w1", Title: "Job", Stuck: true, StuckReason: "blocked"}},
	})
	repo := t.TempDir()
	data := filepath.Join(repo, "mission-control", "data")
	if err := os.MkdirAll(data, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(data, "listen-addr"), []byte(addr+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	res := stuckRun(t, "MC_ADDR=", "MC_DATA=", "MC_REPO="+repo)
	if res.code != 1 || !strings.HasPrefix(res.stdout, "w1\t") {
		t.Fatalf("exit %d, stdout %q, stderr %q", res.code, res.stdout, res.stderr)
	}
}

// Go leaves trailing zeros of a time out, so any number of digits can follow
// the point. The Python that comes with macOS (3.9) reads only three or six.
func TestStuckScriptReadsTimesWithAnyFraction(t *testing.T) {
	const at = "2026-12-21T12:%02d:00%sZ"
	fractions := []string{"", ".1", ".12", ".123", ".1234", ".12345", ".123456", ".1234567", ".12345678", ".123456789"}
	var agents, attention, want []string
	for i, f := range fractions {
		id := fmt.Sprintf("w%d", i)
		agents = append([]string{fmt.Sprintf(`{"id":%q,"stuck":true,"stuckReason":"blocked","updated":"2026-12-21T09:00:00Z"}`, id)}, agents...)
		attention = append(attention, fmt.Sprintf(`{"kind":"agent","ref":%q,"since":"`+at+`"}`, id, i, f))
		// generatedAt is 12:30:00.987654321.
		want = append(want, fmt.Sprintf("%s\t-\t-\t%dm\tblocked\t-", id, 30-i))
	}
	body := fmt.Sprintf(`{"generatedAt":"2026-12-21T12:30:00.987654321Z","agents":[%s],"attention":[%s]}`,
		strings.Join(agents, ","), strings.Join(attention, ","))
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(body)) }))
	defer srv.Close()
	res := stuckRun(t, "MC_ADDR="+strings.TrimPrefix(srv.URL, "http://"), "MC_DATA="+t.TempDir())
	if got := strings.TrimSpace(res.stdout); res.code != 1 || got != strings.Join(want, "\n") {
		t.Errorf("exit %d, got:\n%s\nwant:\n%s", res.code, got, strings.Join(want, "\n"))
	}
}

// "Nobody is stuck" must not stand alone when the dashboard cannot tell.
func TestStuckScriptWarnsWhenTheActivityIsNotKnown(t *testing.T) {
	now := time.Now().UTC()
	// Without the list of workers it can tell as little as without their activity.
	for _, ref := range []string{"orca-activity", "orca"} {
		addr := stuckServe(t, stuckSnapshot{GeneratedAt: now, Attention: []stuckAttention{
			{Level: "warn", Kind: "stale", Ref: ref, Text: "no news of who is at work", Since: now},
			{Level: "warn", Kind: "stale", Ref: "git", Text: "source git stale", Since: now},
		}})
		res := stuckRun(t, "MC_ADDR="+addr, "MC_DATA="+t.TempDir())
		if res.code != 0 || res.stdout != "" || res.stderr != "mc-stuck: no news of who is at work\n" {
			t.Errorf("%s: exit %d, stdout %q, stderr %q; want 0 and the one warning", ref, res.code, res.stdout, res.stderr)
		}
	}

	// Both lists are late: one line for each.
	addr := stuckServe(t, stuckSnapshot{GeneratedAt: now, Attention: []stuckAttention{
		{Level: "warn", Kind: "stale", Ref: "orca", Text: "source orca stale", Since: now},
		{Level: "warn", Kind: "stale", Ref: "orca-activity", Text: "no news of who is at work", Since: now},
	}})
	res := stuckRun(t, "MC_ADDR="+addr, "MC_DATA="+t.TempDir())
	if res.code != 0 || res.stdout != "" || res.stderr != "mc-stuck: source orca stale\nmc-stuck: no news of who is at work\n" {
		t.Errorf("both late: exit %d, stdout %q, stderr %q; want 0 and two warnings", res.code, res.stdout, res.stderr)
	}
}

// The page says at the source when the list of workers does not cover every run.
func TestStuckScriptWarnsWhenTheListIsOfOneRun(t *testing.T) {
	for note, want := range map[string]string{
		"":              "",
		"one run only":  "mc-stuck: the list of workers: one run only; stuck workers of other runs may be missing\n",
		"not every run": "mc-stuck: the list of workers: not every run; stuck workers of other runs may be missing\n",
	} {
		addr := stuckServe(t, stuckSnapshot{GeneratedAt: time.Now().UTC(), Sources: []stuckSource{{"orca", note}, {"git", "something else"}}})
		res := stuckRun(t, "MC_ADDR="+addr, "MC_DATA="+t.TempDir())
		if res.code != 0 || res.stdout != "" || res.stderr != want {
			t.Errorf("note %q: exit %d, stdout %q, stderr %q; want 0 and %q", note, res.code, res.stdout, res.stderr, want)
		}
	}
}

// A python3 that does not run must not read as "somebody is stuck".
func TestStuckScriptNeedsPython(t *testing.T) {
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "python3"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	addr := stuckServe(t, stuckSnapshot{GeneratedAt: time.Now().UTC()})
	res := stuckRun(t, "MC_ADDR="+addr, "MC_DATA="+t.TempDir(), "PATH="+bin+":"+os.Getenv("PATH"))
	if res.code != 2 || !strings.Contains(res.stderr, "python3 is needed") {
		t.Errorf("exit %d, stderr %q; want 2 and a message", res.code, res.stderr)
	}
}
