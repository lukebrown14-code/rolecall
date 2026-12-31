package store

import (
	"errors"

	"golang.org/x/sys/unix"
)

// renameNew renames from to to in one operation that fails when to exists. A file system
// without it, which APFS and HFS+ are not, gives errNoRenameNew.
func renameNew(from, to string) error { return renameAs(from, to, unix.RENAME_EXCL, errNoRenameNew) }

// swapNames makes each of two names the other's file, in one operation, so neither is ever without
// one. A file system without it, which APFS is not, gives errNoSwap.
func swapNames(a, b string) error { return renameAs(a, b, unix.RENAME_SWAP, errNoSwap) }

// renameAs renames as flags say. missing is the error for a system without that.
func renameAs(from, to string, flags uint32, missing error) error {
	err := unix.RenamexNp(from, to, flags)
	if errors.Is(err, unix.ENOSYS) || errors.Is(err, unix.EINVAL) || errors.Is(err, unix.ENOTSUP) {
		return missing
	}
	return err
}
