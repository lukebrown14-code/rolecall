package store

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// openOwn opens the lock file itself, never what a link there leads to: the link is what is
// opened, and it is then refused for not being a regular file.
const openOwn = windows.FILE_FLAG_OPEN_REPARSE_POINT

// lockedByte is the offset, in units of 4 GiB, of the one byte that is locked. A lock on
// Windows stops others reading and writing the bytes it covers, so it is far past the end
// of any file, and the lock file can still be read and copied. Every version of Rolecall
// must lock the same byte, or they would not keep each other out.
const lockedByte = 0x7fffffff

// tryLock asks for the system's lock on f without waiting. The lock belongs to the open
// handle, so it keeps out another Store in this process as well as another process.
//
// It never reports errNoLocks: a disk that cannot lock here refuses the write.
func tryLock(f *os.File) error {
	err := windows.LockFileEx(windows.Handle(f.Fd()), windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY,
		0, 1, 0, &windows.Overlapped{OffsetHigh: lockedByte})
	switch {
	case errors.Is(err, windows.ERROR_LOCK_VIOLATION):
		return errLockHeld
	case errors.Is(err, errors.ErrUnsupported):
		// Not passed on as it is, so that nothing takes it for a disk to write unlocked.
		return errors.New("the disk cannot lock files")
	}
	return err
}

func unlock(f *os.File) error {
	return windows.UnlockFileEx(windows.Handle(f.Fd()), 0, 1, 0, &windows.Overlapped{OffsetHigh: lockedByte})
}

// openElsewhere reports that err is from opening a file that another program has open and
// does not share, as a backup or antivirus program may for a moment.
func openElsewhere(err error) bool { return errors.Is(err, windows.ERROR_SHARING_VIOLATION) }
