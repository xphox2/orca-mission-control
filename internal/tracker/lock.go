package tracker

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const (
	lockName = ".tracker.lock"
	lockPoll = 25 * time.Millisecond
)

// Lock takes the exclusive tracker lock for dir and returns a function that
// releases it. Many agents share one checkout; without this, two track
// commands that overlap would each load the tracker, change their own copy and
// overwrite the other's change.
//
// The lock is a file created with O_EXCL, which is atomic on every platform we
// run on. A track command holds it for milliseconds. A lock left behind by a
// killed process is never stolen automatically, because removing it could
// race with a live holder; the command times out and says how to clear it.
func Lock(dir string, wait time.Duration) (unlock func(), err error) {
	path := filepath.Join(dir, lockName)
	deadline := time.Now().Add(wait)
	for {
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
		if err == nil {
			fmt.Fprintf(f, "%d\n", os.Getpid())
			f.Close()
			return func() { os.Remove(path) }, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		if time.Now().After(deadline) {
			return nil, fmt.Errorf("timed out waiting for %s: if no track command is running, a killed one left it behind and it is safe to delete", path)
		}
		time.Sleep(lockPoll)
	}
}
