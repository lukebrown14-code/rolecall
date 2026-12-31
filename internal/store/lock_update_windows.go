package store

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

func lockUpdateUse(file *os.File, updating bool) error {
	flags := uint32(windows.LOCKFILE_FAIL_IMMEDIATELY)
	if updating {
		flags |= windows.LOCKFILE_EXCLUSIVE_LOCK
	}
	err := windows.LockFileEx(windows.Handle(file.Fd()), flags, 0, 1, 0, &windows.Overlapped{OffsetHigh: lockedByte})
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return ErrUpdateInUse
	}
	return err
}
