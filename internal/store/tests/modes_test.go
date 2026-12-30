package store_test

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// A Workspace copied with default modes is made private when a writer opens it: the root
// (which closes everything below it), the database, the lock and the recovery copy.
func TestOpeningTightensLooseModes(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("no Unix modes")
	}
	root := restartDatabase(t)
	loose := map[string]os.FileMode{
		".":                  0o755,
		"rolecall.sqlite":    0o644,
		".rolecall-lock":     0o644,
		".rolecall-original": 0o755,
	}
	for name, mode := range loose {
		if err := os.Chmod(filepath.Join(root, name), mode); err != nil {
			t.Fatal(err)
		}
	}
	// Other files are left as found: doctor --fix is what tightens a whole tree.
	if err := os.Chmod(filepath.Join(root, "jobs"), 0o755); err != nil {
		t.Fatal(err)
	}
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	want := map[string]os.FileMode{
		".": 0o700, "rolecall.sqlite": 0o600, ".rolecall-lock": 0o600, ".rolecall-original": 0o700, "jobs": 0o755,
	}
	for name, mode := range want {
		info, err := os.Stat(filepath.Join(root, name))
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != mode {
			t.Errorf("%s = %o, want %o", name, got, mode)
		}
	}
}

// Modes stricter than private are kept: opening never loosens one.
func TestOpeningKeepsStricterModes(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("no Unix modes")
	}
	root := restartDatabase(t)
	original := filepath.Join(root, ".rolecall-original")
	if err := os.Chmod(original, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(original, 0o700) })
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(original); err != nil || info.Mode().Perm() != 0o500 {
		t.Errorf("recovery copy = %v %v, want 500", info.Mode().Perm(), err)
	}
}
