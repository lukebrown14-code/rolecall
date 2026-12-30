package store_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// legacyOrbit is a copy of the fixture Workspace, not yet imported, whose orbit meta.yml holds
// text, opened read-only as doctor and the import read it. It returns the Workspace root too.
func legacyOrbit(t *testing.T, text string) (s *store.Store, root, folder string) {
	t.Helper()
	root = t.TempDir()
	if err := testenv.PrepareSQLiteFixture(root, "../../../fixtures/workspace"); err != nil {
		t.Fatal(err)
	}
	folder = filepath.Join(root, "jobs/SWE/orbit")
	if err := os.WriteFile(filepath.Join(folder, "meta.yml"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s, root, folder
}

func TestYAMLEscapes(t *testing.T) {
	t.Parallel()
	text := "title: \"slash\\/ space\\  unicode\\u263A\\U0001F600\\N\\_\\L\\P\" # keep\ncompany: Acme\ntrack: SWE\nstatus_log: []\n"
	s, _, folder := legacyOrbit(t, text)
	a, err := s.Rescan(folder)
	if err != nil || a.Malformed != nil || a.Title != store.DisplayText("slash/ space  unicode☺😀\u0085\u00a0\u2028\u2029") {
		t.Fatalf("%+v %v", a, err)
	}
}

// A title with control characters is stored whole, escaped in the record's text; what the
// read hands the UI is cleaned.
func TestControlCharactersInATitleAreKeptAndCleaned(t *testing.T) {
	t.Parallel()
	s := fixtureProfileStore(t)
	folder := filepath.Join(s.Root(), "jobs/SWE/orbit")
	value := "control\x00\x1b\x7f\u0085\u2028 emoji😀"
	if err := s.Patch(folder, map[string]string{"title": value}); err != nil {
		t.Fatal(err)
	}
	if got := metaText(t, s, folder); !strings.Contains(got, `"control\u0000\u001B\u007F\u0085\u2028 emoji😀"`) {
		t.Fatalf("%q", got)
	}
	a, err := s.Rescan(folder)
	if err != nil || a.Malformed != nil || a.Title != store.DisplayText(value) || a.Title != "control  emoji😀" {
		t.Fatalf("%+v %v", a, err)
	}
}

func TestMigrationCommentReads(t *testing.T) {
	t.Parallel()
	text := "title: Engineer\ncompany: Acme\ntrack: SWE\nstatus_log:\n  - {status: Applied, at: 2026-01-01, approx: true}   # migration only\n"
	s, root, folder := legacyOrbit(t, text)
	a, _ := s.Rescan(folder)
	if a.Malformed != nil || a.AppliedDate == nil || !a.AppliedDate.Approx {
		t.Fatalf("%+v", a)
	}
	// The import keeps the entry, approximate date and all, and a later Status follows it.
	imported := openWorkspace(t, root)
	a, err := imported.Rescan(folder)
	if err != nil || a.AppliedDate == nil || !a.AppliedDate.Approx {
		t.Fatalf("after import %+v %v", a, err)
	}
	if _, err := imported.AppendStatus(folder, "Offer", time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	if got := metaText(t, imported, folder); !strings.Contains(got, "{status: Applied, at: 2026-01-01, approx: true}\n  - {status: Offer, at: 2026-11-11T00:00:00Z}") {
		t.Fatalf("%s", got)
	}
}

func TestYAMLRejectsGoOnlyEscapes(t *testing.T) {
	t.Parallel()
	for _, value := range []string{`"\101"`, `"\'" `, `"\uD800"`, `"\U00110000"`, `"\x1"`} {
		t.Run(value, func(t *testing.T) {
			text := "title: " + value + "\ncompany: Acme\ntrack: SWE\nstatus_log: []\n"
			s, root, folder := legacyOrbit(t, text)
			a, err := s.Rescan(folder)
			if err != nil || a.Malformed == nil {
				t.Fatalf("%+v %v", a, err)
			}
			if err := s.Patch(folder, map[string]string{"fit": "Good"}); err == nil {
				t.Fatal("patched malformed YAML")
			}
			if after, _ := os.ReadFile(filepath.Join(folder, "meta.yml")); string(after) != text {
				t.Fatal("changed malformed YAML")
			}
			// The import refuses it as well, so no record holds it.
			if imported, err := store.OpenWorkspace(root); err == nil {
				_ = imported.Close()
				t.Fatal("imported malformed YAML")
			}
		})
	}
}

func TestEmptyPlainScalar(t *testing.T) {
	t.Parallel()
	s, _, folder := legacyOrbit(t, "title: Engineer\ncompany: Acme\ntrack: SWE\nfit:    \nstatus_log: []\n")
	a, err := s.Rescan(folder)
	if err != nil || a.Malformed != nil || a.Fit != "" {
		t.Fatalf("%+v %v", a, err)
	}
}
