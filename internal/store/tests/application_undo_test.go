package store_test

import (
	"errors"
	"maps"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// editBackMeta is the record an undo must give back as it was, with a jd_completeness that
// describes jd.md.
const editBackMeta = "schema: 1\ntitle: Engineer\ncompany: Acme\ntrack: SWE\n" +
	"jd_completeness: summary\nstatus_log:\n  - {status: Applied, at: 2026-10-02T00:00:00Z}\n"

// metaText is the record in folder as meta.yml text.
func metaText(t *testing.T, s *store.Store, folder string) string {
	t.Helper()
	b, err := s.ReadText(folder, "meta.yml")
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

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
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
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

// recordRevision is the revision of the record in folder, which every write to it raises.
func recordRevision(t *testing.T, s *store.Store, folder string) int {
	t.Helper()
	var n int
	row := sqliteDB(t, s.Root()).QueryRow("SELECT revision FROM applications WHERE folder=?", "jobs/SWE/"+filepath.Base(folder))
	if err := row.Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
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
	t.Parallel()
	s, folder := editBench(t)
	orig := metaText(t, s, folder)
	others := otherFiles(t, folder)
	before, after := edited(t, s, folder, false, func() error {
		return s.Patch(folder, map[string]string{"title": "Staff Engineer", "fit": "Good"})
	})
	if err := s.PutEditBack(folder, before, after); err != nil {
		t.Fatal(err)
	}
	if got := metaText(t, s, folder); got != orig {
		t.Errorf("meta.yml is\n%q\nwant\n%q", got, orig)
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
	t.Parallel()
	s, folder := editBench(t)
	orig := metaText(t, s, folder)
	others := otherFiles(t, folder)
	before, after := edited(t, s, folder, true, func() error { return s.ReplaceJD(folder, "New ad.", "full") })
	if !strings.Contains(metaText(t, s, folder), "jd_completeness: \"full\"") {
		t.Fatal("the edit did not record the new completeness")
	}
	if err := s.PutEditBack(folder, before, after); err != nil {
		t.Fatal(err)
	}
	if got := readFile(t, filepath.Join(folder, "jd.md")); got != "Old ad.\r\n" {
		t.Errorf("jd.md is %q", got)
	}
	if got := metaText(t, s, folder); got != orig {
		t.Errorf("meta.yml is\n%q", got)
	}
	if got := otherFiles(t, folder); !maps.Equal(got, others) {
		t.Errorf("the undo touched sent/, out/, .previous/ or another file: %v", got)
	}
}

// An ad added where there was none is taken away again.
func TestPutEditBackRemovesAnAddedAd(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
	for name, c := range map[string]struct {
		change func(t *testing.T, s *store.Store, folder string)
		want   string
	}{
		"the record by another edit": {func(t *testing.T, s *store.Store, folder string) {
			if err := s.Patch(folder, map[string]string{"recruiter": "Hays"}); err != nil {
				t.Fatal(err)
			}
		}, "meta.yml"},
		"the record made broken": {func(t *testing.T, s *store.Store, folder string) {
			if err := setColumn(t, s, folder, "fit", "nonsense"); err != nil {
				t.Fatal(err)
			}
		}, ""},
		"jd.md": {func(t *testing.T, s *store.Store, folder string) {
			mustWrite(t, filepath.Join(folder, "jd.md"), "Somebody else's ad.\n")
		}, "jd.md"},
		"jd.md removed": {func(t *testing.T, s *store.Store, folder string) {
			if err := os.Remove(filepath.Join(folder, "jd.md")); err != nil {
				t.Fatal(err)
			}
		}, "jd.md"},
	} {
		t.Run(name, func(t *testing.T) {
			s, folder := editBench(t)
			before, after := edited(t, s, folder, true, func() error { return s.ReplaceJD(folder, "New ad.", "full") })
			c.change(t, s, folder)
			revision := recordRevision(t, s, folder)
			jd, jdErr := os.ReadFile(filepath.Join(folder, "jd.md"))
			err := s.PutEditBack(folder, before, after)
			var changed *store.EditChangedError
			switch {
			case c.want == "":
				// A record that no longer reads cannot be compared; the undo is refused as unreadable.
				if err == nil {
					t.Fatal("PutEditBack undid over a record that does not read")
				}
			case !errors.As(err, &changed) || changed.File != c.want:
				t.Fatalf("PutEditBack = %v, want it refused naming %s", err, c.want)
			}
			if recordRevision(t, s, folder) != revision {
				t.Error("a refused undo wrote the record")
			}
			if got, err := os.ReadFile(filepath.Join(folder, "jd.md")); string(got) != string(jd) || (err == nil) != (jdErr == nil) {
				t.Error("a refused undo wrote jd.md")
			}
		})
	}
}

// An undo stopped after the record stopped describing the ad is finished by the next try.
func TestPutEditBackFinishesAnUndoStoppedPartWay(t *testing.T) {
	t.Parallel()
	s, folder := editBench(t)
	orig := metaText(t, s, folder)
	before, after := edited(t, s, folder, true, func() error { return s.ReplaceJD(folder, "New ad.", "full") })
	if err := setColumn(t, s, folder, "jd_completeness", nil); err != nil {
		t.Fatal(err)
	}
	if err := s.PutEditBack(folder, before, after); err != nil {
		t.Fatal(err)
	}
	if metaText(t, s, folder) != orig || readFile(t, filepath.Join(folder, "jd.md")) != "Old ad.\r\n" {
		t.Error("the second try did not finish the undo")
	}
}

// Another program writing the record while the undo runs either goes after it, and is kept,
// or before it, and the undo is refused: its write is never lost.
func TestPutEditBackBesideASecondStore(t *testing.T) {
	// Not parallel: two writers take turns by the lock many times over.
	for range 20 {
		s, folder := editBench(t)
		orig := metaText(t, s, folder)
		other, err := store.OpenWorkspace(filepath.Dir(filepath.Dir(filepath.Dir(folder))))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = other.Close() })
		before, after := edited(t, s, folder, true, func() error { return s.ReplaceJD(folder, "New ad.", "full") })
		var wg sync.WaitGroup
		var undoErr, otherErr error
		var undoTook, otherTook time.Duration
		wg.Add(2)
		begun := time.Now()
		go func() { defer wg.Done(); undoErr = s.PutEditBack(folder, before, after); undoTook = time.Since(begun) }()
		go func() {
			defer wg.Done()
			otherErr = other.Patch(folder, map[string]string{"recruiter": "Hays"})
			otherTook = time.Since(begun)
		}()
		wg.Wait()
		if otherErr != nil {
			t.Fatalf("the other write failed after %v, the undo ended after %v (%v): %v", otherTook, undoTook, undoErr, otherErr)
		}
		meta := metaText(t, s, folder)
		if !strings.Contains(meta, `recruiter: "Hays"`) {
			t.Fatalf("the other program's write was lost: %q (undo: %v)", meta, undoErr)
		}
		var changed *store.EditChangedError
		switch {
		case undoErr == nil:
			// The undo went first: the other write is on top of the old text, ad and all.
			if want := strings.Replace(orig, "jd_completeness:", "recruiter: \"Hays\"\njd_completeness:", 1); meta != want {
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
