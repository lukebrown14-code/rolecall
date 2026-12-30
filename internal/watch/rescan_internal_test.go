package watch

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

// An fsnotify error (a queue overflow drops events) reports every track and Application
// folder, so the UI rescans the whole Workspace rather than keeping stale rows.
func TestErrorTriggersFullRescan(t *testing.T) {
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS("../../fixtures/workspace")); err != nil {
		t.Fatal(err)
	}
	jobs := filepath.Join(root, "jobs")
	w, err := Start(jobs, 20*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	w.fs.Errors <- errors.New("queue overflow")
	// A slow computer may report the folders in more than one batch.
	missing := map[string]bool{filepath.Join(jobs, "SWE"): true, filepath.Join(jobs, "SWE", "fern"): true}
	deadline := time.After(10 * time.Second)
	for len(missing) > 0 {
		select {
		case batch, ok := <-w.Batches():
			if !ok {
				t.Fatal("the Watcher stopped")
			}
			for _, folder := range batch.Folders {
				delete(missing, folder)
			}
		case <-deadline:
			t.Fatalf("no rescan of %v after an fsnotify error", slices.Collect(maps.Keys(missing)))
		}
	}
}
