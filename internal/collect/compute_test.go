package collect

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/xphox2/orca-mission-control/internal/model"
)

var _ Collector = (*Compute)(nil)

const statusCommand = "rack-status"

// statusRunner answers the status command with canned output and records the
// calls. It never starts a process.
type statusRunner struct {
	out   string
	err   error
	calls []statusCall
}

type statusCall struct {
	name string
	args []string
	ctx  context.Context
}

func (r *statusRunner) run(ctx context.Context, name string, args ...string) ([]byte, error) {
	r.calls = append(r.calls, statusCall{name: name, args: append([]string(nil), args...), ctx: ctx})
	if r.err != nil {
		return nil, r.err
	}
	return []byte(r.out), nil
}

func (r *statusRunner) collector() *Compute {
	return NewCompute(Config{Run: r.run, ComputeCommand: statusCommand})
}

func TestComputeNameAndInterval(t *testing.T) {
	c := NewCompute(Config{})
	if got := c.Name(); got != "compute" {
		t.Errorf("Name() = %q, want %q", got, "compute")
	}
	if got := c.Interval(); got != 3*time.Minute {
		t.Errorf("Interval() = %v, want %v", got, 3*time.Minute)
	}
}

func TestComputeReadsModeAndModel(t *testing.T) {
	tests := []struct {
		name, out, wantMode, wantModel string
	}{
		{"two lines", "mode: day\nmodel: coder-32b\n", "day", "coder-32b"},
		{"the other order, no newline at the end", "model: coder-32b\nmode: day", "day", "coder-32b"},
		{"the whole line is the text", "mode: two small models\nmodel: coder-32b (4 bit): fast\n", "two small models", "coder-32b (4 bit): fast"},
		{"letter case, spaces and Windows line ends", "\r\n  MODE :  day \r\nModel:coder-32b\r\n", "day", "coder-32b"},
		{"other lines are ignored", "rack status\nuptime: 3 days\nmode: day\nlast model: writer-7b\nmodel: coder-32b\nok\n", "day", "coder-32b"},
		{"the first of each counts", "mode: day\nmodel: coder-32b\nmode: night\nmodel: writer-7b\n", "day", "coder-32b"},
		{"an empty first mode counts too", "mode:\nmode: day\nmodel: coder-32b\n", "", "coder-32b"},
		{"an empty first model counts too", "mode: day\nmodel:  \nmodel: coder-32b\n", "day", ""},
		{"only a model", "model: coder-32b\n", "", "coder-32b"},
		{"only a mode", "mode: off\nmodel:\n", "off", ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &statusRunner{out: tt.out}
			patch, err := r.collector().Collect(context.Background())
			if err != nil {
				t.Fatalf("Collect: %v", err)
			}
			if patch.Source != "compute" {
				t.Errorf("Source = %q, want %q", patch.Source, "compute")
			}
			// Mode and model only: the store adds slots and context.
			want := model.ComputeView{Mode: tt.wantMode, Model: tt.wantModel}
			if patch.Compute == nil || *patch.Compute != want {
				t.Errorf("Compute = %+v, want %+v", patch.Compute, want)
			}
			if patch.Events != nil || patch.Orca != nil || patch.Tracker != nil || patch.Pipeline != nil || patch.Locks != nil {
				t.Errorf("the patch must fill only Compute, got %+v", patch)
			}
		})
	}
}

// The command runs as configured, without arguments and with the deadline of
// the caller.
func TestComputeRunsTheConfiguredCommand(t *testing.T) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	r := &statusRunner{out: "mode: day\n"}
	if _, err := r.collector().Collect(ctx); err != nil {
		t.Fatalf("Collect: %v", err)
	}
	if len(r.calls) != 1 {
		t.Fatalf("the runner was called %d times, want once", len(r.calls))
	}
	if call := r.calls[0]; call.name != statusCommand || len(call.args) != 0 || call.ctx != ctx {
		t.Errorf("call = %q %v, want %q without arguments and with the caller's context", call.name, call.args, statusCommand)
	}
}

// The command is started as it is written, never through a shell, and what it
// prints is text: neither the name nor the output can start anything else.
func TestComputeCommandIsNotAShellLine(t *testing.T) {
	dir := t.TempDir()
	made := filepath.Join(dir, "made")
	script := filepath.Join(dir, "rack-status")
	text := "$(touch " + made + ") `touch " + made + "`; touch " + made
	if err := os.WriteFile(script, []byte("#!/bin/sh\ncat <<'END'\nmode: "+text+"\nmodel: <b>x</b>\nEND\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	patch, err := NewCompute(Config{Run: ExecRunner, ComputeCommand: script}).Collect(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if want := (model.ComputeView{Mode: text, Model: "<b>x</b>"}); *patch.Compute != want {
		t.Errorf("Compute = %+v, want %+v", *patch.Compute, want)
	}
	for _, cmd := range []string{script + "; touch " + made, script + " && touch " + made, "touch " + made, "$(touch " + made + ")"} {
		if _, err := NewCompute(Config{Run: ExecRunner, ComputeCommand: cmd}).Collect(context.Background()); err == nil {
			t.Errorf("%q ran, want an error: there is no program of that name", cmd)
		}
	}
	if _, err := os.Stat(made); err == nil {
		t.Error("something ran through a shell")
	}
}

// A command that hangs ends at the deadline of the caller.
func TestComputeCommandEndsAtTheDeadline(t *testing.T) {
	script := filepath.Join(t.TempDir(), "rack-status")
	if err := os.WriteFile(script, []byte("#!/bin/sh\necho 'mode: day'\nexec sleep 60\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	start := time.Now()
	patch, err := NewCompute(Config{Run: ExecRunner, ComputeCommand: script}).Collect(ctx)
	if err == nil || patch.Compute != nil {
		t.Errorf("patch = %+v, error = %v; want an error and no view", patch, err)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("the command ran for %s", took)
	}
}

// Without a status command nothing runs and nothing is wrong.
func TestComputeWithoutACommand(t *testing.T) {
	for _, cmd := range []string{"", "  "} {
		r := &statusRunner{out: "mode: day\n"}
		patch, err := NewCompute(Config{Run: r.run, ComputeCommand: cmd}).Collect(context.Background())
		if err != nil {
			t.Errorf("command %q: %v, want no error", cmd, err)
		}
		if len(r.calls) != 0 {
			t.Errorf("command %q: ran %v, want no command at all", cmd, r.calls)
		}
		if patch.Source != "compute" || patch.Compute != nil {
			t.Errorf("command %q: patch = %+v, want an empty one", cmd, patch)
		}
	}
}

func TestComputeRejectsOtherOutput(t *testing.T) {
	for name, out := range map[string]string{
		"empty":           "",
		"blank":           "\n \n",
		"names, no text":  "mode:\nmodel:  \n",
		"text too late":   "mode:\nmodel:\nmode: day\nmodel: coder-32b\n",
		"another format":  "rack mode: day\nserving = coder-32b\n",
		"an error report": "rack is not reachable\n",
	} {
		t.Run(name, func(t *testing.T) {
			r := &statusRunner{out: out}
			patch, err := r.collector().Collect(context.Background())
			if err == nil || !strings.Contains(err.Error(), statusCommand) || !strings.Contains(err.Error(), "mode: <text>") {
				t.Fatalf("error = %v, want one that names the command and the format", err)
			}
			if patch.Source != "compute" || patch.Compute != nil {
				t.Errorf("patch = %+v, want the source and no view", patch)
			}
		})
	}
}

func TestComputeReportsRunnerError(t *testing.T) {
	tests := []struct {
		name    string
		err     error
		wantSub string
	}{
		{"command not found", &exec.Error{Name: statusCommand, Err: exec.ErrNotFound}, "executable file not found"},
		{"command failed", errors.New("exit status 1"), statusCommand + ": exit status 1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := &statusRunner{err: tt.err}
			patch, err := r.collector().Collect(context.Background())
			if !errors.Is(err, tt.err) || !strings.Contains(err.Error(), tt.wantSub) {
				t.Fatalf("error = %v, want %q around the original", err, tt.wantSub)
			}
			if patch.Compute != nil {
				t.Errorf("a failed run must not carry a view, got %+v", patch.Compute)
			}
		})
	}
}

func TestComputeWithoutRunner(t *testing.T) {
	patch, err := NewCompute(Config{ComputeCommand: statusCommand}).Collect(context.Background())
	if err == nil {
		t.Fatal("no runner and no error")
	}
	if patch.Source != "compute" {
		t.Errorf("Source = %q, want %q", patch.Source, "compute")
	}
}
