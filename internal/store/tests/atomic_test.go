package store_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

type failingFS struct{ stage string }
type failingFile struct {
	*os.File
	stage string
}

func (f failingFS) CreateTemp(d, p string) (store.AtomicFile, error) {
	v, e := os.CreateTemp(d, p)
	return failingFile{v, f.stage}, e
}
func (f failingFS) Rename(a, b string) error {
	if strings.Contains(b, ".rolecall-saving-") { // on its way: only a name in use counts
		return os.Rename(a, b)
	}
	return f.place(a, b, os.Rename)
}

func (f failingFS) RenameNew(a, b string) error { return f.place(a, b, store.OSFiles{}.RenameNew) }

func (f failingFS) Swap(a, b string) error { return f.place(a, b, store.OSFiles{}.Swap) }

// place gives a file a name that is in use.
func (f failingFS) place(a, b string, rename func(string, string) error) error {
	if f.stage == "rename" {
		return errors.New("injected rename")
	}
	return rename(a, b)
}
func (f failingFS) Remove(p string) error { return os.Remove(p) }
func (f failingFS) MkdirAll(p string, mode os.FileMode) error {
	if f.stage == "mkdir" {
		return errors.New("injected mkdir")
	}
	return os.MkdirAll(p, mode)
}
func (f failingFS) Mkdir(p string, mode os.FileMode) error {
	if f.stage == "mkdir" {
		return errors.New("injected mkdir")
	}
	return os.Mkdir(p, mode)
}
func (f failingFS) RemoveAll(p string) error { return os.RemoveAll(p) }
func (f failingFile) Write(b []byte) (int, error) {
	if f.stage == "write" {
		if len(b) > 0 {
			f.File.Write(b[:1])
		}
		return 0, errors.New("injected write")
	}
	return f.File.Write(b)
}
func (f failingFile) Sync() error {
	if f.stage == "sync" {
		return errors.New("injected sync")
	}
	return f.File.Sync()
}

// A failed file write while creating an Application leaves no folder, record or temp file.
func TestAtomicFailuresLeaveNothingBehindOnCreate(t *testing.T) {
	t.Parallel()
	for _, stage := range []string{"write", "sync", "rename"} {
		t.Run(stage, func(t *testing.T) {
			root := workspaceRoot(t)
			s, err := openFS(t, root, failingFS{stage})
			if err != nil {
				t.Fatal(err)
			}
			_, err = s.Create(store.CreateFields{Title: "New", Company: "New", Track: "SWE"}, time.Now())
			if err == nil || !strings.Contains(err.Error(), "injected") {
				t.Fatalf("want an injected failure, got %v", err)
			}
			if apps, err := s.Scan(); err != nil || len(apps) != 0 {
				t.Fatalf("records left behind: %d, %v", len(apps), err)
			}
			filepath.WalkDir(root, func(p string, d os.DirEntry, e error) error {
				if e != nil {
					t.Fatal(e)
				}
				if strings.HasPrefix(d.Name(), ".meta-") || strings.HasPrefix(d.Name(), "new") {
					t.Fatalf("residue %s", p)
				}
				return nil
			})
		})
	}
}

func (f failingFS) SyncDir(p string) error { return nil }
