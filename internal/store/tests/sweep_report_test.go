package store_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

const sweepReport = "jobs/sweep-candidates.md"

// The Sweep's report goes to the Workspace's own file or nowhere, whoever calls.
func TestWriteSweepReportRefusesALink(t *testing.T) {
	for name, lay := range map[string]func(t *testing.T, root, outside string){
		"jobs leads outside": func(t *testing.T, root, outside string) { symlink(t, outside, filepath.Join(root, "jobs")) },
		"jobs leads to another folder of the Workspace": func(t *testing.T, root, _ string) {
			symlink(t, filepath.Join(root, "profile"), filepath.Join(root, "jobs"))
		},
		"jobs leads nowhere": func(t *testing.T, root, outside string) {
			symlink(t, filepath.Join(outside, "gone"), filepath.Join(root, "jobs"))
		},
		"the report leads outside": func(t *testing.T, root, outside string) {
			mkdir(t, filepath.Join(root, "jobs"))
			symlink(t, filepath.Join(outside, "theirs.md"), filepath.Join(root, sweepReport))
		},
		"the report leads to another file of the Workspace": func(t *testing.T, root, _ string) {
			mkdir(t, filepath.Join(root, "jobs"))
			symlink(t, filepath.Join(root, "profile", "projects.md"), filepath.Join(root, sweepReport))
		},
	} {
		t.Run(name, func(t *testing.T) {
			root, outside := t.TempDir(), t.TempDir()
			mkdir(t, filepath.Join(root, "profile"))
			mine, theirs := filepath.Join(root, "profile", "projects.md"), filepath.Join(outside, "theirs.md")
			writeText(t, mine, "mine")
			writeText(t, theirs, "theirs")
			lay(t, root, outside)
			s, err := store.Open(root)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.CheckSweepReport(); !errors.Is(err, store.ErrLinked) {
				t.Errorf("CheckSweepReport = %v, want ErrLinked", err)
			}
			var path *os.PathError
			if _, err := s.WriteSweepReport([]byte("report")); !errors.Is(err, store.ErrLinked) || !errors.As(err, &path) {
				t.Errorf("WriteSweepReport = %v, want ErrLinked naming the path", err)
			}
			for file, want := range map[string]string{mine: "mine", theirs: "theirs"} {
				if b, err := os.ReadFile(file); err != nil || string(b) != want {
					t.Errorf("%s = %q, %v", file, b, err)
				}
			}
			for _, dir := range []string{outside, filepath.Join(root, "profile")} {
				if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
					t.Errorf("%s holds %v, %v; want what it held", dir, entries, err)
				}
			}
		})
	}
}

// swapFS puts a link at the report's path while the report is being written.
type swapFS struct {
	failingFS
	swap func()
}
type swapFile struct {
	*os.File
	swap func()
}

func (f swapFS) CreateTemp(dir, pattern string) (store.AtomicFile, error) {
	file, err := os.CreateTemp(dir, pattern)
	return swapFile{file, f.swap}, err
}
func (f swapFile) Sync() error { f.swap(); return f.File.Sync() }

func TestWriteSweepReportLooksAgainBeforeItPublishes(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	theirs := filepath.Join(outside, "theirs.md")
	s, err := store.OpenWithFileSystem(root, swapFS{failingFS{"none"}, func() { symlink(t, theirs, filepath.Join(root, sweepReport)) }})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.WriteSweepReport([]byte("report")); !errors.Is(err, store.ErrLinked) {
		t.Errorf("err = %v, want ErrLinked", err)
	}
	if entries, err := os.ReadDir(filepath.Join(root, "jobs")); err != nil || len(entries) != 1 {
		t.Errorf("jobs/ holds %v, %v; want only the link", entries, err)
	}
}

// Only what is inside the Workspace is judged: its own path may be a link, as a macOS
// temp folder's is.
func TestAWorkspaceReachedThroughALinkKeepsWorking(t *testing.T) {
	root := filepath.Join(t.TempDir(), "ws")
	symlink(t, t.TempDir(), root)
	mkdir(t, filepath.Join(root, "profile"))
	writeText(t, filepath.Join(root, "profile", "projects.md"), "Projects.\n")
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	for _, text := range []string{"first", "second"} {
		path, err := s.WriteSweepReport([]byte(text))
		if err != nil || path != filepath.Join(root, sweepReport) {
			t.Fatalf("WriteSweepReport = %q, %v", path, err)
		}
		if b, err := os.ReadFile(path); err != nil || string(b) != text {
			t.Errorf("report = %q, %v", b, err)
		}
	}
	if text, err := s.ProfileFileText("projects.md"); err != nil || text != "Projects.\n" {
		t.Errorf("ProfileFileText = %q, %v", text, err)
	}
}

func TestAProfileFileNeverComesFromOutside(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	mkdir(t, filepath.Join(root, "profile"))
	mkdir(t, filepath.Join(root, "notes"))
	writeText(t, filepath.Join(outside, "theirs.yml"), "ZEBRA")
	writeText(t, filepath.Join(root, "notes", "projects.md"), "Projects.\n")
	symlink(t, filepath.Join(outside, "theirs.yml"), filepath.Join(root, "profile", "form-answers.yml"))
	symlink(t, filepath.Join(root, "notes", "projects.md"), filepath.Join(root, "profile", "projects.md"))
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	if text, err := s.ProfileFileText("form-answers.yml"); !errors.Is(err, store.ErrOutsideWorkspace) || text != "" {
		t.Errorf("a link outside = %q, %v; want ErrOutsideWorkspace", text, err)
	}
	if text, err := s.ProfileFileText("projects.md"); err != nil || text != "Projects.\n" {
		t.Errorf("a link inside = %q, %v", text, err)
	}
	if _, err := s.ProfileFileText("phrasing-bank.md"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a missing file = %v, want os.ErrNotExist", err)
	}
}

func symlink(t *testing.T, to, at string) {
	t.Helper()
	if err := os.Symlink(to, at); err != nil {
		t.Fatal(err)
	}
}

func mkdir(t *testing.T, dir string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
}

func writeText(t *testing.T, path, text string) {
	t.Helper()
	if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}
