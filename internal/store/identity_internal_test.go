package store

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
)

// Without identify, Windows takes the replacement for the file that was looked at.
func TestAnIdentifiedFileIsNotWhatReplacesIt(t *testing.T) {
	dir := t.TempDir()
	path, other := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	for _, p := range []string{path, other} {
		if err := os.WriteFile(p, []byte("x"), privateFileMode); err != nil {
			t.Fatal(err)
		}
	}
	was, err := identify(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(other, path); err != nil {
		t.Fatal(err)
	}
	now, err := os.Lstat(path)
	if err != nil {
		t.Fatal(err)
	}
	if os.SameFile(was, now) {
		t.Error("the replacement passes for the file replaced")
	}
}

// A file whose identity cannot be read may not be the one that was looked up, so it stays.
func TestAFailedLookupDeletesNothing(t *testing.T) {
	s := &Store{}
	dir := t.TempDir()
	path := filepath.Join(dir, "Old.pdf")
	if err := os.WriteFile(path, []byte("x"), privateFileMode); err != nil {
		t.Fatal(err)
	}
	info, err := identify(path)
	if err != nil {
		t.Fatal(err)
	}
	refused := errors.New("injected lookup failure")
	real := identify
	t.Cleanup(func() { identify = real })
	identify = func(string) (os.FileInfo, error) { return nil, refused }
	if _, err := s.clear(dir, []*Attached{{Name: "Old.pdf", info: info}}, nil); !errors.Is(err, refused) {
		t.Errorf("clear = %v, want the lookup's failure", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("the file was deleted: %v", err)
	}
}

// hideIdentity makes files that are asked for unidentifiable until the test ends or show is called.
func hideIdentity(t *testing.T, hidden func(path string) bool) (show func()) {
	real := identify
	show = func() { identify = real }
	t.Cleanup(show)
	identify = func(path string) (os.FileInfo, error) {
		if hidden(path) {
			return nil, errors.New("injected lookup failure")
		}
		return real(path)
	}
	return show
}

func testUpload(t *testing.T, name string) Upload {
	t.Helper()
	u, err := ReadUpload(name, strings.NewReader(name))
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// serves checks the file a reader of the general CV's Slot gets, and what is in it.
func serves(t *testing.T, s *Store, name string) {
	t.Helper()
	f, a, err := s.OpenAttached(CVSlot())
	if err != nil {
		t.Fatalf("read the Slot: %v", err)
	}
	defer func() { _ = f.Close() }()
	data, err := io.ReadAll(f)
	if err != nil || a.Name != name || string(data) != name {
		t.Errorf("the Slot serves %s holding %q, %v; want %s", a.Name, data, err, name)
	}
}

func inUse(t *testing.T, err error) string {
	t.Helper()
	unfinished, ok := errors.AsType[*UnfinishedError](err)
	if !ok {
		t.Fatalf("attach = %v, want an UnfinishedError", err)
	}
	return unfinished.InUse
}

// A replaced file that cannot be identified is left, and the change is reported as
// unfinished with the file that is in use: after a replacement the new one, and after an
// Undo, which puts back an older file, still the one it should have taken away.
func TestAnOldFileThatCannotBeIdentifiedIsLeftBehind(t *testing.T) {
	for _, lasting := range []bool{false, true} {
		t.Run(fmt.Sprintf("lasting=%v", lasting), func(t *testing.T) {
			s := &Store{root: t.TempDir(), attachMu: &sync.Mutex{}}
			dir := filepath.Join(s.root, cvDir, attachedDir)
			// replace attaches u over the file old while old cannot be identified once u is
			// there: for the rest of the change, or for the two looks that decide its fate.
			replace := func(u Upload, old *Attached) (*Upload, *Attached, func(), error) {
				looks := 0
				show := hideIdentity(t, func(path string) bool {
					if _, err := os.Lstat(filepath.Join(dir, u.name)); err != nil || filepath.Base(path) != old.Name {
						return false
					}
					looks++
					return lasting || looks <= 2
				})
				before, now, err := s.attach(CVSlot(), u, old.Version(), nil)
				return before, now, show, err
			}
			want := func(name string) string {
				if lasting {
					return ""
				}
				return name
			}
			both := func() {
				t.Helper()
				for _, name := range []string{"Old.pdf", "New.pdf"} {
					if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
						t.Errorf("%s: %v", name, err)
					}
				}
			}
			_, old, err := s.attach(CVSlot(), testUpload(t, "Old.pdf"), "", nil)
			if err != nil {
				t.Fatal(err)
			}

			before, now, show, err := replace(testUpload(t, "New.pdf"), old)
			if got := inUse(t, err); got != want("New.pdf") {
				t.Errorf("in use = %q, want %q", got, want("New.pdf"))
			}
			if now == nil || now.Name != "New.pdf" || before == nil || before.name != "Old.pdf" {
				t.Fatalf("attach = %+v, %+v; want what an Undo needs", before, now)
			}
			both()
			if _, err := s.Attached(CVSlot()); (err != nil) != lasting {
				t.Errorf("read the Slot: %v", err)
			}
			show()
			serves(t, s, "New.pdf")

			// The Undo. Clear the older file first, so that only New.pdf is replaced.
			if err := os.Remove(filepath.Join(dir, "Old.pdf")); err != nil {
				t.Fatal(err)
			}
			_, _, show, err = replace(*before, now)
			if got := inUse(t, err); got != want("New.pdf") {
				t.Errorf("in use after the Undo = %q, want %q", got, want("New.pdf"))
			}
			both()
			show()
			serves(t, s, "New.pdf")

			// Undone again, it is finished.
			if _, _, err := s.attach(CVSlot(), *before, now.Version(), nil); err != nil {
				t.Fatal(err)
			}
			serves(t, s, "Old.pdf")
		})
	}
}
