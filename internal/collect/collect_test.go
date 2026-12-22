package collect

import (
	"context"
	"errors"
	"os/exec"
	"testing"
	"time"
)

// A child that a command leaves behind holds its output open. The command ends
// at its deadline all the same, and one that has ended well keeps its answer.
func TestRunnersDoNotWaitForAChildLeftBehind(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	inDir := func(ctx context.Context, name string, args ...string) ([]byte, error) {
		return ExecRunnerInDir(ctx, t.TempDir(), name, args...)
	}
	for name, run := range map[string]Runner{"ExecRunner": ExecRunner, "ExecRunnerInDir": inDir} {
		t.Run(name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
			defer cancel()
			begin := time.Now()
			if _, err := run(ctx, "sh", "-c", "sleep 8 & wait"); err == nil {
				t.Error("a command that was ended at its deadline has no error")
			}
			if took := time.Since(begin); took > 5*time.Second {
				t.Errorf("ended after %s", took)
			}

			begin = time.Now()
			out, err := run(context.Background(), "sh", "-c", "echo hello; sleep 8 &")
			if string(out) != "hello\n" || err != nil {
				t.Errorf("output = %q, err = %v; want the answer", out, err)
			}
			if took := time.Since(begin); took > 5*time.Second {
				t.Errorf("answered after %s", took)
			}
		})
	}
}

// An answer that a child was still writing when its time was over is no answer.
// Plain text without a last newline may be whole, so it is taken.
func TestOutputThatBreaksOffIsAnError(t *testing.T) {
	if _, err := exec.LookPath("sh"); err != nil {
		t.Skip("no sh")
	}
	for _, tt := range []struct {
		out string
		cut bool
	}{
		{"model: coder-32b", false},
		{`[{"number":8},`, true},
		{`{"ok":true,"result":{"workers":[`, true},
		{`{"ok":true}`, false},
		{"model: coder-32b\n", false},
		{"", false},
	} {
		out, err := ExecRunner(context.Background(), "sh", "-c", `printf %s "$1"; sleep 4 &`, "sh", tt.out)
		if string(out) != tt.out || errors.Is(err, exec.ErrWaitDelay) != tt.cut || (err != nil) != tt.cut {
			t.Errorf("%q: output = %q, err = %v; want an error: %v", tt.out, out, err, tt.cut)
		}
	}
}
