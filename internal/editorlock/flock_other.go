//go:build !(linux || darwin || dragonfly || freebsd || netbsd || openbsd || illumos)

package editorlock

import (
	"errors"
	"os"
)

// Without flock nothing keeps a second acquirer out while the lock is read,
// so two could both take a free lock. Taking, beating and releasing therefore
// fail here; reading a lock works.
const (
	lockExclusive = 0
	lockReleased  = 0
)

// flock always fails: a lock that does not exclude must not look like one.
func flock(f *os.File, how int) error {
	return errors.New("file locks are not supported on this system")
}

// unlock does nothing on a system without flock.
func unlock(f *os.File) {}
