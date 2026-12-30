package store

import (
	"errors"

	"golang.org/x/sys/unix"
)

// renameNew renames from to to in one operation that fails when to exists. A file system
// without it, which APFS and HFS+ are not, gives errNoRenameNew.
func renameNew(from, to string) error {
	err := unix.RenamexNp(from, to, unix.RENAME_EXCL)
	if errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOTSUP) {
		return errNoRenameNew
	}
	return err
}
