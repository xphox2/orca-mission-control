//go:build linux || darwin || dragonfly || freebsd || netbsd || openbsd || illumos

package editorlock

import (
	"os"
	"syscall"
)

// The lock that keeps two acquirers out of the same lock file. It is taken
// for the whole read-modify-write: the read of the lock, the decision and
// the write that follows must not be disturbed by another acquirer.
const (
	lockExclusive = syscall.LOCK_EX
	lockReleased  = syscall.LOCK_UN
)

// flock takes the lock on f, or gives it back.
//
// The lock belongs to the open file, so every acquirer — every process,
// every goroutine — needs its own open file to be kept out. The operating
// system gives the lock back when the file is closed, also when the process
// dies.
func flock(f *os.File, how int) error {
	var err error
	rc, cerr := f.SyscallConn()
	if cerr != nil {
		return cerr
	}
	cerr = rc.Control(func(fd uintptr) {
		err = syscall.Flock(int(fd), how)
	})
	if cerr != nil {
		return cerr
	}
	return err
}

// unlock gives the lock on f back.
func unlock(f *os.File) { _ = flock(f, lockReleased) }
