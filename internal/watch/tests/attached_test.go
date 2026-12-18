package watch_test

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/watch"
)

// Attaching, replacing and removing a file each report its Application, whether or not its
// attached/ folder was there when the Watcher started.
func TestWatcherReportsAttachedFiles(t *testing.T) {
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS("../../../fixtures/workspace")); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	jobs := filepath.Join(root, "jobs")
	w, err := watch.Start(jobs, 50*time.Millisecond)
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	for _, name := range []string{"docs-none", "fern"} { // with a file attached, and without
		folder := filepath.Join(jobs, "SWE", name)
		slot, err := store.ApplicationSlot(folder, store.AttachedResume)
		if err != nil {
			t.Fatal(err)
		}
		reported := func(what string) {
			t.Helper()
			for {
				b := receive(t, w)
				if len(b.Written) > 0 {
					t.Errorf("%s: an attached file counted as a Document written: %v", what, b.Written)
				}
				if slices.Contains(b.Folders, folder) {
					break
				}
			}
			// What one write sets off can come in two batches: let them pass.
			for {
				select {
				case <-w.Batches():
				case <-time.After(300 * time.Millisecond):
					return
				}
			}
		}
		var version string
		for i, text := range []string{"one", "two"} {
			u, err := store.ReadUpload("Resume "+text+".pdf", strings.NewReader(text))
			if err != nil {
				t.Fatal(err)
			}
			if i == 0 {
				a, err := s.Attached(slot)
				if err != nil {
					t.Fatal(err)
				}
				version = a.Version()
			}
			_, now, err := s.Attach(slot, u, version)
			if err != nil {
				t.Fatal(err)
			}
			version = now.Version()
			reported(name + ": attach " + text)
		}
		if _, err := s.RemoveAttached(slot, version); err != nil {
			t.Fatal(err)
		}
		reported(name + ": remove")
	}
}
