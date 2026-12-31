package store

import (
	"os"

	"golang.org/x/sys/windows"
)

// publishNew renames from to to, and never replaces anything: it is fs.ErrExist when to exists.
// Without its replace flag, MoveFileEx does just that on every file system.
// Windows moves no folder while anything in it is open, as an antivirus program has what was just
// written, so it is tried again for a while.
func publishNew(from, to string) error {
	return whileInUse(func() error { return publishOnce(from, to) })
}

// swapNames is not on Windows. ReplaceFileW can keep the file it replaces under a backup name, but it
// makes two renames too: its error ERROR_UNABLE_TO_MOVE_REPLACEMENT_2 is a stop between them, with no
// file under the name. It also gives the new file the old one's access list and streams. A rename that
// replaces is one step, but the file it replaces is gone.
func swapNames(string, string) error { return errNoSwap }

// renameFree is publishNew: Windows can do it on every disk.
func renameFree(from, to string) error { return publishNew(from, to) }

// publishOnce is publishNew for what can wait for another day: it gives up at once when anything
// in from is open.
func publishOnce(from, to string) error {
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
