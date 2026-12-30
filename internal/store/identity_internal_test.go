package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// Without identify, Windows takes the replacement for the file that was looked at.
func TestAnIdentifiedFileIsNotWhatReplacesIt(t *testing.T) {
	dir := t.TempDir()
	path, other := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	for _, p := range []string{path, other} {
		if err := os.WriteFile(p, []byte("x"), privateFileMode); err != nil {
			t.Fatal(err)
		}
	}
	was, err := identify(path)
	if err != nil {
		t.Fatal(err)
	}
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

// A file whose identity cannot be read may not be the one that was looked up, so it stays.
func TestAFailedLookupDeletesNothing(t *testing.T) {
	s := &Store{}
	dir := t.TempDir()
	path := filepath.Join(dir, "Old.pdf")
	if err := os.WriteFile(path, []byte("x"), privateFileMode); err != nil {
		t.Fatal(err)
	}
	info, err := identify(path)
	if err != nil {
		t.Fatal(err)
	}
	refused := errors.New("injected lookup failure")
	real := identify
	t.Cleanup(func() { identify = real })
	identify = func(string) (os.FileInfo, error) { return nil, refused }
	if err := s.clear(dir, []*Attached{{Name: "Old.pdf", info: info}}); !errors.Is(err, refused) {
		t.Errorf("clear = %v, want the lookup's failure", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("the file was deleted: %v", err)
	}
}
