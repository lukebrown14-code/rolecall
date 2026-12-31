package store

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// openOwn opens the lock file itself, never what a link there leads to: the link is what is
// opened, and it is then refused for not being a regular file.
const openOwn = windows.FILE_FLAG_OPEN_REPARSE_POINT

// lockedByte is the offset, in units of 4 GiB, of the bytes that are locked. A lock on
// Windows stops others reading and writing the bytes it covers, so it is far past the end
// of any file, and the lock file can still be read and copied. Every version of Rolecall
// must lock the same byte, or they would not keep each other out.
const lockedByte = 0x7fffffff

// tryLock asks for the system's lock on f without waiting. The lock belongs to the open
// handle, so it keeps out another Store in this process as well as another process.
func tryLock(f *os.File) error { return tryByte(f, lockByte) }

// lockByte and placeByte are the bytes, counted from lockedByte, whose locks are the
// Workspace lock and the first place in line for it.
const (
	lockByte  = 0
	placeByte = 1
)

func tryByte(f *os.File, offset uint32) error {
	return lockError(windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY,
		0, 1, 0, byteAt(offset)))
}

func byteAt(offset uint32) *windows.Overlapped {
	return &windows.Overlapped{Offset: offset, OffsetHigh: lockedByte}
}

func unlockByte(f *os.File, offset uint32) error {
	return windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, byteAt(offset))
}

// openPlace is the way to the first place in line for lock: try takes it without waiting, and
// leave gives it up. leave does nothing where try never took it.
func openPlace(lock *os.File) (try func() error, leave func()) {
	return func() error { return tryByte(lock, placeByte) }, func() { _ = unlockByte(lock, placeByte) }
}

// lockError is what LockFileEx said, as await reads it. It is never errNoLocks: a disk that
// cannot lock refuses the write here.
func lockError(err error) error {
	switch {
	case errors.Is(err, windows.ERROR_LOCK_VIOLATION):
		return errLockHeld
	case errors.Is(err, windows.ERROR_NOT_SUPPORTED), errors.Is(err, windows.ERROR_CALL_NOT_IMPLEMENTED),
		errors.Is(err, windows.ERROR_INVALID_FUNCTION): // what some redirected disks answer
		return ErrCannotLock
	}
	return err
}

func unlock(f *os.File) error { return unlockByte(f, lockByte) }

// openElsewhere reports that err is from opening a file that another program has open and
// does not share, as a backup or antivirus program may for a moment.
func openElsewhere(err error) bool { return errors.Is(err, windows.ERROR_SHARING_VIOLATION) }
