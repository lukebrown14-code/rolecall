package store_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func captureStore(t *testing.T) *store.Store {
	t.Helper()
	s, err := store.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func TestCaptureSavesTheAdAndItsFacts(t *testing.T) {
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
	meta, _ := os.ReadFile(filepath.Join(folder, "meta.yml"))
	want := "schema: 1\ntitle: \"Engineer\"\ncompany: \"Acme\"\ntrack: \"SWE\"\naggregator_url: \"https://example.test/l/1\"\npay_min: \"95.5\"\nadded_by: \"agent\"\nstatus_log:\n  - {status: Lead, at: 2026-12-14T01:02:03Z}\n"
	if string(meta) != want {
		t.Errorf("meta.yml = %s\nwant %s", meta, want)
	}
	if jd, _ := os.ReadFile(filepath.Join(folder, "jd.md")); string(jd) != "The ad.\n" {
		t.Errorf("jd.md = %q", jd)
	}
}

func TestCaptureRefusesWhatANewLeadCannotHold(t *testing.T) {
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
	if entries, _ := os.ReadDir(s.Root()); len(entries) != 0 {
		t.Errorf("a refused capture left %v", entries)
	}
}

// Writers in one process take turns, so none runs out of attempts or loses its key.
func TestParallelPatchesAllLand(t *testing.T) {
	s := captureStore(t)
	folder, err := s.Create(store.CreateFields{Title: "Engineer", Company: "Acme", Track: "SWE"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	const writers = 40
	var wg sync.WaitGroup
	for i := range writers {
		wg.Go(func() {
			if err := s.Patch(folder, map[string]string{fmt.Sprintf("extra_%d", i): "x"}); err != nil {
				t.Errorf("writer %d: %v", i, err)
			}
		})
	}
	wg.Wait()
	meta, _ := os.ReadFile(filepath.Join(folder, "meta.yml"))
	if got := strings.Count(string(meta), "\nextra_"); got != writers {
		t.Errorf("%d of %d keys landed", got, writers)
	}
}

// stepFS fails the publications (renames into place) that fail names, counted from 1.
type stepFS struct {
	failingFS
	renames *int
	fail    func(n int) bool
}

func (f stepFS) Rename(a, b string) error {
	*f.renames++
	if f.fail(*f.renames) {
		return errors.New("disk full")
	}
	return os.Rename(a, b)
}

// Whatever fails, jd_completeness describes the jd.md beside it or is not set.
func TestReplaceJDNeverLeavesTheTwoDisagreeing(t *testing.T) {
	const oldAd, newAd = "A blurb.\n", "The whole ad.\n"
	for _, was := range []string{"blurb", "full", ""} {
		for _, hasAd := range []bool{true, false} {
			// Fail one write, or that write and every one after it, so the undo fails too.
			for step := 1; step <= 4; step++ {
				for name, fail := range map[string]func(int) bool{"once": func(n int) bool { return n == step }, "from then on": func(n int) bool { return n >= step }} {
					t.Run(fmt.Sprintf("%q ad=%v step %d %s", was, hasAd, step, name), func(t *testing.T) {
						root, renames := t.TempDir(), 0
						folder := filepath.Join(root, "jobs/SWE/acme")
						if err := os.MkdirAll(folder, 0o700); err != nil {
							t.Fatal(err)
						}
						meta := "schema: 1\ntitle: Engineer\ncompany: Acme\ntrack: SWE\n"
						if was != "" {
							meta += "jd_completeness: " + was + "\n"
						}
						os.WriteFile(filepath.Join(folder, "meta.yml"), []byte(meta+"status_log: []\n"), 0o600)
						if hasAd {
							os.WriteFile(filepath.Join(folder, "jd.md"), []byte(oldAd), 0o600)
						}
						s, err := store.OpenWithFileSystem(root, stepFS{failingFS{"none"}, &renames, fail})
						if err != nil {
							t.Fatal(err)
						}
						err = s.ReplaceJD(folder, newAd, "full")
						failed := renames >= step
						if (err != nil) != failed {
							t.Fatalf("err = %v after %d writes, failing at %d", err, renames, step)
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
						if !failed && (string(jd) != newAd || a.JDCompleteness != "full") {
							t.Errorf("succeeded with jd.md = %q, jd_completeness %q", jd, a.JDCompleteness)
						}
						if failed && name == "once" && (string(jd) == newAd || a.JDCompleteness != was) {
							t.Errorf("one failure was not undone: jd.md = %q, jd_completeness %q", jd, a.JDCompleteness)
						}
					})
				}
			}
		}
	}
}
