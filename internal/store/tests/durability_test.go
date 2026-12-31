package store_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// unflushableFS fails to flush every folder called folder, as a failing disk would.
type unflushableFS struct {
	attachFS
	folder string
}

func (f unflushableFS) SyncDir(dir string) error {
	if filepath.Base(dir) == f.folder {
		return errors.New("injected I/O error")
	}
	return nil
}

func TestAReplaceTheDiskDoesNotConfirmKeepsTheOldFile(t *testing.T) {
	t.Parallel()
	for _, next := range []string{"New.pdf", "Old.pdf"} {
		t.Run(next, func(t *testing.T) {
			t.Parallel()
			root := workspaceRoot(t)
			s := openWorkspace(t, root)
			folder, err := s.Create(store.CreateFields{Title: "Engineer", Company: "Acme", Track: "SWE"}, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			slot, err := store.ApplicationSlot(folder, store.AttachedResume)
			if err != nil {
				t.Fatal(err)
			}
			old := attach(t, s, slot, "Old.pdf", "old text")
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			s, err = store.OpenWithFileSystem(root, unflushableFS{folder: store.AttachedResume})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = s.Close() })
			if _, _, err := s.Attach(slot, upload(t, next, "new text"), old.Version()); !errors.Is(err, store.ErrNotDurable) {
				t.Fatalf("Attach = %v, want ErrNotDurable", err)
			}
			kept := attached(t, s, slot)
			if kept == nil || kept.Version() != old.Version() {
				t.Fatalf("the Slot holds %+v, want the old file", kept)
			}
			text, err := os.ReadFile(filepath.Join(folder, "attached", store.AttachedResume, "Old.pdf"))
			if err != nil || string(text) != "old text" {
				t.Errorf("the old file holds %q, %v", text, err)
			}
		})
	}
}

// A CV's older PDF goes only once the new one is safely saved, and a kept copy is made
// durable before the text it copies is overwritten.
func TestNothingGoesForAWriteTheDiskDoesNotConfirm(t *testing.T) {
	t.Parallel()
	root := workspaceRoot(t)
	s := openWorkspace(t, root)
	first, err := s.PublishCVPDF("general", "First.pdf", []byte("first"))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = store.OpenWithFileSystem(root, unflushableFS{folder: "general"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if _, err := s.PublishCVPDF("general", "Second.pdf", []byte("second")); !errors.Is(err, store.ErrNotDurable) {
		t.Fatalf("PublishCVPDF = %v, want ErrNotDurable", err)
	}
	if _, err := os.Stat(first); err != nil {
		t.Errorf("the older PDF was deleted: %v", err)
	}
}

// A Document, its .previous copy and a deleted CV each stay as they were when what they
// would be recovered from is not confirmed saved.
func TestAnUnconfirmedCopyStopsWhatItWouldRecover(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		folder string // the folder whose flush fails
		change func(t *testing.T, s *store.Store, application string) error
	}{
		"history snapshot": {"1", func(_ *testing.T, s *store.Store, application string) error {
			return s.WriteDocument(application, "resume.md", []byte("second"))
		}},
		"previous copy": {".previous", func(_ *testing.T, s *store.Store, application string) error {
			return s.KeepingPrevious(func(string) {}).WriteDocument(application, "resume.md", []byte("second"))
		}},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := workspaceRoot(t)
			s := openWorkspace(t, root)
			application, err := s.Create(store.CreateFields{Title: "Engineer", Company: "Acme", Track: "SWE"}, time.Now())
			if err != nil {
				t.Fatal(err)
			}
			if err := s.WriteDocument(application, "resume.md", []byte("first")); err != nil {
				t.Fatal(err)
			}
			if err := s.Close(); err != nil {
				t.Fatal(err)
			}
			s, err = store.OpenWithFileSystem(root, unflushableFS{folder: c.folder})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = s.Close() })
			if err := c.change(t, s, application); !errors.Is(err, store.ErrNotDurable) {
				t.Fatalf("change = %v, want ErrNotDurable", err)
			}
			if text, err := os.ReadFile(filepath.Join(application, "resume.md")); err != nil || string(text) != "first" {
				t.Errorf("resume.md holds %q, %v", text, err)
			}
		})
	}
}

func TestAnUnconfirmedRestoreKeepsTheDeletedCV(t *testing.T) {
	t.Parallel()
	root := workspaceRoot(t)
	s := openWorkspace(t, root)
	text := []byte("a CV")
	if _, err := s.WriteCV("general", text, false); err != nil {
		t.Fatal(err)
	}
	id, err := s.DeleteCV("general", store.RevisionOf(text))
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = store.OpenWithFileSystem(root, unflushableFS{folder: "cv"})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if _, err := s.RestoreDeleted(id, ""); !errors.Is(err, store.ErrNotDurable) {
		t.Fatalf("RestoreDeleted = %v, want ErrNotDurable", err)
	}
	if items, err := s.DeletedItems(); err != nil || len(items) != 1 {
		t.Errorf("the DeletedItems are %+v, %v; want the CV still there", items, err)
	}
}
