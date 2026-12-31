//go:build !windows

package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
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
