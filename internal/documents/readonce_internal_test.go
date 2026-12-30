package documents

// A Build reads each input once: it caches a Workspace file's bytes the first time it
// reads it, so every gate and every Document sees the same text.

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestRunReadsEachInputOnce(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "profile", "master-profile.md")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte("first"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	r := &run{Builder: Builder{Store: s}, inputs: map[string]input{}}

	first, err := r.file(path)
	if err != nil || string(first) != "first" {
		t.Fatalf("the first read = %q, %v", first, err)
	}
	// A file that goes after the first read is still served from the cached bytes, so a
	// later step never sees a different document.
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	again, err := r.file(path)
	if err != nil || string(again) != "first" {
		t.Errorf("the second read = %q, %v, want the first read's bytes", again, err)
	}
	if len(r.paths) != 1 {
		t.Errorf("the run tracked %d reads, want one per input", len(r.paths))
	}
}
