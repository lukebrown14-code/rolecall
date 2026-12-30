package store

import (
	"errors"

	"golang.org/x/sys/unix"
)

// renameNew renames from to to in one operation that fails when to exists. A kernel or file
// system without it, as some network and FUSE ones are, gives errNoRenameNew.
func renameNew(from, to string) error {
	err := unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, to, unix.RENAME_NOREPLACE)
	if errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOTSUP) {
		return errNoRenameNew
	}
	return err
}
