package collect

import (
	"context"
	"errors"
	"os/exec"
	"strings"
	"testing"

	"github.com/xphox2/orca-mission-control/internal/model"
)

// gitTestFake is the fake Runner: it answers the four read-only git commands
// and `gh pr view`, and records every call. No real git, gh or orca runs.
type gitTestFake struct {
	branch  string
	head    string
	subject string
	status  string
	fail    string // git sub-command that fails, e.g. "status"
	ghOut   []byte
	ghErr   error
	calls   []string
	dirs    []string // the working directory of each call
	lastDir string   // the directory the last runIn call asked for
}

func (f *gitTestFake) run(ctx context.Context, name string, args ...string) ([]byte, error) {
	f.calls = append(f.calls, strings.Join(append([]string{name}, args...), " "))
	f.dirs = append(f.dirs, f.lastDir)
	switch name {
	case "gh":
		return f.ghOut, f.ghErr
	case "git":
	default:
		return nil, errors.New("unexpected command " + name)
	}
	if len(args) < 3 || args[0] != "-C" {
		return nil, errors.New("git called without -C")
	}
	sub := strings.Join(args[2:], " ")
	if f.fail != "" && strings.Contains(sub, f.fail) {
		return nil, errors.New("exit status 128")
	}
	switch sub {
	case "rev-parse --abbrev-ref HEAD":
		return []byte(f.branch), nil
	case "rev-parse --short HEAD":
		return []byte(f.head), nil
	case "log -1 --pretty=format:%s":
		return []byte(f.subject), nil
	case "status --porcelain":
		return []byte(f.status), nil
	}
	return nil, errors.New("unexpected git command " + sub)
}

// runIn is the directory-aware runner: it remembers the directory the command
// was asked to run in, so a test can check that gh runs inside the checkout.
func (f *gitTestFake) runIn(ctx context.Context, dir string, name string, args ...string) ([]byte, error) {
	f.lastDir = dir
	return f.run(ctx, name, args...)
}

func gitTestCollector(f *gitTestFake) *Git {
	return NewGit(Config{RepoDir: "/repo", Run: f.run, RunDir: f.runIn})
}

// ghFailure is the error gh returns when it fails: the exit status plus what
// it said on standard error.
func ghFailure(stderr string) error {
	return &exec.ExitError{Stderr: []byte(stderr)}
}

func gitTestRun(t *testing.T, g *Git) model.PipelineView {
	t.Helper()
	p, err := g.Collect(context.Background())
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if p.Source != g.Name() {
		t.Errorf("patch source = %q, want %q", p.Source, g.Name())
	}
	if p.Pipeline == nil {
		t.Fatal("patch carries no pipeline view")
	}
	return *p.Pipeline
}

func TestGitContract(t *testing.T) {
	g := NewGit(Config{RepoDir: t.TempDir()})
	if g.Name() != "git" {
		t.Errorf("Name = %q, want git", g.Name())
	}
	if g.Interval() <= 0 {
		t.Errorf("Interval = %v, want a positive duration", g.Interval())
	}
	var _ Collector = g
}

func TestGitCollect(t *testing.T) {
	f := &gitTestFake{
		branch:  "phase-0a-mission-control\n",
		head:    "abc1234\n",
		subject: "Add the settings page",
		status:  " M mission-control/internal/collect/git.go\n?? mission-control/internal/collect/git_test.go\n",
		ghOut: []byte(`{"number":42,"title":"Settings page",
			"url":"https://github.com/example/game-project/pull/42","state":"OPEN",
			"statusCheckRollup":[{"__typename":"CheckRun","name":"build","status":"COMPLETED","conclusion":"SUCCESS"}]}`),
	}
	view := gitTestRun(t, gitTestCollector(f))

	if view.Branch != "phase-0a-mission-control" {
		t.Errorf("branch = %q", view.Branch)
	}
	if view.Head != "abc1234" {
		t.Errorf("head = %q", view.Head)
	}
	if view.Subject != "Add the settings page" {
		t.Errorf("subject = %q", view.Subject)
	}
	if view.Dirty != 2 {
		t.Errorf("dirty = %d, want 2", view.Dirty)
	}
	if view.PRNumber != 42 || view.PRTitle != "Settings page" ||
		view.PRURL != "https://github.com/example/game-project/pull/42" || view.PRState != "OPEN" {
		t.Errorf("pull request = %d %q %q %q", view.PRNumber, view.PRTitle, view.PRURL, view.PRState)
	}
	if view.Checks != gitChecksPass {
		t.Errorf("checks = %q, want %q", view.Checks, gitChecksPass)
	}
	// The store fills these from events; the collector must leave them alone.
	if view.Reviews != nil || view.LastBuild != "" || view.BuildLevel != "" {
		t.Errorf("collector filled store fields: %+v", view)
	}

	want := []string{
		"git -C /repo rev-parse --abbrev-ref HEAD",
		"git -C /repo rev-parse --short HEAD",
		"git -C /repo log -1 --pretty=format:%s",
		"git -C /repo status --porcelain",
		"gh pr view --json number,title,url,state,statusCheckRollup",
	}
	if len(f.calls) != len(want) {
		t.Fatalf("ran %d commands, want %d: %v", len(f.calls), len(want), f.calls)
	}
	for i, w := range want {
		if f.calls[i] != w {
			t.Errorf("command %d = %q, want %q", i, f.calls[i], w)
		}
	}
}

// A branch with no pull request is a normal state, not a failure: gh says so
// on standard error and the pull-request fields stay empty.
func TestGitNoPullRequestIsNotAnError(t *testing.T) {
	f := &gitTestFake{
		branch: "main\n", head: "0f1e2d3\n", subject: "First commit",
		ghErr: ghFailure("no pull requests found for branch \"main\""),
	}
	view := gitTestRun(t, gitTestCollector(f))

	if view.Branch != "main" || view.Head != "0f1e2d3" || view.Subject != "First commit" {
		t.Errorf("git fields = %+v", view)
	}
	if view.PRNumber != 0 || view.PRTitle != "" || view.PRURL != "" || view.PRState != "" {
		t.Errorf("pull request fields should stay empty, got %+v", view)
	}
	if view.Checks != gitChecksNone {
		t.Errorf("checks = %q, want %q", view.Checks, gitChecksNone)
	}
}

// gh runs inside the checkout it is asked about, not in the working directory
// the server was started in.
func TestGitRunsGhInsideTheRepository(t *testing.T) {
	f := &gitTestFake{branch: "main\n", head: "0f1e2d3\n", subject: "s"}
	gitTestRun(t, gitTestCollector(f))
	if len(f.dirs) != len(f.calls) {
		t.Fatalf("dirs = %v, calls = %v", f.dirs, f.calls)
	}
	for i, call := range f.calls {
		if strings.HasPrefix(call, "gh ") && f.dirs[i] != "/repo" {
			t.Errorf("gh ran in %q, want the repository /repo", f.dirs[i])
		}
	}
}

// A gh failure that is not "no pull request" is a real error: the source
// goes stale and says why, but the branch is still worth showing.
func TestGitRealGhFailureIsAnError(t *testing.T) {
	tests := []struct {
		name string
		err  error
	}{
		{"not authenticated", ghFailure("gh: To use GitHub CLI in a GitHub Actions workflow, set the GH_TOKEN environment variable.")},
		{"network error", ghFailure("error connecting to github.com")},
		{"gh is missing", errors.New("exec: \"gh\": executable file not found in $PATH")},
		{"plain exit status", errors.New("exit status 1")},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			f := &gitTestFake{branch: "main\n", head: "0f1e2d3\n", subject: "s", ghErr: tt.err}
			p, err := gitTestCollector(f).Collect(context.Background())
			if err == nil {
				t.Fatal("a failing gh produced no error")
			}
			if !strings.Contains(err.Error(), "gh pr view") {
				t.Errorf("err = %v, want it to name gh pr view", err)
			}
			if p.Pipeline == nil || p.Pipeline.Branch != "main" {
				t.Errorf("the branch should still be reported, got %+v", p.Pipeline)
			}
		})
	}
}

// gh may also say "no pull requests found" in JSON.
func TestGitNoPullRequestInJSONIsNotAnError(t *testing.T) {
	f := &gitTestFake{
		branch: "main\n", head: "0f1e2d3\n", subject: "s",
		ghOut: []byte(`{"message":"no pull requests found for branch \"main\""}`),
	}
	view := gitTestRun(t, gitTestCollector(f))
	if view.PRNumber != 0 || view.Checks != gitChecksNone {
		t.Errorf("view = %+v, want no pull request", view)
	}
}

func TestGitEmptyGHOutputIsNoPullRequest(t *testing.T) {
	f := &gitTestFake{branch: "main\n", head: "0f1e2d3\n", subject: "s", ghOut: []byte("  \n")}
	view := gitTestRun(t, gitTestCollector(f))
	if view.PRNumber != 0 || view.Checks != gitChecksNone {
		t.Errorf("view = %+v, want no pull request", view)
	}
}

func TestGitBadGHOutputIsAnError(t *testing.T) {
	f := &gitTestFake{branch: "main\n", head: "0f1e2d3\n", subject: "s", ghOut: []byte("not json")}
	p, err := gitTestCollector(f).Collect(context.Background())
	if err == nil {
		t.Fatal("unparsable gh output produced no error")
	}
	if !strings.Contains(err.Error(), "gh pr view") {
		t.Errorf("err = %v, want it to name gh pr view", err)
	}
	if p.Pipeline == nil || p.Pipeline.Branch != "main" {
		t.Errorf("the branch should still be reported, got %+v", p.Pipeline)
	}
}

func TestGitCommandFailure(t *testing.T) {
	for _, fail := range []string{"rev-parse --abbrev-ref", "rev-parse --short", "log -1", "status"} {
		f := &gitTestFake{branch: "main\n", head: "0f1e2d3\n", subject: "s", status: "", fail: fail}
		p, err := gitTestCollector(f).Collect(context.Background())
		if err == nil {
			t.Errorf("%s failing produced no error", fail)
			continue
		}
		if !strings.Contains(err.Error(), "git") {
			t.Errorf("err = %v, want it to name git", err)
		}
		if p.Pipeline != nil {
			t.Errorf("%s failing still reported a pipeline: %+v", fail, p.Pipeline)
		}
		if p.Source != "git" {
			t.Errorf("patch source = %q, want git", p.Source)
		}
		for _, c := range f.calls {
			if strings.HasPrefix(c, "gh ") {
				t.Errorf("gh ran although git failed: %v", f.calls)
			}
		}
	}
}

func TestGitChecksRollup(t *testing.T) {
	run := func(status, conclusion string) ghCheck {
		return ghCheck{Type: "CheckRun", Name: "build", Status: status, Conclusion: conclusion}
	}
	ctx := func(state string) ghCheck {
		return ghCheck{Type: "StatusContext", Context: "ci/circleci", State: state}
	}
	tests := []struct {
		name   string
		checks []ghCheck
		want   string
	}{
		{"no checks", nil, gitChecksNone},
		{"empty rollup", []ghCheck{}, gitChecksNone},
		{"all passed", []ghCheck{run("COMPLETED", "SUCCESS"), ctx("SUCCESS")}, gitChecksPass},
		{"neutral and skipped pass", []ghCheck{run("COMPLETED", "NEUTRAL"), run("COMPLETED", "SKIPPED")}, gitChecksPass},
		{"one running", []ghCheck{run("COMPLETED", "SUCCESS"), run("IN_PROGRESS", "")}, gitChecksPending},
		{"one queued", []ghCheck{run("QUEUED", "")}, gitChecksPending},
		{"one pending context", []ghCheck{ctx("SUCCESS"), ctx("PENDING")}, gitChecksPending},
		{"one expected context", []ghCheck{ctx("EXPECTED")}, gitChecksPending},
		{"unknown state is not a pass", []ghCheck{ctx("WEIRD")}, gitChecksPending},
		{"unknown conclusion is not a pass", []ghCheck{run("COMPLETED", "MYSTERY")}, gitChecksPending},
		{"unknown status is not a pass", []ghCheck{run("SOMETHING", "SUCCESS")}, gitChecksPending},
		{"failure beats pending", []ghCheck{run("IN_PROGRESS", ""), run("COMPLETED", "FAILURE")}, gitChecksFail},
		{"error context", []ghCheck{ctx("SUCCESS"), ctx("ERROR")}, gitChecksFail},
		{"timed out", []ghCheck{run("COMPLETED", "TIMED_OUT")}, gitChecksFail},
		{"cancelled", []ghCheck{run("COMPLETED", "CANCELLED")}, gitChecksFail},
		{"action required", []ghCheck{run("COMPLETED", "ACTION_REQUIRED")}, gitChecksFail},
		{"startup failure", []ghCheck{run("COMPLETED", "STARTUP_FAILURE")}, gitChecksFail},
		{"lowercase is understood", []ghCheck{{Type: "CheckRun", Status: "completed", Conclusion: "failure"}}, gitChecksFail},
		{"state without a type", []ghCheck{{State: "SUCCESS"}}, gitChecksPass},
		{"empty entry is not a pass", []ghCheck{{}}, gitChecksPending},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := gitChecksRollup(tt.checks); got != tt.want {
				t.Errorf("gitChecksRollup(%+v) = %q, want %q", tt.checks, got, tt.want)
			}
		})
	}
}

func TestGitChecksWiredThroughCollect(t *testing.T) {
	f := &gitTestFake{
		branch: "main\n", head: "0f1e2d3\n", subject: "s",
		ghOut: []byte(`{"number":7,"title":"T","url":"u","state":"OPEN","statusCheckRollup":null}`),
	}
	view := gitTestRun(t, gitTestCollector(f))
	if view.Checks != gitChecksNone {
		t.Errorf("checks = %q, want %q for a null rollup", view.Checks, gitChecksNone)
	}
}

func TestGitChangedCount(t *testing.T) {
	tests := []struct {
		name string
		out  string
		want int
	}{
		{"clean tree", "", 0},
		{"only a newline", "\n", 0},
		{"blank lines", "\n\n  \n", 0},
		{"one modified file", " M a.go\n", 1},
		{"no trailing newline", " M a.go", 1},
		{"mixed", " M a.go\n?? b.go\nA  c.go\nR  old.go -> new.go\n", 4},
		{"crlf", " M a.go\r\n?? b.go\r\n", 2},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := gitChangedCount([]byte(tt.out)); got != tt.want {
				t.Errorf("gitChangedCount(%q) = %d, want %d", tt.out, got, tt.want)
			}
		})
	}
}

func TestGitContextCancelled(t *testing.T) {
	f := &gitTestFake{branch: "main\n", head: "0f1e2d3\n", subject: "s"}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	p, err := gitTestCollector(f).Collect(ctx)
	if !errors.Is(err, context.Canceled) {
		t.Errorf("err = %v, want context.Canceled", err)
	}
	if p.Pipeline != nil || len(f.calls) != 0 {
		t.Errorf("a cancelled run ran %v and reported %+v", f.calls, p.Pipeline)
	}
}

func TestGitEmptyRepoDirUsesCurrentDirectory(t *testing.T) {
	f := &gitTestFake{branch: "main\n", head: "0f1e2d3\n", subject: "s"}
	p, err := NewGit(Config{Run: f.run}).Collect(context.Background())
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if p.Pipeline == nil || len(f.calls) == 0 || !strings.HasPrefix(f.calls[0], "git -C . ") {
		t.Errorf("calls = %v, want git -C . first", f.calls)
	}
}
