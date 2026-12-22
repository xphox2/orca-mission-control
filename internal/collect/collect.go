// Package collect holds the collectors that feed the Mission Control store.
// Each collector lives in its own file; this file is what they share.
package collect

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"time"

	"github.com/xphox2/orca-mission-control/internal/model"
)

// Collector gathers one kind of data. Collect is called every Interval by the
// server; it must return within the context deadline, or at most pipeDelay after
// it when a command had to be ended there, and must never change anything
// outside the process (read-only commands and file reads only).
type Collector interface {
	Name() string
	Interval() time.Duration
	Collect(ctx context.Context) (model.Patch, error)
}

// Runner runs an external command and returns its standard output. Collectors
// take a Runner so tests can substitute canned output for orca, gh, git and
// the compute status command.
type Runner func(ctx context.Context, name string, args ...string) ([]byte, error)

// ExecRunner is the Runner used in production.
func ExecRunner(ctx context.Context, name string, args ...string) ([]byte, error) {
	return output(exec.CommandContext(ctx, name, args...))
}

// pipeDelay is how long a command's output stays open after the command itself
// is gone.
const pipeDelay = time.Second

// output runs a command and returns its standard output. A child process that
// the command leaves behind may hold the output open for ever; it is closed
// after pipeDelay, so that the command ends soon after its deadline all the same.
// What a command wrote before it ended well is its answer, child or not, unless
// it is JSON that breaks off: then the child was still writing it.
func output(cmd *exec.Cmd) ([]byte, error) {
	cmd.WaitDelay = pipeDelay
	out, err := cmd.Output()
	if errors.Is(err, exec.ErrWaitDelay) {
		if breaksOff(out) {
			return out, fmt.Errorf("the output was cut short: %w", err)
		}
		err = nil
	}
	return out, err
}

// breaksOff reports whether output is JSON that stops in the middle of a line. Of
// plain text nobody can tell: a whole answer may lack its last newline as well.
func breaksOff(out []byte) bool {
	isJSON := bytes.HasPrefix(out, []byte("{")) || bytes.HasPrefix(out, []byte("["))
	return isJSON && !bytes.HasSuffix(out, []byte("\n")) && !json.Valid(out)
}

// ExecRunnerInDir is the Runner used in production for the commands that must
// run inside a given directory — `gh` has to see the checkout it asks about.
func ExecRunnerInDir(ctx context.Context, dir string, name string, args ...string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, name, args...)
	if dir != "" {
		cmd.Dir = dir
	}
	return output(cmd)
}

// Config is what the server passes to every collector constructor.
type Config struct {
	RepoDir         string // the project checkout
	EventsLog       string // path of the event log (JSON lines)
	OrcaRun         string // Orca run ID to list, or "" for all runs
	ComputeCommand  string // status command of the local compute rack, or "" for none
	TrackerOptional bool   // when true, a missing tracking/tracker.json is treated as an empty plan rather than an error
	Run             Runner
	// RunDir runs a command in a working directory. Collectors that must
	// run inside a given checkout (gh) use it; when it is nil they fall back
	// to Run, which runs in the server's working directory.
	RunDir func(ctx context.Context, dir string, name string, args ...string) ([]byte, error)
}
