package store

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// editedFS has the Owner's Editor save the file just before it is replaced.
type editedFS struct {
	osFiles
	path, text string
}

func (e editedFS) CreateTemp(dir, pattern string) (AtomicFile, error) {
	if dir == filepath.Dir(e.path) {
		if err := os.WriteFile(e.path, []byte(e.text), privateFileMode); err != nil {
			return nil, err
		}
	}
	return os.CreateTemp(dir, pattern)
}

// An Editor does not take the lock. What it saves after the copy is made is in no copy, so
// it is not replaced.
func TestAnEditAfterTheCopyIsNotReplaced(t *testing.T) {
	t.Parallel()
	s, folder := lockBench(t)
	path := filepath.Join(folder, "resume.md")
	s.files = editedFS{path: path, text: "Saved just now.\n"}
	err := s.KeepingPrevious(func(string) { t.Error("a copy was reported") }).WriteDocument(folder, "resume.md", []byte("New.\n"))
	if !errors.Is(err, ErrReplacedChanged) {
		t.Errorf("WriteDocument = %v", err)
	}
	if b, err := os.ReadFile(path); string(b) != "Saved just now.\n" {
		t.Errorf("resume.md = %q, %v", b, err)
	}
}

// Only a Store that KeepingPrevious returned keeps copies: ordinary writes through the
// store make none.
func TestAnOrdinaryWriteKeepsNoCopy(t *testing.T) {
	t.Parallel()
	s, folder := lockBench(t)
	if err := s.WriteDocument(folder, "resume.md", []byte("New.\n")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.WriteCV("general", []byte("New.\n"), true); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{folder, filepath.Join(s.root, "cv")} {
		if _, err := os.Lstat(filepath.Join(dir, previousDir)); !os.IsNotExist(err) {
			t.Errorf("%s has a copy: %v", dir, err)
		}
	}
}

func TestAKeptCVIsNoCV(t *testing.T) {
	t.Parallel()
	s, _ := lockBench(t)
	kept := ""
	if _, err := s.KeepingPrevious(func(path string) { kept = path }).WriteCV("general", []byte("New.\n"), true); err != nil {
		t.Fatal(err)
	}
	if kept != filepath.Join(s.root, "cv", previousDir, "general.md") {
		t.Errorf("kept = %q", kept)
	}
	cvs, err := s.CVs()
	if err != nil || len(cvs) != 1 || cvs[0].Name != "general" {
		t.Errorf("CVs = %+v, %v", cvs, err)
	}
}
