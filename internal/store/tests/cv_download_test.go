package store_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestOpenCVPDFServesOnlyABuiltRegularFile(t *testing.T) {
	t.Parallel()
	root := workspaceRoot(t)
	writeProfileFile(t, filepath.Join(root, "cv", "general.md"), "# Sam\n")
	writeProfileFile(t, filepath.Join(root, "cv", "out", "general", "Sam Resume.pdf"), "%PDF")
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	cvs, err := s.CVs()
	if err != nil || len(cvs) != 1 {
		t.Fatalf("CVs = %+v, %v", cvs, err)
	}
	f, name, _, err := s.OpenCVPDF(cvs[0])
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if name != "Sam Resume.pdf" {
		t.Fatalf("name = %q", name)
	}

	_ = f.Close() // Windows removes no open file

	// A CV whose out/ folder is a link is not served.
	elsewhere := t.TempDir()
	writeProfileFile(t, filepath.Join(elsewhere, "Linked.pdf"), "%PDF")
	if err := os.RemoveAll(filepath.Join(root, "cv", "out", "general")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(elsewhere, filepath.Join(root, "cv", "out", "general")); err != nil {
		t.Fatal(err)
	}
	cv := cvs[0]
	cv.PDF = "Linked.pdf"
	if _, _, _, err := s.OpenCVPDF(cv); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("a linked CV out/ err = %v, want os.ErrNotExist", err)
	}
}
