//go:build linux || darwin

package store

import (
	"errors"
	"os"
	"syscall"
)

// openOwn opens the lock file itself, never through a link, and without waiting should a
// pipe be in its place.
const openOwn = syscall.O_NOFOLLOW | syscall.O_NONBLOCK

// tryLock asks for the system's lock on f without waiting. The lock belongs to the open
// file, so it keeps out another Store in this process as well as another process.
func tryLock(f *os.File) error {
	for {
		err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		switch {
		case errors.Is(err, syscall.EINTR):
			continue
		case errors.Is(err, syscall.EWOULDBLOCK):
			return errLockHeld
		case errors.Is(err, errors.ErrUnsupported):
			return errNoLocks
		}
		return err
	}
}

func unlock(f *os.File) error { return syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }

// openElsewhere is never so here: an open file keeps no one from opening it.
func openElsewhere(error) bool { return false }
