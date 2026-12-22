//go:build !(linux || darwin || dragonfly || freebsd || netbsd || openbsd || illumos)

package editorlock

import (
	"testing"
	"time"

	"github.com/xphox2/orca-mission-control/internal/model"
)

// Without file locks an acquire must fail instead of promising exclusion. On
// the Mac it runs under Node:
//
//	GOOS=js GOARCH=wasm go test -exec="$(go env GOROOT)/lib/wasm/go_js_wasm_exec" -run WithoutFlock ./internal/editorlock
func TestAcquireWithoutFlockFails(t *testing.T) {
	dir := t.TempDir()
	_, err := Acquire(dir, Request{Name: model.LockEditor, AgentID: "a", TTL: time.Minute}, time.Now())
	if err == nil {
		t.Fatal("a lock was taken on a system that cannot exclude a second taker")
	}
	if st, err := ReadRaw(dir, model.LockEditor); err != nil || st != nil {
		t.Errorf("the refused acquire left a lock: %+v, %v", st, err)
	}
}
