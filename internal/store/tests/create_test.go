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

func TestCreateRefusesReservedTrackNames(t *testing.T) {
	s := fixtureProfileStore(t)
	for _, track := range []string{"", ".", "..", "_archive", "a/b", `a\b`} {
		if _, err := s.Create(store.CreateFields{Title: "T", Company: "C", Track: track}, time.Now()); err == nil {
			t.Fatalf("Create accepted Track %q", track)
		}
	}
}

func TestCreateApplication(t *testing.T) {
	root := t.TempDir()
	if err := testenv.PrepareSQLiteFixture(root, "../../../fixtures/workspace"); err != nil {
		t.Fatal(err)
	}
	s := openWorkspace(t, root)
	if err := s.AddTrack("New"); err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 12, 0, 30, 0, 0, time.FixedZone("east", 11*3600))
	fields := store.CreateFields{Title: "Engineer #1", Company: "Acme", Track: "New", URL: "https://example.test", Closes: "2026-12-01", Fit: "Good"}
	folder, err := s.Create(fields, now)
	if err != nil {
		t.Fatal(err)
	}
	apps, err := s.Scan()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, a := range apps {
		if a.Folder == folder {
			found = true
			if a.Malformed != nil || a.Title != fields.Title || a.Company != fields.Company || a.Track != fields.Track || a.URL != fields.URL || a.Closes != fields.Closes || a.Fit != fields.Fit || a.Status != "Lead" || len(a.StatusLog) != 1 || a.StatusLog[0].At != "2026-11-11T13:30:00Z" {
				t.Fatalf("%+v", a)
			}
		}
	}
	if !found {
		t.Fatal("missing Application")
	}
	b, err := os.ReadFile(filepath.Join(folder, "jd.md"))
	if err != nil || len(b) != 0 {
		t.Fatalf("jd: %q %v", b, err)
	}
	// The record is in the database, so the folder holds only the documents.
	entries, _ := os.ReadDir(folder)
	if len(entries) != 1 {
		t.Fatal(entries)
	}
}

func TestCreateSlugAndCollisions(t *testing.T) {
	for _, tc := range []struct{ company, title, want string }{
		{"Acme, Inc.", "Senior Engineer!", "acme-inc-senior-engineer-2026-11-11"},
		{"  Acme  ", "-- Engineer --", "acme-engineer-2026-11-11"},
		{"Café 東京", "Déveloper", "caf-d-veloper-2026-11-11"},
		// No [a-z0-9] at all: a fallback word, never a name starting with "-".
		{"株式会社", "エンジニア", "application-2026-11-11"},
		// A pasted headline is cut at a word boundary, well under the 255-byte name limit.
		{"Acme", strings.Repeat("Engineer ", 30), "acme-engineer-engineer-engineer-engineer-engineer-engineer-2026-11-11"},
	} {
		t.Run(tc.want, func(t *testing.T) {
			root := t.TempDir()
			if err := testenv.PrepareSQLiteFixture(root, "../../../fixtures/workspace"); err != nil {
				t.Fatal(err)
			}
			s := openWorkspace(t, root)
			for _, suffix := range []string{"", "-2", "-3"} {
				folder, err := s.Create(store.CreateFields{Company: tc.company, Title: tc.title, Track: "SWE"}, time.Date(2026, 11, 11, 0, 0, 0, 0, time.UTC))
				if err != nil {
					t.Fatal(err)
				}
				if filepath.Base(folder) != tc.want+suffix {
					t.Fatal(folder)
				}
				b, err := s.ReadText(folder, "meta.yml")
				if err != nil {
					t.Fatal(err)
				}
				for _, key := range []string{"url:", "closes:", "fit:"} {
					if strings.Contains(string(b), key) {
						t.Fatal(string(b))
					}
				}
			}
		})
	}
}
