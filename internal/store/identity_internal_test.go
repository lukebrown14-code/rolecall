package store

import (
	"errors"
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
	if err := s.clear(dir, []*Attached{{Name: "Old.pdf", info: info}}); !errors.Is(err, refused) {
		t.Errorf("clear = %v, want the lookup's failure", err)
	}
	if _, err := os.Stat(path); err != nil {
		t.Errorf("the file was deleted: %v", err)
	}
}

// Once the new file is in place the replacement is made, even if the old one then cannot be
// identified: it is left, and the new one is reported as attached.
func TestAnOldFileThatCannotBeIdentifiedIsLeftBehind(t *testing.T) {
	s := &Store{root: t.TempDir(), attachMu: &sync.Mutex{}}
	upload := func(name string) Upload {
		u, err := ReadUpload(name, strings.NewReader(name))
		if err != nil {
			t.Fatal(err)
		}
		return u
	}
	_, old, err := s.attach(CVSlot(), upload("Old.pdf"), "")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(s.root, cvDir, attachedDir)
	real := identify
	t.Cleanup(func() { identify = real })
	identify = func(path string) (os.FileInfo, error) {
		if _, err := real(filepath.Join(dir, "New.pdf")); err == nil && filepath.Base(path) == "Old.pdf" {
			return nil, errors.New("injected lookup failure")
		}
		return real(path)
	}
	_, now, err := s.attach(CVSlot(), upload("New.pdf"), old.Version())
	if err != nil || now.Name != "New.pdf" {
		t.Fatalf("attach = %+v, %v; want New.pdf attached", now, err)
	}
	for _, name := range []string{"Old.pdf", "New.pdf"} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}
