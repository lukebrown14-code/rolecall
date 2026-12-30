package store_test

import (
	"os"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// oldReleaseCounts is what each fixtures/old-releases Workspace holds, as built by its release
// (fixtures/old-releases/README.md). The test opens a temporary copy, so the fixture is never written.
type oldReleaseCounts struct {
	applications int
	statuses     map[string]int
	notes        int // Applications with a notes.md
	sent         int // Applications with a sent/ copy
	pdfs         int // built PDFs in out/
	cvs          int // general CVs with a built PDF
	evidence     int // Profile records of kind evidence
}

var oldReleaseFixtures = map[string]oldReleaseCounts{
	"v0.7.4": {applications: 5, statuses: map[string]int{"Lead": 1, "Draft": 1, "Applied": 1, "Interviewing": 1, "Rejected": 1},
		notes: 2, sent: 3, pdfs: 8, cvs: 1, evidence: 0},
	"v0.8.0": {applications: 5, statuses: map[string]int{"Lead": 1, "Draft": 1, "Applied": 1, "Interviewing": 1, "Rejected": 1},
		notes: 2, sent: 3, pdfs: 8, cvs: 1, evidence: 3},
	"v0.9.0": {applications: 5, statuses: map[string]int{"Lead": 1, "Draft": 1, "Applied": 1, "Interviewing": 1, "Rejected": 1},
		notes: 2, sent: 3, pdfs: 8, cvs: 1, evidence: 3},
	"v0.10.1": {applications: 5, statuses: map[string]int{"Lead": 1, "Draft": 1, "Applied": 1, "Interviewing": 1, "Rejected": 1},
		notes: 2, sent: 3, pdfs: 8, cvs: 1, evidence: 3},
}

func TestOldReleaseFixturesOpenWithTheirRecords(t *testing.T) {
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
				if sent != nil {
					got.sent++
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
