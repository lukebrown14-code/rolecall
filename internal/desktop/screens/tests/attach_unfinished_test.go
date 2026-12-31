package screens_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// stuckFS is the disk while it deletes no attached file, as Windows does not while another
// program keeps one open.
type stuckFS struct{ stuck *atomic.Bool }

func (stuckFS) CreateTemp(dir, pattern string) (store.AtomicFile, error) {
	return os.CreateTemp(dir, pattern)
}
func (stuckFS) Rename(from, to string) error              { return os.Rename(from, to) }
func (stuckFS) RenameNew(from, to string) error           { return store.OSFiles{}.RenameNew(from, to) }
func (stuckFS) Swap(from, to string) error                { return store.OSFiles{}.Swap(from, to) }
func (stuckFS) MkdirAll(p string, mode os.FileMode) error { return os.MkdirAll(p, mode) }
func (stuckFS) Mkdir(p string, mode os.FileMode) error    { return os.Mkdir(p, mode) }
func (stuckFS) RemoveAll(p string) error                  { return os.RemoveAll(p) }
func (stuckFS) SyncDir(string) error                      { return nil }
func (f stuckFS) Remove(p string) error {
	if f.stuck.Load() && strings.Contains(filepath.ToSlash(p), "/attached/") {
		return errors.New("injected: the file is in use")
	}
	return os.Remove(p)
}

// A replacement that leaves the file it replaces behind says so, and names the file that is in
// use. An Undo that cannot remove that file is still there once it can.
func TestAttachAndUndoSayWhatTheyLeftUnfinished(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t, record{"SWE/fern", draftMeta, nil})
	listTracks(t, root)
	imported, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := imported.Close(); err != nil {
		t.Fatal(err)
	}
	stuck := &atomic.Bool{}
	workspace, err := store.OpenWithFileSystem(root, stuckFS{stuck})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = workspace.Close() })
	r := startWithStore(t, workspace)
	s := signed{r, r.signIn()}
	fern := filepath.Join(root, "jobs", "SWE", "fern")
	resume, err := store.ApplicationSlot(fern, store.AttachedResume)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		slot store.Slot
		to   func() string
	}{
		{resume, func() string { return attachAt(t, s, "resume") }},
		{store.CVSlot(), func() string { return address(t, s.get("/profile?cv=general", ""), "hx-post", "/profile/cv/attach") }},
	} {
		serves := func(want string) {
			t.Helper()
			if a, err := workspace.Attached(c.slot); err != nil || a == nil || a.Name != want {
				t.Errorf("the Slot serves %+v, %v; want %s", a, err, want)
			}
		}
		s.upload(c.to(), "Old.md", []byte("old"))

		stuck.Store(true)
		replaced := s.upload(c.to(), "New.md", []byte("new"))
		if !strings.Contains(replaced, "not finished") || !strings.Contains(replaced, "In use now: New.md") {
			t.Errorf("the replacement says: %s", replaced)
		}
		serves("New.md")

		undo := address(t, replaced, "hx-post", "/undo")
		undone := s.form(undo, nil)
		// Old.md never went, so it is as it was and nothing was undone.
		if !strings.Contains(undone, "could not put the file back") {
			t.Errorf("the Undo says: %s", undone)
		}
		serves("New.md")
		if c.slot == resume {
			versions, err := workspace.DocumentHistory(fern, "attached/resume.pdf")
			if err != nil || len(versions) == 0 || !versions[0].Current || versions[0].AttachmentName != "New.md" {
				t.Errorf("history = %+v, %v; want New.md current", versions, err)
			}
		}

		stuck.Store(false)
		s.form(undo, nil)
		serves("Old.md")
	}
}
