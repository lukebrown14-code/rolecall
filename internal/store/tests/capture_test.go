package store_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func captureStore(t *testing.T) *store.Store {
	t.Helper()
	return settingsStore(t, `{"tracks":["SWE"]}`)
}

// importWorkspace imports the Workspace folder at root into SQLite and closes it, so a test can
// reopen it with a failing file system.
func importWorkspace(t *testing.T, root string) {
	t.Helper()
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
}

// workspaceRoot is a new Workspace folder with only its settings, enough to be imported.
func workspaceRoot(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	writeText(t, filepath.Join(root, "workspace.json"), `{"tracks":["SWE"]}`)
	return root
}

// openWorkspace opens root as production does, imported into SQLite.
func openWorkspace(t *testing.T, root string) *store.Store {
	t.Helper()
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// openFS imports the Workspace folder at root, then opens it with fs, so a test can make the
// file system fail on what the imported Workspace still writes as files.
func openFS(t *testing.T, root string, fs store.FileSystem) (*store.Store, error) {
	t.Helper()
	importWorkspace(t, root)
	s, err := store.OpenWithFileSystem(root, fs)
	if err == nil {
		t.Cleanup(func() { _ = s.Close() })
	}
	return s, err
}

// failRecordWrites makes the database refuse every write of an Application record of the
// kind (UPDATE or INSERT), as a full disk would.
func failRecordWrites(t *testing.T, root, kind string) {
	t.Helper()
	trigger := "CREATE TRIGGER disk_full BEFORE " + kind + " ON applications BEGIN SELECT RAISE(ABORT,'disk full'); END"
	if _, err := sqliteDB(t, root).Exec(trigger); err != nil {
		t.Fatal(err)
	}
}

const leadLog = "status_log:\n  - {status: Lead, at: 2026-11-01T00:00:00Z}\n"

func TestCaptureSavesTheAdAndItsFacts(t *testing.T) {
	t.Parallel()
	s := captureStore(t)
	now := time.Date(2026, 12, 14, 1, 2, 3, 0, time.UTC)
	folder, err := s.Capture(map[string]string{"title": "Engineer", "company": "Acme", "track": "SWE", "added_by": "agent", "pay_min": "95.5",
		"aggregator_url": "https://example.test/l/1"}, "\nThe ad.\n\n", now)
	if err != nil {
		t.Fatal(err)
	}
	if want := filepath.Join(s.Root(), "jobs/SWE/acme-engineer-2026-12-14"); folder != want {
		t.Errorf("folder = %s, want %s", folder, want)
	}
	meta, _ := s.ReadText(folder, "meta.yml")
	want := "schema: 1\ntrack: \"SWE\"\ntitle: \"Engineer\"\ncompany: \"Acme\"\naggregator_url: \"https://example.test/l/1\"\npay_min: \"95.5\"\nadded_by: \"agent\"\nstatus_log:\n  - {status: Lead, at: 2026-12-14T01:02:03Z}\n"
	if string(meta) != want {
		t.Errorf("meta.yml = %s\nwant %s", meta, want)
	}
	if jd, _ := os.ReadFile(filepath.Join(folder, "jd.md")); string(jd) != "The ad.\n" {
		t.Errorf("jd.md = %q", jd)
	}
}

func TestCaptureRefusesWhatANewLeadCannotHold(t *testing.T) {
	t.Parallel()
	s := captureStore(t)
	for key, value := range map[string]string{
		"status_log": "[]", "filter_reason": "expired", "close_reason": "other", "made_up": "x", // not a new Lead's
		"closes": "soon", "pay_unit": "fortnight", // values the reader refuses
		"track": "../up", "title": " ",
	} {
		keys := map[string]string{"title": "Engineer", "company": "Acme", "track": "SWE"}
		keys[key] = value
		if folder, err := s.Capture(keys, "The ad.", time.Now()); err == nil {
			t.Errorf("%s: %q was saved in %s", key, value, folder)
		}
	}
	if entries, _ := os.ReadDir(filepath.Join(s.Root(), "jobs")); len(entries) != 0 {
		t.Errorf("a refused capture left %v", entries)
	}
}

// Writers in one process take turns, so none runs out of attempts or loses its key.
func TestParallelPatchesAllLand(t *testing.T) {
	// Not parallel: 40 writers queue for the lock, and beside other tests' disk flushes the
	// last of them outlasts its 10s.
	s := captureStore(t)
	folder, err := s.Create(store.CreateFields{Title: "Engineer", Company: "Acme", Track: "SWE"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	writers := 40
	if runtime.GOOS == "windows" {
		writers = 8 // a slow runner syncs too slowly for 40; the queue is the same
	}
	keys := []string{"recruiter", "posted_label", "source", "search_query", "location", "salary_stated_as"}
	var wg sync.WaitGroup
	for i := range writers {
		wg.Go(func() {
			if err := s.Patch(folder, map[string]string{keys[i%len(keys)]: fmt.Sprintf("writer %d", i)}); err != nil {
				t.Errorf("writer %d: %v", i, err)
			}
		})
	}
	wg.Wait()
	meta, _ := s.ReadText(folder, "meta.yml")
	for _, key := range keys {
		if !strings.Contains(string(meta), "\n"+key+": \"writer ") {
			t.Errorf("key %s did not land:\n%s", key, meta)
		}
	}
}

// stepFS fails the publications (renames into place) that fail names, counted from 1.
type stepFS struct {
	failingFS
	renames *int
	fail    func(n int) bool
}

func (f stepFS) Rename(a, b string) error {
	if strings.Contains(b, ".rolecall-saving-") { // on its way: only a name in use counts
		return os.Rename(a, b)
	}
	return f.place(a, b, os.Rename)
}

func (f stepFS) RenameNew(a, b string) error { return f.place(a, b, store.OSFiles{}.RenameNew) }

func (f stepFS) Swap(a, b string) error { return f.place(a, b, store.OSFiles{}.Swap) }

// place gives a file a name that is in use.
func (f stepFS) place(a, b string, rename func(string, string) error) error {
	*f.renames++
	if f.fail(*f.renames) {
		return errors.New("disk full")
	}
	return rename(a, b)
}

// failure is one way a write can fail: file number step from then on or only once, or the
// database refusing every update of the record.
type failure struct {
	name   string
	fail   func(n int) bool
	record bool
}

// failures lists every way the first four file writes can fail, and a record write.
func failures() []failure {
	list := []failure{{name: "record write", fail: func(int) bool { return false }, record: true}}
	for step := 1; step <= 4; step++ {
		list = append(list,
			failure{name: fmt.Sprintf("step %d once", step), fail: func(n int) bool { return n == step }},
			failure{name: fmt.Sprintf("step %d from then on", step), fail: func(n int) bool { return n >= step }})
	}
	return list
}

// Whatever fails, jd_completeness describes the jd.md beside it or is not set.
func TestReplaceJDNeverLeavesTheTwoDisagreeing(t *testing.T) {
	t.Parallel()
	const oldAd, newAd = "A blurb.\n", "The whole ad.\n"
	for _, was := range []string{"blurb", "full", ""} {
		for _, hasAd := range []bool{true, false} {
			for _, f := range failures() {
				t.Run(fmt.Sprintf("%q ad=%v %s", was, hasAd, f.name), func(t *testing.T) {
					root, renames := t.TempDir(), 0
					folder := filepath.Join(root, "jobs/SWE/acme")
					mkdir(t, folder)
					writeText(t, filepath.Join(root, "workspace.json"), `{"tracks":["SWE"]}`)
					meta := "schema: 1\ntitle: Engineer\ncompany: Acme\ntrack: SWE\n"
					if was != "" {
						meta += "jd_completeness: " + was + "\n"
					}
					writeText(t, filepath.Join(folder, "meta.yml"), meta+leadLog)
					if hasAd {
						writeText(t, filepath.Join(folder, "jd.md"), oldAd)
					}
					importWorkspace(t, root)
					if f.record {
						failRecordWrites(t, root, "UPDATE")
					}
					s, err := store.OpenWithFileSystem(root, stepFS{failingFS{"none"}, &renames, f.fail})
					if err != nil {
						t.Fatal(err)
					}
					t.Cleanup(func() { _ = s.Close() })
					defer func() { _ = s.Close() }()
					err = s.ReplaceJD(folder, newAd, "full")
					failed := false
					for n := 1; n <= renames; n++ {
						failed = failed || f.fail(n)
					}
					if !f.record && (err != nil) != failed {
						t.Fatalf("err = %v after %d writes, failing with %s", err, renames, f.name)
					}
					a, readErr := s.Rescan(folder)
					if readErr != nil || a == nil || a.Malformed != nil {
						t.Fatalf("Rescan = %+v, %v", a, readErr)
					}
					jd, _ := os.ReadFile(filepath.Join(folder, "jd.md"))
					describes := was
					if string(jd) == newAd {
						describes = "full"
					}
					if a.JDCompleteness != "" && a.JDCompleteness != describes {
						t.Errorf("jd.md = %q beside jd_completeness %q", jd, a.JDCompleteness)
					}
					if err == nil && (string(jd) != newAd || a.JDCompleteness != "full") {
						t.Errorf("succeeded with jd.md = %q, jd_completeness %q", jd, a.JDCompleteness)
					}
					once := f.record || strings.HasSuffix(f.name, "once")
					if err != nil && once && (string(jd) == newAd || a.JDCompleteness != was) {
						t.Errorf("one failure was not undone: jd.md = %q, jd_completeness %q", jd, a.JDCompleteness)
					}
				})
			}
		}
	}
}

// Whatever fails, a stop between the writes included, fit is the verdict of the fit.md
// beside it or is not set.
func TestReplaceFitNeverLeavesTheTwoDisagreeing(t *testing.T) {
	t.Parallel()
	const oldReasoning, newReasoning = "# Fit: Poor\n", "# Fit: Strong\n"
	for _, was := range []string{"Poor", "Strong", ""} {
		for _, f := range failures() {
			t.Run(fmt.Sprintf("%q %s", was, f.name), func(t *testing.T) {
				root, renames := t.TempDir(), 0
				folder := filepath.Join(root, "jobs/SWE/acme")
				mkdir(t, folder)
				writeText(t, filepath.Join(root, "workspace.json"), `{"tracks":["SWE"]}`)
				meta := "schema: 1\ntitle: Engineer\ncompany: Acme\ntrack: SWE\n"
				if was != "" {
					meta += "fit: " + was + "\n"
					writeText(t, filepath.Join(folder, "fit.md"), oldReasoning)
				}
				writeText(t, filepath.Join(folder, "meta.yml"), meta+leadLog)
				importWorkspace(t, root)
				if f.record {
					failRecordWrites(t, root, "UPDATE")
				}
				s, err := store.OpenWithFileSystem(root, stepFS{failingFS{"none"}, &renames, f.fail})
				if err != nil {
					t.Fatal(err)
				}
				t.Cleanup(func() { _ = s.Close() })
				defer func() { _ = s.Close() }()
				err = s.ReplaceFit(folder, []byte(newReasoning), "Strong")
				failed := false
				for n := 1; n <= renames; n++ {
					failed = failed || f.fail(n)
				}
				if !f.record && (err != nil) != failed {
					t.Fatalf("err = %v after %d writes, failing with %s", err, renames, f.name)
				}
				a, readErr := s.Rescan(folder)
				if readErr != nil || a == nil || a.Malformed != nil {
					t.Fatalf("Rescan = %+v, %v", a, readErr)
				}
				reasoning, _ := os.ReadFile(filepath.Join(folder, "fit.md"))
				gives := was
				if string(reasoning) == newReasoning {
					gives = "Strong"
				}
				if a.Fit != "" && a.Fit != gives {
					t.Errorf("fit.md = %q beside fit %q", reasoning, a.Fit)
				}
				if err == nil && (string(reasoning) != newReasoning || a.Fit != "Strong") {
					t.Errorf("succeeded with fit.md = %q, fit %q", reasoning, a.Fit)
				}
				once := f.record || strings.HasSuffix(f.name, "once")
				if err != nil && once && (string(reasoning) == newReasoning || a.Fit != was) {
					t.Errorf("one failure was not undone: fit.md = %q, fit %q", reasoning, a.Fit)
				}
			})
		}
	}
}

// A capture is its folder with both files or nothing at all: the jd.md write or the
// record write fails.
func TestAFailedCaptureLeavesNoFolder(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name   string
		fail   func(n int) bool
		record bool
	}{{"jd.md", func(n int) bool { return n == 1 }, false}, {"record", func(int) bool { return false }, true}} {
		t.Run(c.name, func(t *testing.T) {
			root, renames := t.TempDir(), 0
			writeText(t, filepath.Join(root, "workspace.json"), `{"tracks":["SWE"]}`)
			importWorkspace(t, root)
			if c.record {
				failRecordWrites(t, root, "INSERT")
			}
			s, err := store.OpenWithFileSystem(root, stepFS{failingFS{"none"}, &renames, c.fail})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = s.Close() })
			defer func() { _ = s.Close() }()
			keys := map[string]string{"title": "Engineer", "company": "Acme", "track": "SWE"}
			if folder, err := s.Capture(keys, "The ad.", time.Now()); err == nil || folder != "" {
				t.Fatalf("Capture = %q, %v; want the failure", folder, err)
			}
			if left, err := os.ReadDir(filepath.Join(root, "jobs", "SWE")); err != nil && !os.IsNotExist(err) || len(left) != 0 {
				t.Errorf("jobs/SWE holds %v, %v; want nothing", left, err)
			}
			if apps, err := s.Scan(); err != nil || len(apps) != 0 {
				t.Errorf("Scan = %d Applications, %v; want none", len(apps), err)
			}
		})
	}
}
