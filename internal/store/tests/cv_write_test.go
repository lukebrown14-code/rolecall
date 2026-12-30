package store_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// appearsFS has the Owner save cv/general.md while it is being written.
type appearsFS struct {
	store.FileSystem
	path string
}

func (f appearsFS) CreateTemp(dir, pattern string) (store.AtomicFile, error) {
	if err := os.WriteFile(f.path, []byte("The Owner's own.\n"), 0o600); err != nil {
		return nil, err
	}
	return os.CreateTemp(dir, pattern)
}
func (appearsFS) Rename(a, b string) error                  { return os.Rename(a, b) }
func (appearsFS) Remove(p string) error                     { return os.Remove(p) }
func (appearsFS) MkdirAll(p string, mode os.FileMode) error { return os.MkdirAll(p, mode) }
func (appearsFS) SyncDir(string) error                      { return nil }

func TestWriteCVKeepsAFileThatAppearedMeanwhile(t *testing.T) {
	t.Parallel()
	root := workspaceRoot(t)
	path := filepath.Join(root, "cv", "general.md")
	s, err := openFS(t, root, appearsFS{path: path})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.WriteCV("general", []byte("New.\n"), false); !errors.Is(err, store.ErrCVExists) {
		t.Errorf("err = %v, want ErrCVExists", err)
	}
	entries, err := os.ReadDir(filepath.Join(root, "cv"))
	if b, readErr := os.ReadFile(path); err != nil || readErr != nil || string(b) != "The Owner's own.\n" || len(entries) != 1 {
		t.Errorf("cv/ = %v (%v), general.md = %q (%v)", entries, err, b, readErr)
	}
}

// The store refuses these whatever its caller checked.
func TestWriteCVStaysInCV(t *testing.T) {
	t.Parallel()
	root, outside := workspaceRoot(t), t.TempDir()
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	for _, name := range []string{"", "../x", "a/b", ".x", "x.md"} {
		if _, err := s.WriteCV(name, []byte("x"), true); err == nil {
			t.Errorf("WriteCV(%q) = nil", name)
		}
	}
	if err := os.Symlink(outside, filepath.Join(root, "cv")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.WriteCV("general", []byte("x"), true); !errors.Is(err, store.ErrOutsideWorkspace) {
		t.Errorf("err = %v, want ErrOutsideWorkspace", err)
	}
	if entries, err := os.ReadDir(outside); err != nil || len(entries) != 0 {
		t.Errorf("outside = %v, %v", entries, err)
	}
}
