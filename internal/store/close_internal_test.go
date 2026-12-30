package store

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Close releases rolecall.sqlite even while something still watches it for commits.
func TestCloseReleasesTheDatabaseFromItsWatcher(t *testing.T) {
	root := t.TempDir()
	if err := os.WriteFile(filepath.Join(root, "workspace.json"), []byte(`{"tracks":["SWE"]}`), privateFileMode); err != nil {
		t.Fatal(err)
	}
	s, err := OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	done := make(chan struct{})
	t.Cleanup(func() { close(done) })
	if err := s.WatchCommits(done, time.Millisecond, func() {}); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	if open := s.db.Stats().OpenConnections; open != 0 {
		t.Errorf("%d connections are still open after Close", open)
	}
}
