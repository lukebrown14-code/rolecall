package screens_test

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// failingFS is a disk that fails for good once a step matches: putting a file called placed in its
// place, or deleting one called deleted.
type failingFS struct {
	stuckFS
	failed          *atomic.Bool
	placed, deleted string
}

var errDisk = errors.New("injected I/O error")

func (f failingFS) CreateTemp(dir, pattern string) (store.AtomicFile, error) {
	if f.failed.Load() {
		return nil, errDisk
	}
	return os.CreateTemp(dir, pattern)
}

func (f failingFS) Rename(from, to string) error {
	if f.failed.Load() {
		return errDisk
	}
	if strings.Contains(to, ".rolecall-saving-") { // on its way: only a name in use counts
		return os.Rename(from, to)
	}
	return f.place(from, to, os.Rename)
}

func (f failingFS) RenameNew(from, to string) error {
	return f.place(from, to, store.OSFiles{}.RenameNew)
}

func (f failingFS) Swap(from, to string) error { return f.place(from, to, store.OSFiles{}.Swap) }

// place gives a file a name that is in use.
func (f failingFS) place(from, to string, rename func(string, string) error) error {
	if f.failed.Load() {
		return errDisk
	}
	err := rename(from, to)
	if err == nil && filepath.Base(to) == f.placed {
		f.failed.Store(true)
	}
	return err
}

func (f failingFS) Remove(path string) error {
	if f.failed.Load() {
		return errDisk
	}
	err := os.Remove(path)
	if err == nil && filepath.Base(path) == f.deleted {
		f.failed.Store(true)
	}
	return err
}

func (f failingFS) SyncDir(string) error {
	if f.failed.Load() {
		return errDisk
	}
	return nil
}

func startFailing(t *testing.T, disk failingFS, files map[string]string) (signed, string) {
	t.Helper()
	root := workspaceWith(t, record{"SWE/fern", draftMeta, files})
	listTracks(t, root)
	imported, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := imported.Close(); err != nil {
		t.Fatal(err)
	}
	workspace, err := store.OpenWithFileSystem(root, disk)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = workspace.Close() })
	r := startWithStore(t, workspace)
	return signed{r, r.signIn()}, filepath.Join(root, "jobs", "SWE", "fern")
}

// A note that is in the file is not offered to be saved again, which would add it twice.
func TestANoteThatIsThereIsNotCalledUnsaved(t *testing.T) {
	t.Parallel()
	s, folder := startFailing(t, failingFS{failed: &atomic.Bool{}, placed: "notes.md"}, map[string]string{"notes.md": "Old thought.\n"})
	_, dialog := s.fetch(address(t, s.get("/drafts?tab=notes", ""), "hx-get", "/record/note"))
	saved := s.form(address(t, dialog, "hx-post", "/record/note"),
		url.Values{"was": {between(t, dialog, `name="was" value="`, `"`)}, "note": {"Ask about on-call."}})
	if strings.Contains(saved, "could not be saved") || !strings.Contains(saved, "Note saved") || !strings.Contains(saved, "not finished") || !strings.Contains(saved, "In use now: notes.md") {
		t.Errorf("the answer: %s", saved)
	}
	if text, err := os.ReadFile(filepath.Join(folder, "notes.md")); err != nil || strings.Count(string(text), "Ask about on-call.") != 1 {
		t.Errorf("notes.md holds %q, %v", text, err)
	}
	if page := s.get("/drafts?tab=notes", ""); !strings.Contains(page, "Ask about on-call.") {
		t.Error("the page does not show the note")
	}
}

// A removal that the disk did not confirm is a removal, with its Undo.
func TestAnUnconfirmedRemovalIsToldWithItsUndo(t *testing.T) {
	t.Parallel()
	disk := failingFS{failed: &atomic.Bool{}, deleted: "Old.md"}
	s, folder := startFailing(t, disk, nil)
	s.upload(attachAt(t, s, "resume"), "Old.md", []byte("old"))
	_, dialog := s.fetch(address(t, s.get("/drafts", ""), "hx-get", "/files/remove"))
	removed := s.form(address(t, dialog, "hx-post", "/files/remove"), nil)
	if strings.Contains(removed, "Not removed") || !strings.Contains(removed, "removed") || !strings.Contains(removed, "power cut") {
		t.Errorf("the answer: %s", removed)
	}
	disk.failed.Store(false)
	s.form(address(t, removed, "hx-post", "/undo"), nil)
	if text, err := os.ReadFile(filepath.Join(folder, "attached", "resume", "Old.md")); err != nil || string(text) != "old" {
		t.Errorf("after the Undo the file holds %q, %v", text, err)
	}
}

// An Undo that was made is used up, whatever its warning: pressed again it would only be refused.
func TestAFinishedUndoIsUsedUp(t *testing.T) {
	t.Parallel()
	disk := failingFS{failed: &atomic.Bool{}, deleted: "New.md"}
	s, folder := startFailing(t, disk, nil)
	undo := address(t, s.upload(attachAt(t, s, "resume"), "New.md", []byte("new")), "hx-post", "/undo")
	undone := s.form(undo, nil)
	if !strings.Contains(undone, "Undone") || !strings.Contains(undone, "done, but") || !strings.Contains(undone, "New.md") {
		t.Errorf("the Undo says: %s", undone)
	}
	if _, err := os.Stat(filepath.Join(folder, "attached", "resume", "New.md")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("New.md is still there: %v", err)
	}
	disk.failed.Store(false)
	if again := s.form(undo, nil); !strings.Contains(again, "no longer the last one") {
		t.Errorf("the Undo again says: %s", again)
	}
}
