package store_test

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// oldReleaseCounts is what each fixtures/old-releases Workspace holds, as built by its release
// (fixtures/old-releases/README.md). The test opens a temporary copy, so the fixture is never written.
type oldReleaseCounts struct {
	applications int
	statuses     map[string]int
	notes        int               // Applications with a notes.md
	sent         int               // Applications with a sent/ copy
	pdfs         int               // built PDFs in out/
	cvs          int               // general CVs with a built PDF
	evidence     int               // Profile records of kind evidence
	contact      map[string]string // Profile Contact fields the Owner must have
	sections     map[string]int    // Profile `##` section heading -> count
}

// oldReleaseContact is the Owner's Contact in every fixture.
var oldReleaseContact = map[string]string{"Name": "Alex Quinn", "Email": "alex.quinn@example.test", "Location": "Brisbane QLD"}

var oldReleaseFixtures = map[string]oldReleaseCounts{
	"v0.7.4": {applications: 5, statuses: map[string]int{"Lead": 1, "Draft": 1, "Applied": 1, "Interviewing": 1, "Rejected": 1},
		notes: 2, sent: 3, pdfs: 8, cvs: 1, evidence: 0, contact: oldReleaseContact,
		sections: map[string]int{"Contact": 3, "Headlines (approved per track)": 2, "Experience": 1, "Key Skills keyword pool": 8, "Facts that are NOT available": 1}},
	"v0.8.0": {applications: 5, statuses: map[string]int{"Lead": 1, "Draft": 1, "Applied": 1, "Interviewing": 1, "Rejected": 1},
		notes: 2, sent: 3, pdfs: 8, cvs: 1, evidence: 3, contact: oldReleaseContact, sections: map[string]int{"Contact": 3}},
	"v0.9.0": {applications: 5, statuses: map[string]int{"Lead": 1, "Draft": 1, "Applied": 1, "Interviewing": 1, "Rejected": 1},
		notes: 2, sent: 3, pdfs: 8, cvs: 1, evidence: 3, contact: oldReleaseContact, sections: map[string]int{"Contact": 3}},
	"v0.10.1": {applications: 5, statuses: map[string]int{"Lead": 1, "Draft": 1, "Applied": 1, "Interviewing": 1, "Rejected": 1},
		notes: 2, sent: 3, pdfs: 8, cvs: 1, evidence: 3, contact: oldReleaseContact, sections: map[string]int{"Contact": 3}},
}

// oldReleaseSent is the exact sorted sent/ listing for each Application with a sent copy, keyed by
// its folder name. Every fixture holds the same five files per Application.
var oldReleaseSent = map[string][]string{
	"brinehollow-water-plant-reliability-analyst-2026-12-30": sentFiles("Brinehollow Water", "Plant Reliability Analyst"),
	"ironbark-energy-asset-strategy-lead-2026-12-30":         sentFiles("Ironbark Energy", "Asset Strategy Lead"),
	"marrowdyke-foods-lubrication-engineer-2026-12-30":       sentFiles("Marrowdyke Foods", "Lubrication Engineer"),
}

func sentFiles(company, role string) []string {
	files := []string{
		"sent/cover-letter.md",
		"sent/jd.md",
		"sent/resume.md",
		"sent/out/Alex Quinn " + company + " " + role + " Cover Letter.pdf",
		"sent/out/Alex Quinn Resume " + company + " " + role + ".pdf",
	}
	slices.Sort(files)
	return files
}

func TestOldReleaseFixturesOpenWithTheirRecords(t *testing.T) {
	t.Parallel()
	for version, want := range oldReleaseFixtures {
		t.Run(version, func(t *testing.T) {
			root := t.TempDir()
			if err := os.CopyFS(root, os.DirFS("../../../fixtures/old-releases/"+version)); err != nil {
				t.Fatal(err)
			}
			s, err := store.OpenWorkspace(root)
			if err != nil {
				t.Fatalf("open copy: %v", err)
			}
			defer func() { _ = s.Close() }()

			apps, err := s.Scan()
			if err != nil {
				t.Fatal(err)
			}
			got := oldReleaseCounts{applications: len(apps), statuses: map[string]int{}}
			for _, a := range apps {
				got.statuses[a.Status]++
				got.pdfs += len(a.PDFs)
				notes, err := s.ReadNotes(a.Folder)
				if err != nil {
					t.Fatalf("notes %s: %v", a.Folder, err)
				}
				if notes.Text() != "" {
					got.notes++
				}
				sent, err := s.SentCopy(a.Folder)
				if err != nil {
					t.Fatalf("sent %s: %v", a.Folder, err)
				}
				name := filepath.Base(a.Folder)
				wantSent, hasSent := oldReleaseSent[name]
				if sent != nil {
					got.sent++
				}
				switch {
				case !hasSent && sent != nil:
					t.Errorf("%s: unexpected sent copy with %d files", name, len(sent.Files))
				case hasSent && sent == nil:
					t.Errorf("%s: no sent copy, want %d files", name, len(wantSent))
				case hasSent:
					var gotSent []string
					for _, f := range sent.Files {
						gotSent = append(gotSent, f.Path)
					}
					slices.Sort(gotSent)
					if !slices.Equal(gotSent, wantSent) {
						t.Errorf("%s: sent files = %q, want %q", name, gotSent, wantSent)
					}
				}
			}
			cvs, err := s.CVs()
			if err != nil {
				t.Fatal(err)
			}
			for _, cv := range cvs {
				if cv.PDF != "" {
					got.cvs++
				}
			}
			evidence, err := s.ProfileHistory("evidence")
			if err != nil {
				t.Fatal(err)
			}
			got.evidence = len(evidence)

			profile, err := s.Profile()
			if err != nil {
				t.Fatal(err)
			}
			if !profile.Exists {
				t.Errorf("profile master-profile.md not read")
			}
			for field, value := range want.contact {
				if profile.Contact[field] != value {
					t.Errorf("contact %s = %q, want %q", field, profile.Contact[field], value)
				}
			}
			sectionCounts := map[string]int{}
			for _, sec := range profile.Sections {
				sectionCounts[sec.Heading] = sec.Count
			}
			for heading, n := range want.sections {
				if got, ok := sectionCounts[heading]; !ok || got != n {
					t.Errorf("profile section %q = %d (present %v), want %d", heading, got, ok, n)
				}
			}

			if got.applications != want.applications {
				t.Errorf("applications = %d, want %d", got.applications, want.applications)
			}
			for status, n := range want.statuses {
				if got.statuses[status] != n {
					t.Errorf("status %s = %d, want %d", status, got.statuses[status], n)
				}
			}
			for name, pair := range map[string][2]int{
				"notes": {got.notes, want.notes}, "sent": {got.sent, want.sent},
				"pdfs": {got.pdfs, want.pdfs}, "cvs with PDF": {got.cvs, want.cvs},
				"evidence records": {got.evidence, want.evidence},
			} {
				if pair[0] != pair[1] {
					t.Errorf("%s = %d, want %d", name, pair[0], pair[1])
				}
			}
		})
	}
}
