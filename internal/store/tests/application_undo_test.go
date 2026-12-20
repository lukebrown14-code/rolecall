package store_test

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// editBackMeta has what an undo must give back byte for byte: comments, an unknown key,
// odd spacing and a jd_completeness that describes jd.md.
const editBackMeta = "schema: 1\n# the Owner's note\ntitle:   Engineer   # as advertised\ncompany: Acme\ntrack: SWE\n" +
	"my_key: keep this   # unknown\njd_completeness: summary\nstatus_log:\n  - {status: Applied, at: 2026-10-02T00:00:00Z}\n\n# trailing\n"

// editBench is an Application with a sent/ copy, a built PDF and a kept .previous/ copy,
// none of which an undo may touch.
func editBench(t *testing.T) (*store.Store, string) {
	t.Helper()
	root := t.TempDir()
	folder := filepath.Join(root, "jobs", "SWE", "acme")
	for name, text := range map[string]string{
		"workspace.json":    `{"tracks":["SWE"]}`,
		"meta.yml":          editBackMeta,
		"jd.md":             "Old ad.\r\n",
		"sent/jd.md":        "Old ad.\r\n",
		"sent/meta.yml":     "frozen\n",
		"out/Resume.pdf":    "PDF",
		".previous/jd.md":   "Kept by an MCP client.\n",
		"notes.md":          "# Notes\n",
		"attached/resume/x": "mine",
	} {
		path := filepath.Join(folder, filepath.FromSlash(name))
		if name == "workspace.json" {
			path = filepath.Join(root, name)
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	return s, folder
}

// otherFiles is every file of folder but meta.yml and jd.md, with what it holds.
func otherFiles(t *testing.T, folder string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(folder, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || path == filepath.Join(folder, "meta.yml") || path == filepath.Join(folder, "jd.md") {
			return err
		}
		b, err := os.ReadFile(path)
		out[path] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// edited makes an edit as the desktop Edit does, and returns the files before and after it.
func edited(t *testing.T, s *store.Store, folder string, jd bool, write func() error) (before, after store.EditFiles) {
	t.Helper()
	before, err := s.ReadEditFiles(folder, jd)
	if err != nil {
		t.Fatal(err)
	}
	if err := write(); err != nil {
		t.Fatal(err)
	}
	after, err = s.ReadEditFiles(folder, jd)
	if err != nil {
		t.Fatal(err)
	}
	if after.Same(before) {
		t.Fatal("the edit changed nothing, so this test shows nothing")
	}
	return before, after
}

func TestPutEditBackRestoresEveryByte(t *testing.T) {
	s, folder := editBench(t)
	others := otherFiles(t, folder)
	before, after := edited(t, s, folder, false, func() error {
		return s.Patch(folder, map[string]string{"title": "Staff Engineer", "fit": "Good"})
	})
	if err := s.PutEditBack(folder, before, after); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(folder, "meta.yml")); got != editBackMeta {
		t.Errorf("meta.yml is\n%q\nwant\n%q", got, editBackMeta)
	}
	if got := otherFiles(t, folder); !maps.Equal(got, others) {
		t.Errorf("the undo touched another file: %v", got)
	}
	// Again: it is done, and nothing more is written.
	if err := s.PutEditBack(folder, before, after); err != nil {
		t.Errorf("a second undo: %v", err)
	}
}

func TestPutEditBackOfAReplacedAd(t *testing.T) {
	s, folder := editBench(t)
	others := otherFiles(t, folder)
	before, after := edited(t, s, folder, true, func() error { return s.ReplaceJD(folder, "New ad.", "full") })
	if !strings.Contains(readFile(t, filepath.Join(folder, "meta.yml")), "jd_completeness: \"full\"") {
		t.Fatal("the edit did not record the new completeness")
	}
	if err := s.PutEditBack(folder, before, after); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(folder, "jd.md")); got != "Old ad.\r\n" {
		t.Errorf("jd.md is %q", got)
	}
	if got := readFile(t, filepath.Join(folder, "meta.yml")); got != editBackMeta {
		t.Errorf("meta.yml is\n%q", got)
	}
	if got := otherFiles(t, folder); !maps.Equal(got, others) {
		t.Errorf("the undo touched sent/, out/, .previous/ or another file: %v", got)
	}
}

// An ad added where there was none is taken away again.
func TestPutEditBackRemovesAnAddedAd(t *testing.T) {
	s, folder := editBench(t)
	if err := os.Remove(filepath.Join(folder, "jd.md")); err != nil {
		t.Fatal(err)
	}
	before, after := edited(t, s, folder, true, func() error { return s.WriteDocument(folder, "jd.md", []byte("An ad.\n")) })
	if err := s.PutEditBack(folder, before, after); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(folder, "jd.md")); !os.IsNotExist(err) {
		t.Errorf("jd.md is still there: %v", err)
	}
}

func TestPutEditBackRefusesAFileChangedSince(t *testing.T) {
	for name, c := range map[string]struct {
		file, text string
		want       string
	}{
		"meta.yml by hand":     {"meta.yml", editBackMeta + "# mine\n", "meta.yml"},
		"meta.yml made broken": {"meta.yml", "schema: 1\nstatus_log: nonsense\n", "meta.yml"},
		"jd.md":                {"jd.md", "Somebody else's ad.\n", "jd.md"},
		"jd.md removed":        {"jd.md", "", "jd.md"},
	} {
		t.Run(name, func(t *testing.T) {
			s, folder := editBench(t)
			before, after := edited(t, s, folder, true, func() error { return s.ReplaceJD(folder, "New ad.", "full") })
			path := filepath.Join(folder, c.file)
			if c.text == "" {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			} else if err := os.WriteFile(path, []byte(c.text), 0o600); err != nil {
				t.Fatal(err)
			}
			meta, jd := readFile(t, filepath.Join(folder, "meta.yml")), ""
			if c.text != "" || c.file != "jd.md" {
				jd = readFile(t, filepath.Join(folder, "jd.md"))
			}
			err := s.PutEditBack(folder, before, after)
			var changed *store.EditChangedError
			if !errors.As(err, &changed) || changed.File != c.want {
				t.Fatalf("PutEditBack = %v, want it refused naming %s", err, c.want)
			}
			if readFile(t, filepath.Join(folder, "meta.yml")) != meta {
				t.Error("a refused undo wrote meta.yml")
			}
			if jd != "" && readFile(t, filepath.Join(folder, "jd.md")) != jd {
				t.Error("a refused undo wrote jd.md")
			}
		})
	}
}

// An undo stopped after meta.yml stopped describing the ad is finished by the next try.
func TestPutEditBackFinishesAnUndoStoppedPartWay(t *testing.T) {
	s, folder := editBench(t)
	before, after := edited(t, s, folder, true, func() error { return s.ReplaceJD(folder, "New ad.", "full") })
	meta := filepath.Join(folder, "meta.yml")
	blank := strings.Replace(readFile(t, meta), "jd_completeness: \"full\"\n", "", 1)
	if err := os.WriteFile(meta, []byte(blank), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := s.PutEditBack(folder, before, after); err != nil {
		t.Fatal(err)
	}
	if readFile(t, meta) != editBackMeta || readFile(t, filepath.Join(folder, "jd.md")) != "Old ad.\r\n" {
		t.Error("the second try did not finish the undo")
	}
}

// Another program writing meta.yml while the undo runs either goes after it, and is kept,
// or before it, and the undo is refused: its write is never lost.
func TestPutEditBackBesideASecondStore(t *testing.T) {
	for range 20 {
		s, folder := editBench(t)
		other, err := store.Open(filepath.Dir(filepath.Dir(filepath.Dir(folder))))
		if err != nil {
			t.Fatal(err)
		}
		before, after := edited(t, s, folder, true, func() error { return s.ReplaceJD(folder, "New ad.", "full") })
		var wg sync.WaitGroup
		var undoErr, otherErr error
		wg.Add(2)
		go func() { defer wg.Done(); undoErr = s.PutEditBack(folder, before, after) }()
		go func() { defer wg.Done(); otherErr = other.Patch(folder, map[string]string{"recruiter": "Hays"}) }()
		wg.Wait()
		if otherErr != nil {
			t.Fatal(otherErr)
		}
		meta := readFile(t, filepath.Join(folder, "meta.yml"))
		if !strings.Contains(meta, `recruiter: "Hays"`) {
			t.Fatalf("the other program's write was lost: %q (undo: %v)", meta, undoErr)
		}
		var changed *store.EditChangedError
		switch {
		case undoErr == nil:
			// The undo went first: the other write is on top of the old text, ad and all.
			if want := strings.Replace(editBackMeta, "status_log:", "recruiter: \"Hays\"\nstatus_log:", 1); meta != want {
				t.Errorf("meta.yml is %q, want %q", meta, want)
			}
			if readFile(t, filepath.Join(folder, "jd.md")) != "Old ad.\r\n" {
				t.Error("the undo did not put the ad back")
			}
		case errors.As(undoErr, &changed):
			if readFile(t, filepath.Join(folder, "jd.md")) != "New ad.\n" {
				t.Error("a refused undo wrote jd.md")
			}
		default:
			t.Fatal(undoErr)
		}
	}
}
