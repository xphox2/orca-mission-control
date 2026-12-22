package collect

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/xphox2/orca-mission-control/internal/model"
	"github.com/xphox2/orca-mission-control/internal/store"
)

var _ Collector = (*Orca)(nil)

const orcaWorkerListJSON = `{"ok":true,"result":{"workers":[` +
	`{"dispatchId":"ctx_1","taskId":"task_1","state":"ready","outcome":"in_progress","liveness":"live","agent":"opencode","terminal":"term_1","host":"local"},` +
	`{"dispatchId":"ctx_2","taskId":"task_2","state":"succeeded","liveness":"exited"},` +
	`{"dispatchId":"ctx_3","taskId":"task_missing","state":"failed","liveness":"exited"}]}}`

const orcaTaskListJSON = `{"ok":true,"result":{"tasks":[` +
	`{"id":"task_1","status":"dispatched","title":"T-1 First job","dispatchId":"ctx_1","assignee":"term_1"},` +
	`{"id":"task_2","status":"completed","title":"Second job"}],"runId":"run_1"}}`

const orcaWorktreePsJSON = `{"ok":true,"result":{"worktrees":[{"repo":"project","agents":[` +
	`{"address":"term_1","state":"working","agentType":"opencode","stateStartedAt":1797894900000,"updatedAt":1797895620000,"agentWait":null}` +
	`]}]}}`

// orcaCall is one command a fake runner was asked to run.
type orcaCall struct {
	name string
	args []string
	ctx  context.Context
}

// orcaFakeRunner answers the three read-only list commands with canned output
// and records what it was asked to run. It never starts a process. The
// collector runs the listings side by side, hence the lock.
type orcaFakeRunner struct {
	mu        sync.Mutex
	workerOut []byte
	taskOut   []byte
	psOut     []byte
	workerErr error
	taskErr   error
	psErr     error
	calls     []orcaCall
}

func (r *orcaFakeRunner) run(ctx context.Context, name string, args ...string) ([]byte, error) {
	r.mu.Lock()
	r.calls = append(r.calls, orcaCall{name: name, args: append([]string(nil), args...), ctx: ctx})
	r.mu.Unlock()
	if len(args) >= 2 && args[0] == "orchestration" {
		switch args[1] {
		case "worker-list":
			return r.workerOut, r.workerErr
		case "task-list":
			return r.taskOut, r.taskErr
		}
	}
	if len(args) >= 2 && args[0] == "worktree" && args[1] == "ps" {
		if r.psOut == nil && r.psErr == nil {
			return []byte(`{"ok":true,"result":{"worktrees":[]}}`), nil
		}
		return r.psOut, r.psErr
	}
	return nil, fmt.Errorf("unexpected command: %s %s", name, strings.Join(args, " "))
}

// inOrder is the recorded calls with the worker listing first, then the task
// listing, then worktree ps, in whatever order they were started.
func (r *orcaFakeRunner) inOrder() []orcaCall {
	r.mu.Lock()
	defer r.mu.Unlock()
	calls := append([]orcaCall(nil), r.calls...)
	sort.SliceStable(calls, func(i, j int) bool { return orcaCallRank(calls[i].args) < orcaCallRank(calls[j].args) })
	return calls
}

func orcaCallRank(args []string) int {
	return slices.Index([]string{"worker-list", "task-list", "ps"}, args[1])
}

func newOrcaFakeRunner() *orcaFakeRunner {
	return &orcaFakeRunner{
		workerOut: []byte(orcaWorkerListJSON),
		taskOut:   []byte(orcaTaskListJSON),
		psOut:     []byte(orcaWorktreePsJSON),
	}
}

func TestOrcaNameAndInterval(t *testing.T) {
	o := NewOrca(Config{})
	if got := o.Name(); got != "orca" {
		t.Errorf("Name() = %q, want %q", got, "orca")
	}
	if got := o.Interval(); got != 5*time.Second {
		t.Errorf("Interval() = %v, want %v", got, 5*time.Second)
	}
}

func TestOrcaCollectJoinsTitlesByTaskID(t *testing.T) {
	runner := newOrcaFakeRunner()
	patch, err := NewOrca(Config{Run: runner.run}).Collect(context.Background())
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if patch.Source != "orca" {
		t.Errorf("Source = %q, want %q", patch.Source, "orca")
	}
	want := []model.OrcaWorker{
		{
			DispatchID:      "ctx_1",
			TaskID:          "task_1",
			State:           "ready",
			Liveness:        "live",
			Agent:           "opencode",
			Terminal:        "term_1",
			Title:           "T-1 First job",
			LastActivity:    time.UnixMilli(1797895620000).UTC(),
			AgentState:      "working",
			ActivityRead:    true,
			TerminalListed:  true,
			AgentStateSince: time.UnixMilli(1797894900000).UTC(),
		},
		{DispatchID: "ctx_2", TaskID: "task_2", State: "succeeded", Liveness: "exited", Title: "Second job"},
		{DispatchID: "ctx_3", TaskID: "task_missing", State: "failed", Liveness: "exited"},
	}
	if !reflect.DeepEqual(patch.Orca, want) {
		t.Errorf("Orca rows:\n got %+v\nwant %+v", patch.Orca, want)
	}
	if patch.Events != nil || patch.Compute != nil || patch.Tracker != nil || patch.Pipeline != nil {
		t.Errorf("orca patch must fill only Orca, got %+v", patch)
	}
}

func TestOrcaCollectCommandLines(t *testing.T) {
	tests := []struct {
		name     string
		orcaRun  string
		wantArgs [][]string
	}{
		{
			name: "all runs",
			wantArgs: [][]string{
				{"orchestration", "worker-list", "--environment", "local", "--json"},
				{"orchestration", "task-list", "--environment", "local", "--json"},
				{"worktree", "ps", "--environment", "local", "--agent-wait", "--json"},
			},
		},
		{
			name:    "one run",
			orcaRun: "run_example1234",
			wantArgs: [][]string{
				{"orchestration", "worker-list", "--environment", "local", "--json", "--run", "run_example1234"},
				{"orchestration", "task-list", "--environment", "local", "--json", "--run", "run_example1234"},
				{"worktree", "ps", "--environment", "local", "--agent-wait", "--json"},
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runner := newOrcaFakeRunner()
			if _, err := NewOrca(Config{OrcaRun: tt.orcaRun, Run: runner.run}).Collect(context.Background()); err != nil {
				t.Fatalf("Collect: %v", err)
			}
			calls := runner.inOrder()
			if len(calls) != len(tt.wantArgs) {
				t.Fatalf("ran %d commands, want %d: %+v", len(calls), len(tt.wantArgs), calls)
			}
			for i, want := range tt.wantArgs {
				call := calls[i]
				if call.name != "orca" {
					t.Errorf("command %d = %q, want %q", i, call.name, "orca")
				}
				if !reflect.DeepEqual(call.args, want) {
					t.Errorf("command %d args:\n got %q\nwant %q", i, call.args, want)
				}
			}
		})
	}
}

// The collector may use only the read-only listing commands.
func TestOrcaCollectUsesOnlyReadOnlyListCommands(t *testing.T) {
	runner := newOrcaFakeRunner()
	if _, err := NewOrca(Config{OrcaRun: "run_1", Run: runner.run}).Collect(context.Background()); err != nil {
		t.Fatalf("Collect: %v", err)
	}
	calls := runner.inOrder()
	if len(calls) != 3 {
		t.Fatalf("ran %d commands, want 3", len(calls))
	}
	for _, call := range calls {
		if call.name != "orca" || len(call.args) < 2 {
			t.Fatalf("unexpected command: %s %s", call.name, strings.Join(call.args, " "))
		}
		isOrchList := call.args[0] == "orchestration" && (call.args[1] == "worker-list" || call.args[1] == "task-list")
		isWorktreePs := call.args[0] == "worktree" && call.args[1] == "ps"
		if !isOrchList && !isWorktreePs {
			t.Errorf("unexpected command %q, want orchestration worker-list/task-list or worktree ps", strings.Join(call.args, " "))
		}
	}
}

func TestOrcaCollectPassesContext(t *testing.T) {
	type ctxKey struct{}
	ctx := context.WithValue(context.Background(), ctxKey{}, "carried")
	runner := newOrcaFakeRunner()
	if _, err := NewOrca(Config{Run: runner.run}).Collect(ctx); err != nil {
		t.Fatalf("Collect: %v", err)
	}
	// The two extra listings get a deadline of their own on top of it.
	for i, call := range runner.inOrder() {
		if call.ctx.Value(ctxKey{}) != "carried" {
			t.Errorf("command %d got context %v, want the caller's or one made from it", i, call.ctx)
		}
	}
}

func TestOrcaCollectRejectsNotOK(t *testing.T) {
	tests := []struct {
		name    string
		worker  string
		task    string
		wantSub string
	}{
		{
			name:    "worker-list reports an error",
			worker:  `{"ok":false,"error":{"code":"run_required","message":"You are not bound to a Run.","data":{"effectsApplied":false}}}`,
			task:    orcaTaskListJSON,
			wantSub: "run_required",
		},
		{
			name:    "worker-list ok:false without detail",
			worker:  `{"ok":false}`,
			task:    orcaTaskListJSON,
			wantSub: "ok:false",
		},
		{
			name:    "no ok field at all",
			worker:  `{"result":{"workers":[]}}`,
			task:    orcaTaskListJSON,
			wantSub: "ok:false",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runner := &orcaFakeRunner{workerOut: []byte(tt.worker), taskOut: []byte(tt.task)}
			patch, err := NewOrca(Config{Run: runner.run}).Collect(context.Background())
			if err == nil {
				t.Fatalf("want an error, got patch %+v", patch)
			}
			if !strings.Contains(err.Error(), tt.wantSub) {
				t.Errorf("error %q does not mention %q", err, tt.wantSub)
			}
			if patch.Source != "orca" {
				t.Errorf("Source = %q, want %q even on error", patch.Source, "orca")
			}
			if patch.Orca != nil {
				t.Errorf("a failed run must not carry rows, got %+v", patch.Orca)
			}
		})
	}
}

func TestOrcaCollectRejectsUnparsableOutput(t *testing.T) {
	tests := []struct {
		name   string
		worker string
		task   string
	}{
		{name: "empty output", worker: "", task: orcaTaskListJSON},
		{name: "not JSON", worker: "error: orca is not running", task: orcaTaskListJSON},
		{name: "truncated JSON", worker: `{"ok":true,"result":{"workers":[`, task: orcaTaskListJSON},
		{name: "no result", worker: `{"ok":true}`, task: orcaTaskListJSON},
		{name: "null result", worker: `{"ok":true,"result":null}`, task: orcaTaskListJSON},
		{name: "workers is not a list", worker: `{"ok":true,"result":{"workers":"none"}}`, task: orcaTaskListJSON},
		{name: "result is a list", worker: `{"ok":true,"result":[]}`, task: orcaTaskListJSON},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runner := &orcaFakeRunner{workerOut: []byte(tt.worker), taskOut: []byte(tt.task)}
			patch, err := NewOrca(Config{Run: runner.run}).Collect(context.Background())
			if err == nil {
				t.Fatalf("want an error, got patch %+v", patch)
			}
			if patch.Orca != nil {
				t.Errorf("a failed run must not carry rows, got %+v", patch.Orca)
			}
		})
	}
}

// A terminal bound to a dispatch gets ok:false run_required from `task-list`
// when no --run is given, and the task listing can fail for other reasons
// too. The workers are what the dashboard shows, so a failing task listing
// must not throw the whole source away: the workers come back without titles
// and the run is not an error.
func TestOrcaCollectSurvivesAFailingTaskList(t *testing.T) {
	tests := []struct {
		name    string
		task    string
		taskErr error
	}{
		{name: "command failed", taskErr: errors.New("exit status 1")},
		{name: "run_required", task: `{"ok":false,"error":{"code":"run_required","message":"You are not bound to a Run"}}`},
		{name: "empty task-list", task: ""},
		{name: "tasks is not a list", task: `{"ok":true,"result":{"tasks":7}}`},
		{name: "no result in task-list", task: `{"ok":true}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runner := &orcaFakeRunner{workerOut: []byte(orcaWorkerListJSON), taskOut: []byte(tt.task), taskErr: tt.taskErr}
			patch, err := NewOrca(Config{Run: runner.run}).Collect(context.Background())
			if err != nil {
				t.Fatalf("a failing task listing must not fail the run: %v", err)
			}
			if len(patch.Orca) != 3 {
				t.Fatalf("workers = %d, want 3", len(patch.Orca))
			}
			for _, w := range patch.Orca {
				if w.Title != "" {
					t.Errorf("worker %s has a title %q, want none", w.DispatchID, w.Title)
				}
			}
			if patch.Orca[0].DispatchID != "ctx_1" || patch.Orca[0].Liveness != "live" {
				t.Errorf("worker rows = %+v, want the worker listing unchanged", patch.Orca)
			}
		})
	}
}

// A worker listing whose first page fails is a real failure: there is nothing
// to show, so the patch carries no rows.
func TestOrcaCollectReportsRunnerError(t *testing.T) {
	tests := []struct {
		name    string
		runner  *orcaFakeRunner
		wantSub string
	}{
		{
			name:    "worker-list fails",
			runner:  &orcaFakeRunner{workerErr: errors.New("orca: command not found"), taskOut: []byte(orcaTaskListJSON)},
			wantSub: "orca worker-list: orca: command not found",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			patch, err := NewOrca(Config{Run: tt.runner.run}).Collect(context.Background())
			if err == nil {
				t.Fatalf("want an error, got patch %+v", patch)
			}
			if !strings.Contains(err.Error(), tt.wantSub) {
				t.Errorf("error %q does not contain %q", err, tt.wantSub)
			}
			if patch.Orca != nil {
				t.Errorf("a failed run must not carry rows, got %+v", patch.Orca)
			}
		})
	}
}

func TestOrcaCollectSkipsRowsWithoutDispatchID(t *testing.T) {
	runner := &orcaFakeRunner{
		workerOut: []byte(`{"ok":true,"result":{"workers":[` +
			`{"taskId":"task_1","state":"ready","liveness":"live"},` +
			`{"dispatchId":"ctx_2","taskId":"task_2","state":"ready","liveness":"live"}]}}`),
		taskOut: []byte(orcaTaskListJSON),
	}
	patch, err := NewOrca(Config{Run: runner.run}).Collect(context.Background())
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	want := []model.OrcaWorker{
		{DispatchID: "ctx_2", TaskID: "task_2", State: "ready", Liveness: "live", Title: "Second job"},
	}
	if !reflect.DeepEqual(patch.Orca, want) {
		t.Errorf("Orca rows:\n got %+v\nwant %+v", patch.Orca, want)
	}
}

func TestOrcaCollectEmptyLists(t *testing.T) {
	runner := &orcaFakeRunner{
		workerOut: []byte(`{"ok":true,"result":{"workers":[]}}`),
		taskOut:   []byte(`{"ok":true,"result":{"tasks":[]}}`),
	}
	patch, err := NewOrca(Config{Run: runner.run}).Collect(context.Background())
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if patch.Orca == nil {
		t.Error("Orca = nil, want an empty list (the full current list is always present)")
	}
	if len(patch.Orca) != 0 {
		t.Errorf("Orca = %+v, want no rows", patch.Orca)
	}
}

func TestOrcaCollectWithoutRunner(t *testing.T) {
	patch, err := NewOrca(Config{}).Collect(context.Background())
	if err == nil {
		t.Fatalf("want an error, got patch %+v", patch)
	}
	if !strings.Contains(err.Error(), "no runner") {
		t.Errorf("error %q does not mention the missing runner", err)
	}
	if patch.Source != "orca" {
		t.Errorf("Source = %q, want %q", patch.Source, "orca")
	}
}

// A failed command's standard error belongs in the message, so a stale source
// says why it failed and not just "exit status 3".
func TestOrcaCollectAddsCommandStderr(t *testing.T) {
	cmd := exec.Command(os.Args[0], "-test.run=^TestOrcaStderrHelperProcess$")
	cmd.Env = append(os.Environ(), "MC_TEST_HELPER_STDERR=1")
	_, runErr := cmd.Output()
	if runErr == nil {
		t.Fatal("the helper process should have exited non-zero")
	}
	runner := &orcaFakeRunner{workerErr: runErr, taskOut: []byte(orcaTaskListJSON)}
	_, err := NewOrca(Config{Run: runner.run}).Collect(context.Background())
	if err == nil {
		t.Fatal("want an error")
	}
	if !strings.Contains(err.Error(), "boom: the command failed") {
		t.Errorf("error %q does not carry the command's stderr", err)
	}
	if !errors.Is(err, runErr) {
		t.Errorf("error %q does not wrap the runner's error", err)
	}
}

// TestOrcaStderrHelperProcess is not a test of its own: it is the child
// process TestOrcaCollectAddsCommandStderr starts to get a real
// *exec.ExitError with captured stderr.
func TestOrcaStderrHelperProcess(t *testing.T) {
	if os.Getenv("MC_TEST_HELPER_STDERR") != "1" {
		t.Skip("helper process for TestOrcaCollectAddsCommandStderr")
	}
	fmt.Fprintln(os.Stderr, "boom: the command failed")
	os.Exit(3)
}

func TestWithCommandStderr(t *testing.T) {
	plain := errors.New("plain")
	if got := withCommandStderr(plain); got != error(plain) {
		t.Errorf("a plain error must pass through unchanged, got %v", got)
	}
	silent := &exec.ExitError{} // an exit error whose stderr was not captured
	if got := withCommandStderr(silent); got != error(silent) {
		t.Error("an exit error without stderr must pass through unchanged")
	}
}

// orcaPagedRunner serves worker-list the way Orca does: at most 100 rows per
// call, newest first, and a nextCursor while there are more. failPage makes
// that page (counted from 1) answer failOut and failErr instead.
type orcaPagedRunner struct {
	rows     []model.OrcaWorker
	failPage int
	failOut  string
	failErr  error
	mu       sync.Mutex
	calls    [][]string
}

func (r *orcaPagedRunner) run(_ context.Context, name string, args ...string) ([]byte, error) {
	r.mu.Lock()
	r.calls = append(r.calls, append([]string(nil), args...))
	r.mu.Unlock()
	if name != "orca" || len(args) < 2 {
		return nil, fmt.Errorf("unexpected command: %s %s", name, strings.Join(args, " "))
	}
	if args[0] == "worktree" && args[1] == "ps" {
		return []byte(`{"ok":true,"result":{"worktrees":[]}}`), nil
	}
	if args[0] != "orchestration" {
		return nil, fmt.Errorf("unexpected command: %s %s", name, strings.Join(args, " "))
	}
	if args[1] == "task-list" {
		return []byte(`{"ok":true,"result":{"tasks":[{"id":"task_0","title":"Newest"},{"id":"task_249","title":"Oldest"}]}}`), nil
	}
	const size = 100
	page := 1
	for i, a := range args {
		if a == "--cursor" {
			if _, err := fmt.Sscanf(args[i+1], "page-%d", &page); err != nil {
				return nil, fmt.Errorf("unknown cursor %q", args[i+1])
			}
		}
	}
	if page == r.failPage {
		return []byte(r.failOut), r.failErr
	}
	start := min((page-1)*size, len(r.rows))
	end := min(start+size, len(r.rows))
	workers := []map[string]string{}
	for _, w := range r.rows[start:end] {
		workers = append(workers, map[string]string{
			"dispatchId": w.DispatchID, "taskId": w.TaskID, "state": w.State, "liveness": w.Liveness,
		})
	}
	result := map[string]any{"workers": workers}
	if end < len(r.rows) {
		result["nextCursor"] = fmt.Sprintf("page-%d", page+1)
	}
	return json.Marshal(map[string]any{"ok": true, "result": result})
}

// orcaManyWorkers is n rows, newest first: all finished except the live ones.
func orcaManyWorkers(n int, live ...int) []model.OrcaWorker {
	rows := make([]model.OrcaWorker, n)
	for i := range rows {
		rows[i] = model.OrcaWorker{
			DispatchID: fmt.Sprintf("ctx_%d", i), TaskID: fmt.Sprintf("task_%d", i),
			State: "succeeded", Liveness: "exited",
		}
	}
	for _, i := range live {
		rows[i].State, rows[i].Liveness = "ready", "live"
	}
	return rows
}

// Orca cuts the listing at 100 rows, newest first. Live workers behind that
// cut must still be listed.
func TestOrcaCollectReadsEveryPage(t *testing.T) {
	runner := &orcaPagedRunner{rows: orcaManyWorkers(250, 0, 150, 248, 249)}
	patch, err := NewOrca(Config{OrcaRun: "run_1", Run: runner.run}).Collect(context.Background())
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	want := orcaManyWorkers(250, 0, 150, 248, 249)
	want[0].Title, want[249].Title = "Newest", "Oldest"
	if !reflect.DeepEqual(patch.Orca, want) {
		t.Errorf("got %d rows, want all %d in Orca's order with their titles", len(patch.Orca), len(want))
	}

	// Every page asks with the same filter and the cursor unchanged.
	list := []string{"orchestration", "worker-list", "--environment", "local", "--json", "--run", "run_1"}
	page := func(cursor string) []string { return append(append([]string(nil), list...), "--cursor", cursor) }
	wantCalls := [][]string{
		list, page("page-2"), page("page-3"),
		{"orchestration", "task-list", "--environment", "local", "--json", "--run", "run_1"},
		{"worktree", "ps", "--environment", "local", "--agent-wait", "--json"},
	}
	sort.SliceStable(runner.calls, func(i, j int) bool { return orcaCallRank(runner.calls[i]) < orcaCallRank(runner.calls[j]) })
	if !reflect.DeepEqual(runner.calls, wantCalls) {
		t.Errorf("commands:\n got %q\nwant %q", runner.calls, wantCalls)
	}
}

// Exactly one full page has no next one.
func TestOrcaCollectStopsAfterAFullLastPage(t *testing.T) {
	runner := &orcaPagedRunner{rows: orcaManyWorkers(100, 99)}
	patch, err := NewOrca(Config{Run: runner.run}).Collect(context.Background())
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if len(patch.Orca) != 100 || len(runner.calls) != 3 {
		t.Errorf("rows = %d, commands = %d; want 100 and 3", len(patch.Orca), len(runner.calls))
	}
}

// A failing later page keeps the rows already read, with their titles, and
// still reports the error so the source shows it.
func TestOrcaCollectKeepsRowsWhenALaterPageFails(t *testing.T) {
	tests := []struct {
		name     string
		failPage int
		out      string
		err      error
		wantRows int
		wantSub  string
	}{
		{name: "second page: command fails", failPage: 2, err: errors.New("exit status 1"), wantRows: 100, wantSub: "orca worker-list: page 2: exit status 1"},
		{name: "second page: ok:false", failPage: 2, out: `{"ok":false,"error":{"code":"worker_list_cursor_expired","message":"Restart without --cursor."}}`, wantRows: 100, wantSub: "worker_list_cursor_expired"},
		{name: "second page: not JSON", failPage: 2, out: "oops", wantRows: 100, wantSub: "page 2: unparsable output"},
		{name: "third page", failPage: 3, err: context.DeadlineExceeded, wantRows: 200, wantSub: "page 3"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rows := orcaManyWorkers(250, 0, 99)
			runner := &orcaPagedRunner{rows: rows, failPage: tt.failPage, failOut: tt.out, failErr: tt.err}
			patch, err := NewOrca(Config{Run: runner.run}).Collect(context.Background())
			if err == nil {
				t.Fatal("want an error")
			}
			if !strings.Contains(err.Error(), tt.wantSub) {
				t.Errorf("error %q does not contain %q", err, tt.wantSub)
			}
			want := rows[:tt.wantRows]
			want[0].Title = "Newest"
			if !reflect.DeepEqual(patch.Orca, want) {
				t.Errorf("got %d rows, want the %d read before the failure", len(patch.Orca), len(want))
			}
		})
	}
}

// A cursor that comes back again must not make the collector page for ever.
func TestOrcaCollectStopsOnARepeatedCursor(t *testing.T) {
	var pages atomic.Int32
	run := func(_ context.Context, _ string, args ...string) ([]byte, error) {
		if args[0] == "worktree" && args[1] == "ps" {
			return []byte(`{"ok":true,"result":{"worktrees":[]}}`), nil
		}
		if args[1] == "task-list" {
			return []byte(orcaTaskListJSON), nil
		}
		if pages.Add(1) > 10 {
			return nil, errors.New("the collector keeps following the same cursor")
		}
		return []byte(`{"ok":true,"result":{"workers":[{"dispatchId":"ctx_1","state":"ready","liveness":"live"}],"nextCursor":"again"}}`), nil
	}
	patch, err := NewOrca(Config{Run: run}).Collect(context.Background())
	if err == nil || !strings.Contains(err.Error(), "repeats an earlier cursor") {
		t.Errorf("error = %v, want the repeated cursor reported", err)
	}
	if len(patch.Orca) == 0 {
		t.Error("the rows read so far must be returned")
	}
}

// Per-terminal activity from `orca worktree ps --agent-wait --json` is joined
// onto workers by terminal handle, normalizing Orca's "done" state to "idle"
// and detecting non-null agentWait verdicts. Workers whose terminal is missing
// from worktree ps keep zero activity without failing the collection.
func TestOrcaCollectJoinsTerminalActivity(t *testing.T) {
	workerJSON := `{"ok":true,"result":{"workers":[` +
		`{"dispatchId":"ctx_work","taskId":"task_1","state":"ready","liveness":"live","agent":"claude/claude-opus-5-6","terminal":"term_work"},` +
		`{"dispatchId":"ctx_idle","taskId":"task_2","state":"ready","liveness":"live","agent":"antigravity/gemini-4-flash-high","terminal":"term_idle"},` +
		`{"dispatchId":"ctx_perm","taskId":"task_3","state":"ready","liveness":"live","agent":"claude/claude-opus-5-6","terminal":"term_perm"},` +
		`{"dispatchId":"ctx_miss","taskId":"task_4","state":"ready","liveness":"live","agent":"claude/claude-opus-5-6","terminal":"term_unknown"}` +
		`]}}`
	psJSON := `{"ok":true,"result":{"worktrees":[` +
		`{"repo":"project","agents":[` +
		`  {"address":"term_work","state":"working","updatedAt":1797895640000,"stateStartedAt":1797894900000,"agentWait":null},` +
		`  {"address":"term_idle","state":"done","updatedAt":1797895500000,"stateStartedAt":1797895500000,"agentWait":null}` +
		`]},` +
		`{"repo":"Other","agents":[` +
		`  {"address":"term_perm","state":"working","updatedAt":1797895600000,"stateStartedAt":1797895000000,"agentWait":{"evidence":"prompt-text"}}` +
		`]}` +
		`]}}`

	runner := &orcaFakeRunner{
		workerOut: []byte(workerJSON),
		taskOut:   []byte(orcaTaskListJSON),
		psOut:     []byte(psJSON),
	}
	patch, err := NewOrca(Config{Run: runner.run}).Collect(context.Background())
	if err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if len(patch.Orca) != 4 {
		t.Fatalf("got %d workers, want 4", len(patch.Orca))
	}

	// ctx_work: working, recent activity, agent model captured, no permission wait.
	w := patch.Orca[0]
	if w.Agent != "claude/claude-opus-5-6" || w.Terminal != "term_work" || w.AgentState != "working" ||
		!w.LastActivity.Equal(time.UnixMilli(1797895640000).UTC()) ||
		!w.AgentStateSince.Equal(time.UnixMilli(1797894900000).UTC()) ||
		w.WaitingForPermission {
		t.Errorf("ctx_work = %+v", w)
	}
	// ctx_idle: Orca JSON "done" normalized to "idle", with stateStartedAt.
	w = patch.Orca[1]
	if w.Agent != "antigravity/gemini-4-flash-high" || w.AgentState != "idle" ||
		!w.LastActivity.Equal(time.UnixMilli(1797895500000).UTC()) ||
		!w.AgentStateSince.Equal(time.UnixMilli(1797895500000).UTC()) ||
		w.WaitingForPermission {
		t.Errorf("ctx_idle = %+v", w)
	}
	// ctx_perm: non-null agentWait sets WaitingForPermission.
	w = patch.Orca[2]
	if !w.WaitingForPermission || w.AgentState != "working" {
		t.Errorf("ctx_perm = %+v, want WaitingForPermission=true", w)
	}
	// ctx_miss: terminal not found in worktree ps -> zero activity, empty agent state.
	w = patch.Orca[3]
	if !w.LastActivity.IsZero() || w.AgentState != "" || !w.AgentStateSince.IsZero() || w.WaitingForPermission {
		t.Errorf("ctx_miss = %+v, want zero activity", w)
	}
}

// If `orca worktree ps` fails, workers are still returned without activity and
// the run is not an error.
func TestOrcaCollectSurvivesAFailingWorktreePs(t *testing.T) {
	tests := []struct {
		name  string
		psOut string
		psErr error
	}{
		{name: "command failed", psErr: errors.New("exit status 1")},
		{name: "ok:false", psOut: `{"ok":false,"error":{"code":"unavailable","message":"daemon busy"}}`},
		{name: "empty output", psOut: ""},
		{name: "unparsable worktrees", psOut: `{"ok":true,"result":{"worktrees":"bad"}}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runner := &orcaFakeRunner{
				workerOut: []byte(orcaWorkerListJSON),
				taskOut:   []byte(orcaTaskListJSON),
				psOut:     []byte(tt.psOut),
				psErr:     tt.psErr,
			}
			o := NewOrca(Config{Run: runner.run})
			// Run twice to exercise log-once deduplication as well.
			for i := 0; i < 2; i++ {
				patch, err := o.Collect(context.Background())
				if err != nil {
					t.Fatalf("run %d: a failing worktree ps must not fail Collect: %v", i, err)
				}
				if len(patch.Orca) != 3 {
					t.Fatalf("run %d: workers = %d, want 3", i, len(patch.Orca))
				}
				for _, w := range patch.Orca {
					if w.ActivityRead || !w.LastActivity.IsZero() || w.AgentState != "" || w.WaitingForPermission {
						t.Errorf("run %d: worker %s has activity %+v, want empty", i, w.DispatchID, w)
					}
				}
				if !strings.HasPrefix(patch.OrcaActivityError, "orca worktree ps: ") {
					t.Errorf("run %d: OrcaActivityError = %q, want why it failed", i, patch.OrcaActivityError)
				}
				if patch.Orca[0].Title != "T-1 First job" {
					t.Errorf("run %d: worker title lost: %+v", i, patch.Orca[0])
				}
			}
		})
	}
}

// A listing the workers can do without must not hold them back when it hangs,
// nor take the other one's answer. The answer that comes late is used by the
// next run, and only one such command runs at a time.
func TestOrcaCollectDoesNotWaitForAHangingExtra(t *testing.T) {
	for _, hang := range []string{"task-list", "ps"} {
		t.Run(hang, func(t *testing.T) {
			fake := newOrcaFakeRunner()
			var started atomic.Int32
			release := make(chan struct{})
			run := func(ctx context.Context, name string, args ...string) ([]byte, error) {
				if args[1] == hang {
					started.Add(1)
					<-release
				}
				return fake.run(ctx, name, args...)
			}
			o := NewOrca(Config{Run: run})
			if o.extraGrace <= 0 || o.extraGrace > time.Second || o.extraTimeout >= 10*time.Second {
				t.Errorf("grace = %v, timeout = %v; want less than a second, and less than the ten seconds of a run", o.extraGrace, o.extraTimeout)
			}
			o.extraGrace = 50 * time.Millisecond
			o.extraTimeout = time.Minute // only the grace time may end the wait
			for i := 0; i < 2; i++ {
				begin := time.Now()
				patch, err := o.Collect(context.Background())
				if took := time.Since(begin); err != nil || len(patch.Orca) != 3 || took > 2*time.Second {
					t.Fatalf("run %d: rows = %d, err = %v after %v; want the 3 workers at once", i, len(patch.Orca), err, took)
				}
				first := patch.Orca[0]
				if hasTitle, read := first.Title != "", first.ActivityRead; hasTitle == (hang == "task-list") || read == (hang == "ps") {
					t.Errorf("run %d: title %v, activity read %v with %s hanging", i, hasTitle, read, hang)
				}
				if (patch.OrcaActivityError != "") != (hang == "ps") {
					t.Errorf("run %d: OrcaActivityError = %q", i, patch.OrcaActivityError)
				}
			}
			if n := started.Load(); n != 1 {
				t.Errorf("%s was started %d times while the first one was running", hang, n)
			}
			close(release)
			o.extraGrace = 5 * time.Second
			patch, err := o.Collect(context.Background())
			if err != nil || patch.Orca[0].Title == "" || !patch.Orca[0].ActivityRead {
				t.Errorf("after the answer came: %+v, err = %v; want title and activity", patch.Orca[0], err)
			}
		})
	}
}

// The listings run side by side: none of them waits for another to finish.
func TestOrcaCollectRunsTheListingsSideBySide(t *testing.T) {
	fake := newOrcaFakeRunner()
	var all sync.WaitGroup
	all.Add(3)
	run := func(ctx context.Context, name string, args ...string) ([]byte, error) {
		all.Done()
		together := make(chan struct{})
		go func() { all.Wait(); close(together) }()
		select {
		case <-together:
			return fake.run(ctx, name, args...)
		case <-time.After(5 * time.Second):
			return nil, errors.New("started alone")
		}
	}
	patch, err := NewOrca(Config{Run: run}).Collect(context.Background())
	if err != nil || patch.OrcaActivityError != "" || patch.Orca[0].Title == "" {
		t.Errorf("patch = %+v, err = %v; want everything", patch, err)
	}
}

// A command that never answers is ended after its own time limit and says so.
func TestOrcaCollectEndsAHangingExtra(t *testing.T) {
	fake := newOrcaFakeRunner()
	run := func(ctx context.Context, name string, args ...string) ([]byte, error) {
		if args[1] == "ps" {
			<-ctx.Done()
			return nil, errors.New("signal: killed")
		}
		return fake.run(ctx, name, args...)
	}
	o := NewOrca(Config{Run: run})
	o.extraTimeout, o.extraGrace = 20*time.Millisecond, 5*time.Second
	patch, err := o.Collect(context.Background())
	if err != nil || len(patch.Orca) != 3 || !strings.Contains(patch.OrcaActivityError, "no answer in 20ms") {
		t.Errorf("rows = %d, err = %v, activity error = %q", len(patch.Orca), err, patch.OrcaActivityError)
	}
}

// What `orca worktree ps` said on 2026-12-21, shortened: an OpenCode session
// that was only opened, one that ended a turn, and Claude in a turn. A terminal
// that is missing has reported nothing, unless Orca cut the page short.
func TestOrcaCollectTellsAnOpenedSessionFromAnEndedTurn(t *testing.T) {
	workers := `{"ok":true,"result":{"scope":{"source":"all"},"workers":[`
	for i, term := range []string{"opened", "ended", "claude", "stopped", "failed", "gone"} {
		if i > 0 {
			workers += ","
		}
		workers += `{"dispatchId":"` + term + `","state":"ready","liveness":"live","terminal":"term_` + term + `"}`
	}
	workers += `]}}`
	const agents = `"worktrees":[{"agents":[
		{"address":"term_opened","agentType":"opencode","state":"done","prompt":"","lastAssistantMessage":null,"interrupted":false,"stateStartedAt":1797868676111,"updatedAt":1797868676681,"agentWait":null},
		{"address":"term_ended","agentType":"opencode","state":"done","prompt":"You are","lastAssistantMessage":"Review complete.","interrupted":false,"mainAgent":{"state":"done","stateStartedAt":1797898708458},"stateStartedAt":1797898708458,"updatedAt":1797898708458,"agentWait":null},
		{"address":"term_claude","agentType":"claude","state":"working","prompt":"You are","lastAssistantMessage":null,"interrupted":false,"mainAgent":{"state":"working","stateStartedAt":1797898665904},"stateStartedAt":1797898665904,"updatedAt":1797898687497,"agentWait":null},
		{"address":"term_stopped","agentType":"claude","state":"done","prompt":"You are","lastAssistantMessage":null,"interrupted":true,"stateStartedAt":1797898665904,"updatedAt":1797898687497,"agentWait":null},
		{"address":"term_failed","agentType":"antigravity","state":"done","prompt":"You are","lastAssistantMessage":null,"mainAgent":{"state":"done","outcome":"failure"},"stateStartedAt":1797898665904,"updatedAt":1797898687497,"agentWait":null}
	]}]`
	for _, truncated := range []bool{false, true} {
		fake := &orcaFakeRunner{
			workerOut: []byte(workers), taskOut: []byte(orcaTaskListJSON),
			psOut: []byte(fmt.Sprintf(`{"ok":true,"result":{"truncated":%v,%s}}`, truncated, agents)),
		}
		patch, err := NewOrca(Config{Run: fake.run}).Collect(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		if !patch.OrcaAll {
			t.Error("OrcaAll = false for a listing of every run")
		}
		want := map[string]bool{"opened": false, "ended": true, "claude": false, "stopped": true, "failed": true, "gone": false}
		for _, w := range patch.Orca {
			if w.TurnSeen != want[w.DispatchID] {
				t.Errorf("%s: TurnSeen = %v", w.DispatchID, w.TurnSeen)
			}
			if read := w.DispatchID != "gone" || !truncated; w.ActivityRead != read {
				t.Errorf("truncated=%v, %s: ActivityRead = %v, want %v", truncated, w.DispatchID, w.ActivityRead, read)
			}
			if w.TerminalListed != (w.DispatchID != "gone") {
				t.Errorf("%s: TerminalListed = %v", w.DispatchID, w.TerminalListed)
			}
		}
	}
}

// Without --run Orca still lists one run only when the terminal is bound to it.
func TestOrcaCollectSaysWhetherEveryRunIsListed(t *testing.T) {
	for _, tt := range []struct {
		scope, run string
		want       bool
	}{{"all", "", true}, {"bound", "", false}, {"flag", "run_1", false}, {"", "", false}} {
		fake := newOrcaFakeRunner()
		fake.workerOut = []byte(`{"ok":true,"result":{"workers":[],"scope":{"source":"` + tt.scope + `"}}}`)
		patch, err := NewOrca(Config{OrcaRun: tt.run, Run: fake.run}).Collect(context.Background())
		if err != nil || patch.OrcaAll != tt.want {
			t.Errorf("scope %q, run %q: OrcaAll = %v, err = %v; want %v", tt.scope, tt.run, patch.OrcaAll, err, tt.want)
		}
	}
}

// While the worker listing fails, nobody takes the answer about the terminals.
// The first run after the outage must ask again: by the old answer every busy
// worker would be silent since the outage began.
func TestOrcaCollectAsksAgainAfterAnOutage(t *testing.T) {
	base := time.Now().UTC().Truncate(time.Second)
	var down atomic.Bool
	var lastStep, asked atomic.Int64
	run := func(_ context.Context, _ string, args ...string) ([]byte, error) {
		switch args[1] {
		case "ps":
			defer asked.Add(1)
			return []byte(fmt.Sprintf(`{"ok":true,"result":{"worktrees":[{"agents":[{"address":"term_1","state":"working","stateStartedAt":%d,"updatedAt":%d}]}]}}`,
				base.UnixMilli(), lastStep.Load())), nil
		case "worker-list":
			if down.Load() {
				return nil, errors.New("orca is not running")
			}
			return []byte(orcaWorkerListJSON), nil
		}
		return []byte(orcaTaskListJSON), nil
	}
	o := NewOrca(Config{Run: run})
	if o.extraKeep < o.Interval() || o.extraKeep > 2*o.Interval() {
		t.Errorf("extraKeep = %v; want about one interval", o.extraKeep)
	}
	o.extraGrace, o.extraKeep = 5*time.Second, 50*time.Millisecond
	s := store.New(nil)
	poll := func(at time.Time) model.Agent {
		patch, err := o.Collect(context.Background())
		s.Apply(patch, err, o.Interval(), at)
		for _, a := range s.Snapshot(at).Agents {
			if a.ID == "ctx_1" {
				return a
			}
		}
		t.Fatal("ctx_1 is not in the snapshot")
		return model.Agent{}
	}

	lastStep.Store(base.UnixMilli())
	poll(base)
	down.Store(true)
	poll(base.Add(5 * time.Second)) // its activity answer stays behind
	for deadline := time.Now().Add(5 * time.Second); asked.Load() < 2 && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(4 * o.extraKeep)
	back := base.Add(15 * time.Minute)
	lastStep.Store(back.UnixMilli())
	if a := poll(back); a.Stuck {
		t.Errorf("during the outage: stuck = %q", a.StuckReason)
	}
	time.Sleep(4 * o.extraKeep)
	down.Store(false)
	a := poll(back.Add(5 * time.Second))
	if a.Stuck || a.ActivityOld || !a.LastActivity.Equal(back) {
		t.Errorf("first run after the outage: stuck = %q, old = %v, last activity %v; want a fresh answer", a.StuckReason, a.ActivityOld, a.LastActivity)
	}
}

// A worker listing of many pages must not use up the time of the other two,
// and when one of them does not answer in its own time, the snapshot says so.
func TestOrcaCollectSlowWorkerListingLeavesTheExtrasTheirTime(t *testing.T) {
	for _, answers := range []bool{true, false} {
		listed := make(chan struct{})
		run := func(ctx context.Context, _ string, args ...string) ([]byte, error) {
			if args[1] == "worker-list" {
				time.Sleep(150 * time.Millisecond)
				close(listed)
				return []byte(orcaWorkerListJSON), nil
			}
			ready := listed
			if !answers && args[1] == "ps" {
				ready = nil // never
			}
			select {
			case <-ready:
			case <-ctx.Done():
				return nil, errors.New("signal: killed")
			}
			if args[1] == "ps" {
				return []byte(orcaWorktreePsJSON), nil
			}
			return []byte(orcaTaskListJSON), nil
		}
		o := NewOrca(Config{Run: run})
		o.extraTimeout, o.extraGrace = 50*time.Millisecond, 5*time.Second
		patch, err := o.Collect(context.Background())
		if err != nil || len(patch.Orca) != 3 {
			t.Fatalf("rows = %d, err = %v", len(patch.Orca), err)
		}
		if w := patch.Orca[0]; w.Title == "" || w.ActivityRead != answers || (patch.OrcaActivityError == "") != answers {
			t.Errorf("answers=%v: title %q, activity read %v, error %q", answers, w.Title, w.ActivityRead, patch.OrcaActivityError)
		}
		s, now := store.New(nil), time.Now()
		s.Apply(patch, nil, o.Interval(), now)
		said := false
		for _, att := range s.Snapshot(now.Add(3 * o.Interval())).Attention {
			said = said || strings.Contains(att.Text, "stuck workers may be missed: orca worktree ps: no answer in 50ms")
		}
		if said == answers {
			t.Errorf("answers=%v: the snapshot says that the activity is missing: %v", answers, said)
		}
	}
}

// orcaSlowPs is a runner whose `worktree ps` calls are answered one by one, by
// the test; the other listings answer at once.
type orcaSlowPs struct {
	calls   chan chan string // one entry per running call
	workers func()           // called during the worker listing, when set
}

func (r *orcaSlowPs) run(ctx context.Context, _ string, args ...string) ([]byte, error) {
	switch args[1] {
	case "ps":
		answer := make(chan string, 1)
		r.calls <- answer
		select {
		case out := <-answer:
			return []byte(out), nil
		case <-ctx.Done():
			return nil, errors.New("signal: killed")
		}
	case "worker-list":
		if r.workers != nil {
			r.workers()
		}
		return []byte(orcaWorkerListJSON), nil
	}
	return []byte(orcaTaskListJSON), nil
}

const orcaEmptyPsJSON = `{"ok":true,"result":{"worktrees":[]}}`

// waitAnswered waits until the listing left behind by a run has its answer.
func waitAnswered(t *testing.T, e *extraSource) {
	t.Helper()
	for deadline := time.Now().Add(5 * time.Second); len(e.running.reply) == 0; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the listing was not answered")
		}
	}
}

// A listing left over from the run before has its time from the end of the
// worker listing of the run that uses it, once; after that it ends even when no
// run ever waits long enough.
func TestOrcaCollectLeftoverListingGetsTheTimeOfItsRun(t *testing.T) {
	const limit = 300 * time.Millisecond
	fake := &orcaSlowPs{calls: make(chan chan string, 10)}
	o := NewOrca(Config{Run: fake.run})
	o.extraTimeout, o.extraGrace = limit, time.Millisecond
	collect := func() model.Patch {
		t.Helper()
		patch, err := o.Collect(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return patch
	}
	collect()
	first := <-fake.calls
	left := o.activity.running

	// The next worker listing alone takes longer than the limit of the run before.
	fake.workers = func() { time.Sleep(2 * limit) }
	collect()
	if o.activity.running != left || len(left.reply) != 0 {
		t.Fatal("the listing was ended by the limit of the run before")
	}
	first <- orcaWorktreePsJSON
	waitAnswered(t, &o.activity)
	if r, _ := left.answer(); r.err != nil {
		t.Fatalf("answer = %v, want the activity", r.err)
	}

	// One that never answers is not kept alive by run after run.
	o.activity.running = nil
	fake.workers = nil
	collect()
	collect()
	fake.workers = func() { time.Sleep(2 * limit) }
	if patch := collect(); !strings.Contains(patch.OrcaActivityError, "no answer in 300ms") {
		t.Errorf("activity error = %q; a listing that never answers was given time for a third run", patch.OrcaActivityError)
	}
}

// When the activity is late in every run, each run falls back on the answer of
// the run before, so what is known does not come and go. Such an answer does not
// show that a terminal is missing; a later one of its own run does.
func TestOrcaCollectFallsBackOnTheLateAnswer(t *testing.T) {
	fake := &orcaSlowPs{calls: make(chan chan string, 10)}
	o := NewOrca(Config{Run: fake.run})
	o.extraTimeout, o.extraGrace = time.Minute, time.Millisecond
	run := func() model.OrcaWorker {
		t.Helper()
		patch, err := o.Collect(context.Background())
		if err != nil {
			t.Fatal(err)
		}
		return patch.Orca[0]
	}
	late := func(out string) {
		t.Helper()
		(<-fake.calls) <- out
		waitAnswered(t, &o.activity)
	}
	if w := run(); w.ActivityRead {
		t.Fatalf("first run: %+v, want no activity yet", w)
	}
	for i := 0; i < 3; i++ {
		late(orcaWorktreePsJSON)
		if w := run(); !w.ActivityRead || !w.TerminalListed || w.AgentState != "working" {
			t.Errorf("late run %d: %+v, want the activity of the run before", i, w)
		}
	}
	late(orcaEmptyPsJSON)
	if w := run(); w.ActivityRead || w.TerminalListed {
		t.Errorf("a late answer without the terminal: %+v, want not known", w)
	}
	late(orcaWorktreePsJSON)
	o.extraGrace = 5 * time.Second
	go func() { (<-fake.calls) <- orcaEmptyPsJSON }()
	if w := run(); !w.ActivityRead || w.TerminalListed {
		t.Errorf("an answer of this run without the terminal: %+v, want read and not listed", w)
	}
}

// The patch names the scope of the listing.
func TestOrcaCollectNamesTheScope(t *testing.T) {
	for _, tt := range []struct{ source, run, want string }{
		{"all", "", "all"}, {"bound", "", "bound"}, {"flag", "run_x", "flag"}, {"", "run_x", "flag"}, {"", "", ""},
	} {
		fake := &orcaFakeRunner{
			workerOut: []byte(`{"ok":true,"result":{"scope":{"source":"` + tt.source + `"},"workers":[]}}`),
			taskOut:   []byte(orcaTaskListJSON), psOut: []byte(orcaWorktreePsJSON),
		}
		patch, err := NewOrca(Config{Run: fake.run, OrcaRun: tt.run}).Collect(context.Background())
		if err != nil || patch.OrcaScope != tt.want || patch.OrcaAll != (tt.want == "all") {
			t.Errorf("source %q, run %q: scope = %q, all = %v, err = %v", tt.source, tt.run, patch.OrcaScope, patch.OrcaAll, err)
		}
		// When Orca names no scope and no run, the run is the one it was asked for.
		if tt.source == "" && patch.OrcaScopeRun != tt.run {
			t.Errorf("source %q, run %q: scope run = %q", tt.source, tt.run, patch.OrcaScopeRun)
		}
	}
}

// Orca knows best which run it listed: that it names no source does not matter.
func TestOrcaCollectKeepsTheRunOrcaNames(t *testing.T) {
	fake := &orcaFakeRunner{
		workerOut: []byte(`{"ok":true,"result":{"scope":{"run":"run_full"},"workers":[]}}`),
		taskOut:   []byte(orcaTaskListJSON), psOut: []byte(orcaWorktreePsJSON),
	}
	patch, err := NewOrca(Config{Run: fake.run, OrcaRun: "run_x"}).Collect(context.Background())
	if err != nil || patch.OrcaScope != "flag" || patch.OrcaScopeRun != "run_full" || patch.OrcaAll {
		t.Errorf("scope = %q %q, all = %v, err = %v; want the run that Orca names", patch.OrcaScope, patch.OrcaScopeRun, patch.OrcaAll, err)
	}
}

// A listing covers what all of its pages cover, not what the last one does.
func TestOrcaCollectTakesTheScopeOfAllPages(t *testing.T) {
	const flagA, bound, flag = `{"source":"flag","run":"a"}`, `{"source":"bound"}`, `{"source":"flag"}`
	const all, runA, runB, none = `{"source":"all"}`, `{"source":"bound","run":"a"}`, `{"source":"bound","run":"b"}`, `{}`
	for _, tt := range []struct {
		pages []string
		want  string
		run   string
	}{
		{[]string{all, all, all}, "all", ""},
		{[]string{runA, runA}, "bound", "a"},
		{[]string{all, runA}, "mixed", ""},
		{[]string{runA, all}, "mixed", ""},
		{[]string{all, runA, all}, "mixed", ""},
		{[]string{none, all}, "mixed", ""},
		{[]string{runA, runB}, "mixed", ""},
		{[]string{runA, flagA}, "bound", "a"}, // the same run, however Orca came to list it
		{[]string{flagA, runA, flagA}, "flag", "a"},
		{[]string{flagA, runB}, "mixed", ""},
		{[]string{bound, flag}, "mixed", ""}, // they may be two runs
		{[]string{none, none}, "", ""},
	} {
		run := func(_ context.Context, _ string, args ...string) ([]byte, error) {
			switch args[1] {
			case "ps":
				return []byte(orcaEmptyPsJSON), nil
			case "task-list":
				return []byte(orcaTaskListJSON), nil
			}
			page := 0
			if args[len(args)-2] == "--cursor" {
				if _, err := fmt.Sscanf(args[len(args)-1], "page-%d", &page); err != nil {
					return nil, err
				}
			}
			next := ""
			if page+1 < len(tt.pages) {
				next = fmt.Sprintf("page-%d", page+1)
			}
			return []byte(fmt.Sprintf(`{"ok":true,"result":{"scope":%s,"workers":[],"nextCursor":%q}}`, tt.pages[page], next)), nil
		}
		patch, err := NewOrca(Config{Run: run}).Collect(context.Background())
		if err != nil || patch.OrcaScope != tt.want || patch.OrcaScopeRun != tt.run || patch.OrcaAll != (tt.want == "all") {
			t.Errorf("pages %v: scope = %q %q, all = %v, err = %v; want %q %q", tt.pages, patch.OrcaScope, patch.OrcaScopeRun, patch.OrcaAll, err, tt.want, tt.run)
		}
	}
}
