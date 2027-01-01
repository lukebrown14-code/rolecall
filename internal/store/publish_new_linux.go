package store

import (
	"errors"

	"golang.org/x/sys/unix"
)

// renameNew renames from to to in one operation that fails when to exists. A kernel or file
// system without it, as some network and FUSE ones are, gives errNoRenameNew.
func renameNew(from, to string) error {
	return renameAs(from, to, unix.RENAME_NOREPLACE, errNoRenameNew)
}

// swapNames makes each of two names the other's file, in one operation, so neither is ever without
// one. A kernel or file system without it gives errNoSwap.
func swapNames(a, b string) error { return renameAs(a, b, unix.RENAME_EXCHANGE, errNoSwap) }

// renameAs renames as flags say. missing is the error for a system without that.
func renameAs(from, to string, flags uint, missing error) error {
	err := unix.Renameat2(unix.AT_FDCWD, from, unix.AT_FDCWD, to, flags)
	if errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOTSUP) {
		return missing
	}
	return err
}
