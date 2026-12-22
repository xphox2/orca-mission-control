//go:build !(linux || darwin || dragonfly || freebsd || netbsd || openbsd || illumos)

package eventlog

import "os"

// The systems without flock get no lock at all. The write of a line is still
// a single write on a file opened with O_APPEND, so lines never interleave;
// what is missing is the promise that no other writer is at work while the
// last line of the log is looked at.
const (
	lockExclusive = 0
	lockReleased  = 0
)

// flock does nothing on a system without flock.
func flock(f *os.File, how int) error { return nil }

// unlock does nothing on a system without flock.
func unlock(f *os.File) {}
