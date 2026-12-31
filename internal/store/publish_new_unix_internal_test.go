//go:build !windows

package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"

	"golang.org/x/sys/unix"
)

// A disk that cannot rename without replacing still takes a save, and still replaces nothing.
func TestARenameWithALookReplacesNothing(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	from, to := filepath.Join(dir, "from"), filepath.Join(dir, "to")
	if err := errors.Join(os.WriteFile(from, []byte("new"), privateFileMode), os.WriteFile(to, []byte("theirs"), privateFileMode)); err != nil {
		t.Fatal(err)
	}
	if err := renameWithALook(from, to); !errors.Is(err, fs.ErrExist) {
		t.Errorf("over a file: %v, want ErrExist", err)
	}
	holdsText(t, from, "new")
	holdsText(t, to, "theirs")
	if err := errors.Join(os.Remove(to), renameWithALook(from, to)); err != nil {
		t.Fatal(err)
	}
	holdsText(t, to, "new")
	if _, err := os.Lstat(from); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the old name: %v, want it gone", err)
	}
	if err := errors.Join(os.Mkdir(from, privateDirMode), os.Remove(to), renameWithALook(from, to)); err != nil {
		t.Errorf("a folder: %v", err)
	}
}

// Once a file has its new name it is saved, whatever becomes of the old one.
func TestALinkedFileIsSavedThoughItsOldNameStays(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root can change every folder")
	}
	dir := t.TempDir()
	hold := filepath.Join(dir, "hold")
	from, to := filepath.Join(hold, "a"), filepath.Join(dir, "a")
	const readOnly = 0o500
	if err := errors.Join(os.Mkdir(hold, privateDirMode), os.WriteFile(from, []byte("new"), privateFileMode), os.Chmod(hold, readOnly)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(hold, privateDirMode) })
	if err := renameWithALook(from, to); err != nil {
		t.Errorf("renameWithALook = %v, though the file has its name", err)
	}
	holdsText(t, to, "new")
}

// Only a disk without links gets a rename that could replace. Any other failure is one.
func TestOnlyADiskWithoutLinksIsRenamedOn(t *testing.T) {
	t.Parallel()
	for err, want := range map[error]bool{unix.EPERM: true, unix.ENOTSUP: true, unix.ENOSYS: true, unix.EACCES: false, unix.EIO: false, unix.ENOSPC: false, unix.EMLINK: false} {
		if got := noLinks(&os.LinkError{Op: "link", Err: err}); got != want {
			t.Errorf("noLinks(%v) = %v", err, got)
		}
	}
}
