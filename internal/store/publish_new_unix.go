//go:build !windows

package store

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"slices"

	"golang.org/x/sys/unix"
)

// errNoRenameNew reports a system that cannot rename without the chance to replace.
var errNoRenameNew = errors.New("this disk cannot rename without replacing")

// publishNew renames from to to, and never replaces anything: it is fs.ErrExist when to exists.
func publishNew(from, to string) error {
	err := renameNew(from, to)
	if errors.Is(err, errNoRenameNew) {
		return publishWithoutRenameNew(from, to)
	}
	if err != nil {
		return renameError(from, to, err)
	}
	return nil
}

// publishOnce is publishNew: only Windows refuses a rename because a file is open, and tries again.
func publishOnce(from, to string) error { return publishNew(from, to) }

// publishWithoutRenameNew is publishNew for a disk with no operation for it. A file is linked to
// its new name, which fails when the name is taken, and then loses the old one. A plain rename
// of a folder replaces nothing but an empty folder: over a file or a folder with anything in it,
// it fails. A file on a disk without links either is an error, and stays where it is.
func publishWithoutRenameNew(from, to string) error {
	info, err := os.Lstat(from)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		if err := os.Link(from, to); errors.Is(err, fs.ErrExist) {
			return err
		} else if err != nil {
			return fmt.Errorf("this disk cannot save a file without the chance of replacing another. Copy the folder to another disk and open it there: %w", err)
		}
		return dropName(from, to)
	}
	if _, err := os.Lstat(to); !errors.Is(err, fs.ErrNotExist) {
		return errors.Join(err, renameError(from, to, fs.ErrExist))
	}
	if err := unix.Rename(from, to); err != nil {
		if errors.Is(err, unix.ENOTDIR) {
			err = fs.ErrExist
		}
		return renameError(from, to, err)
	}
	return nil
}

// renameFree is publishNew for a save, which has to work on every disk. A disk that can neither
// rename without replacing nor link, such as exFAT on a Mac, gets a look and then a plain rename: a
// file that another program makes between the two is replaced there.
func renameFree(from, to string) error {
	err := renameNew(from, to)
	if !errors.Is(err, errNoRenameNew) {
		if err != nil {
			return renameError(from, to, err)
		}
		return nil
	}
	return renameWithALook(from, to)
}

func renameWithALook(from, to string) error {
	if info, err := os.Lstat(from); err != nil {
		return err
	} else if info.Mode().IsRegular() { // a link would be followed on some systems
		if err := os.Link(from, to); err == nil {
			_ = os.Remove(from) // the file has its new name, whatever becomes of the old one
			return nil
		} else if !noLinks(err) {
			return err
		}
	}
	if _, err := os.Lstat(to); !errors.Is(err, fs.ErrNotExist) {
		return errors.Join(err, renameError(from, to, fs.ErrExist))
	}
	return os.Rename(from, to)
}

// noLinks reports the failure to link of a disk that has no links. Linux gives EPERM for that.
func noLinks(err error) bool {
	return slices.ContainsFunc([]error{unix.EPERM, unix.ENOTSUP, unix.EOPNOTSUPP, unix.ENOSYS}, func(e error) bool { return errors.Is(err, e) })
}

func renameError(from, to string, err error) error {
	return &os.LinkError{Op: "rename", Old: from, New: to, Err: err}
}
