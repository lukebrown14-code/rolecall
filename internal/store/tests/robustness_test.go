package store_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// Two employers advertising one title through the same agency are not one ad; with no
// company stated, the recruiter stands in for it.
func TestLikelyDuplicatesNeedsMoreThanASharedRecruiter(t *testing.T) {
	t.Parallel()
	s := fixtureProfileStore(t) // lead-contract: Quokka Energy via Wattle Talent, Data Engineer
	if got, _ := s.LikelyDuplicates("Other Co", "Wattle Talent", "Data Engineer", "", ""); len(got) != 0 {
		t.Errorf("shared recruiter alone matched %d", len(got))
	}
	if got, _ := s.LikelyDuplicates("", "Wattle Talent", "Data Engineer", "", ""); len(got) != 1 {
		t.Errorf("recruiter with no company matched %d, want 1", len(got))
	}
}

// One record that does not read is one Malformed Application; the rest still scan.
func TestScanMarksAnUnreadableRecordMalformed(t *testing.T) {
	t.Parallel()
	s := fixtureProfileStore(t)
	before, err := s.Scan()
	if err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(s.Root(), "jobs", "SWE", "orbit")
	if err := setColumn(t, s, bad, "fit", "nonsense"); err != nil {
		t.Fatal(err)
	}
	after, err := s.Scan()
	if err != nil {
		t.Fatalf("Scan aborted: %v", err)
	}
	if len(after) != len(before) {
		t.Fatalf("Scan = %d Applications, want %d", len(after), len(before))
	}
	malformed := 0
	for _, a := range after {
		if a.Malformed != nil {
			malformed++
			if a.Folder != bad {
				t.Errorf("%s is Malformed", a.Folder)
			}
		}
	}
	if malformed != 1 {
		t.Fatalf("%d Applications Malformed, want the one", malformed)
	}
}

// A symlinked doc is not the harness's file: it does not count and is not read.
func TestSymlinkedDocsAreNotRead(t *testing.T) {
	t.Parallel()
	s := fixtureProfileStore(t)
	outside := filepath.Join(t.TempDir(), "secret.md")
	text := strings.Repeat("Run our data platform end to end. ", 10)
	if err := os.WriteFile(outside, []byte(text+"\n## Gaps\n- secret gap\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	folder := writeLead(t, s, "linked", leadHead)
	for _, name := range []string{"jd.md", "fit.md"} {
		if err := os.Symlink(outside, filepath.Join(folder, name)); err != nil {
			t.Fatal(err)
		}
	}
	a := rescan(t, s, folder)
	if a.HasJD || a.JDHasText || a.HasFit {
		t.Fatalf("symlinked docs counted: %+v", a)
	}
	if got, _ := s.LikelyDuplicates("Elsewhere", "", "Something else", text, ""); len(got) != 0 {
		t.Errorf("symlinked jd.md matched")
	}
	a.HasFit = true // even if a caller claims a fit.md, the symlink is not read
	if gaps := s.CommonGaps([]store.Application{a}); len(gaps) != 0 {
		t.Errorf("symlinked fit.md read: %v", gaps)
	}
}

// A rename the database refuses changes nothing, and running it again finishes it.
func TestRenameTrackFailingChangesNothingAndResumes(t *testing.T) {
	t.Parallel()
	s := fixtureProfileStore(t)
	db := sqliteDB(t, s.Root())
	onSWE := func() int { return onTrack(t, s, "SWE") }
	was := onSWE()
	if _, err := db.Exec("CREATE TRIGGER disk_full BEFORE UPDATE ON tracks BEGIN SELECT RAISE(ABORT,'disk full'); END"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RenameTrack("SWE", "Engineering"); err == nil {
		t.Fatal("a failing rename reported success")
	}
	if tracks, _ := s.Tracks(); tracks[0] != "SWE" || onSWE() != was {
		t.Fatalf("a failed rename changed the Workspace: %v, %d on SWE of %d", tracks, onSWE(), was)
	}
	if _, err := db.Exec("DROP TRIGGER disk_full"); err != nil {
		t.Fatal(err)
	}
	res, err := s.RenameTrack("SWE", "Engineering")
	if err != nil {
		t.Fatal(err)
	}
	if res.Applications != was || !res.Roles {
		t.Fatalf("resumed rename = %+v, want all %d Applications and the role", res, was)
	}
	if impact, _ := s.TrackRenameImpact("SWE"); impact.Applications != 0 || impact.Roles {
		t.Fatalf("left on SWE: %+v", impact)
	}
	if tracks, _ := s.Tracks(); tracks[0] != "Engineering" {
		t.Fatalf("tracks = %v", tracks)
	}
}

// An ad with no company and no recruiter names no employer, so a shared title alone is no
// duplicate.
func TestLikelyDuplicatesNeedsAnEmployerToMatchATitle(t *testing.T) {
	t.Parallel()
	s := fixtureProfileStore(t) // lead-contract: Quokka Energy via Wattle Talent, Data Engineer
	// A saved ad that names a company but no recruiter, as most do.
	writeLead(t, s, "no-recruiter", savedMeta("Acme", ""))
	if got, _ := s.LikelyDuplicates("", "", "Engineer", "", ""); len(got) != 0 {
		t.Errorf("an ad naming no employer matched %d", len(got))
	}
	if got, _ := s.LikelyDuplicates("Acme", "", "Engineer", "", ""); len(got) != 1 {
		t.Errorf("the same employer and title matched %d, want 1", len(got))
	}
}
