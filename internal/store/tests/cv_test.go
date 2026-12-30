package store_test

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestCVsListsMarkdownGeneralFirstWithItsPDF(t *testing.T) {
	t.Parallel()
	root := workspaceRoot(t)
	write := func(rel, body string, at time.Time) {
		t.Helper()
		path := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.Chtimes(path, at, at); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Now()
	write("cv/zeta.md", "z", now)
	write("cv/general.md", "g", now)
	write("cv/master.md", "m", now)
	write("cv/imported.pdf", "%PDF", now)
	write("cv/out/general/Alex Quinn Resume.pdf", "%PDF", now.Add(time.Minute))
	write("cv/out/master/Old.pdf", "%PDF", now.Add(-time.Hour))
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })

	cvs, err := s.CVs()

	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, cv := range cvs {
		names = append(names, cv.Name)
	}
	if !slices.Equal(names, []string{"general", "master", "zeta"}) {
		t.Fatalf("names = %v", names)
	}
	if g := cvs[0]; g.Path != "cv/general.md" || g.Body != "g" || g.PDF != "Alex Quinn Resume.pdf" || g.Stale {
		t.Errorf("general = %+v", g)
	}
	if m := cvs[1]; m.PDF != "Old.pdf" || !m.Stale {
		t.Errorf("master = %+v, want its older PDF marked stale", m)
	}
	if z := cvs[2]; z.PDF != "" || z.Stale {
		t.Errorf("zeta = %+v, want no PDF", z)
	}

	pdf, name, _, err := s.OpenCVPDF(cvs[0])
	if err != nil {
		t.Fatal(err)
	}
	defer pdf.Close()
	if data, err := io.ReadAll(pdf); err != nil || name != cvs[0].PDF || string(data) != "%PDF" {
		t.Errorf("opened %q, content %q, err %v", name, data, err)
	}
	if _, _, _, err := s.OpenCVPDF(cvs[2]); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("opening an unbuilt CV returned %v, want ErrNotExist", err)
	}
}

func TestCVsWithoutACVFolderIsEmpty(t *testing.T) {
	t.Parallel()
	s, err := store.OpenWorkspace(workspaceRoot(t))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	if cvs, err := s.CVs(); err != nil || len(cvs) != 0 {
		t.Fatalf("CVs = %v, %v", cvs, err)
	}
}
