package store

import (
	"os"

	"golang.org/x/sys/windows"
)

// publishNew renames from to to, and never replaces anything: it is fs.ErrExist when to exists.
// Without its replace flag, MoveFileEx does just that on every file system.
func publishNew(from, to string) error {
	old, err := windows.UTF16PtrFromString(from)
	if err != nil {
		return err
	}
	name, err := windows.UTF16PtrFromString(to)
	if err != nil {
		return err
	}
	if err := windows.MoveFileEx(old, name, windows.MOVEFILE_WRITE_THROUGH); err != nil {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
	}
	return nil
}
