package store

import (
	"os"
	"path/filepath"
	"testing"
)

// Without pinned, Windows takes the replacement for the file that was looked at.
func TestAPinnedFileIsNotWhatReplacesIt(t *testing.T) {
	dir := t.TempDir()
	path, other := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	for _, p := range []string{path, other} {
		if err := os.WriteFile(p, []byte("x"), privateFileMode); err != nil {
			t.Fatal(err)
		}
	}
	info, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	was := pinned(info)
	if err := os.Rename(other, path); err != nil {
		t.Fatal(err)
	}
	now, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(was, now) {
		t.Error("the replacement passes for the file replaced")
	}
}
