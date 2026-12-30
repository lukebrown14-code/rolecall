//go:build linux || darwin

package store

import (
	"errors"
	"os"
	"path/filepath"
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

// openPlace is the way to the first place in line for lock: try takes it without waiting, and
// leave gives it up. It is the system's lock on the Workspace folder, so it adds no file.
// Where the folder cannot be opened there is no line, and try takes a place at once.
func openPlace(lock *os.File) (try func() error, leave func()) {
	// Only a folder is opened, and without waiting: a pipe put in its place would otherwise
	// hold the writer past its time limit.
	folder, err := os.OpenFile(filepath.Dir(lock.Name()), os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return func() error { return nil }, func() {}
	}
	return func() error { return tryLock(folder) }, func() {
		// Unlocked before it is closed, as for the lock.
		_ = unlock(folder)
		_ = folder.Close()
	}
}

// openElsewhere is never so here: an open file keeps no one from opening it.
func openElsewhere(error) bool { return false }
