package store_test

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

var appliedAt = time.Date(2026, 2, 1, 14, 30, 0, 0, time.FixedZone("AEDT", 11*60*60))

func readManifest(t *testing.T, folder string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(folder, "sent", "manifest.yml"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// withMeta adds lines before the status_log of the sent Workspace's meta.yml.
func withMeta(t *testing.T, folder, lines string) {
	t.Helper()
	meta := "title: Role\ncompany: Company\ntrack: SWE\n" + lines + "status_log:\n  - {status: Draft, at: 2026-01-01T00:00:00Z}\n"
	if err := os.WriteFile(filepath.Join(folder, "meta.yml"), []byte(meta), 0o600); err != nil {
		t.Fatal(err)
	}
}

// A move to Applied records what was sent: when, where, the employer's reference, the
// salary given and each copied file with its size.
func TestMoveToAppliedWritesTheManifest(t *testing.T) {
	t.Parallel()
	root, folder := sentWorkspace(t, copyMap(readyFiles))
	withMeta(t, folder, "url: https://jobs.example.test/1\nsource: seek\nsalary_expected: 160000\n"+
		"salary_basis: incl_super\nsalary_stated_as: \"$150k - $170k\"\n")
	s := openWorkspace(t, root)
	if _, err := s.MoveWithID(folder, store.StatusApplied, appliedAt, `REF "7"`); err != nil {
		t.Fatal(err)
	}
	want := `schema: 1
at: 2026-02-01T03:30:00Z
url: "https://jobs.example.test/1"
source: "seek"
application_id: "REF \"7\""
salary_expected: 160000
salary_basis: incl_super
salary_stated_as: "$150k - $170k"
files:
  - {path: "resume.md", bytes: 6}
  - {path: "cover-letter.md", bytes: 6}
  - {path: "jd.md", bytes: 2}
  - {path: "out/Owner Resume Role.pdf", bytes: 11}
  - {path: "out/Owner Role Cover Letter.pdf", bytes: 11}
`
	if got := readManifest(t, folder); got != want {
		t.Fatalf("manifest.yml =\n%s\nwant\n%s", got, want)
	}
	testenv.PrivateFiles(t, func(t *testing.T) {
		info, err := os.Stat(filepath.Join(folder, "sent", "manifest.yml"))
		if err != nil || info.Mode().Perm() != 0o600 {
			t.Fatalf("manifest mode = %v, %v; want 0600", info, err)
		}
	})
}

// Nothing unknown gets a line, and a copy of no files still says so.
func TestManifestLeavesOutWhatIsNotKnown(t *testing.T) {
	t.Parallel()
	root, folder := sentWorkspace(t, map[string]string{})
	s := openWorkspace(t, root)
	if _, err := s.Move(folder, store.StatusApplied, appliedAt); err != nil {
		t.Fatal(err)
	}
	if got, want := readManifest(t, folder), "schema: 1\nat: 2026-02-01T03:30:00Z\nfiles: []\n"; got != want {
		t.Fatalf("manifest.yml = %q, want %q", got, want)
	}
}

// A manifest that cannot be written leaves no sent/ and moves nothing.
func TestManifestFailureLeavesNothing(t *testing.T) {
	t.Parallel()
	root, folder := sentWorkspace(t, map[string]string{"resume.md": "resume"})
	n := 0
	s, err := openFS(t, root, sentFS{failAt: 2, n: &n}) // the resume, then the manifest
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Move(folder, store.StatusApplied, appliedAt); err == nil {
		t.Fatal("injected failure not returned")
	}
	if _, err := os.Lstat(filepath.Join(folder, "sent")); !os.IsNotExist(err) {
		t.Fatalf("sent/ exists: %v", err)
	}
	noStaging(t, folder)
}

// An existing sent/ is kept as it is, and the move says so.
func TestMoveSaysItKeptAnEarlierSent(t *testing.T) {
	t.Parallel()
	root, folder := sentWorkspace(t, map[string]string{"resume.md": "new", "sent/resume.md": "earlier"})
	s := openWorkspace(t, root)
	r, err := s.Move(folder, store.StatusApplied, appliedAt)
	if err != nil || !r.Wrote || !r.KeptSent || r.MadeSent {
		t.Fatalf("Move = %+v, %v; want wrote and kept", r, err)
	}
	if _, err := os.Lstat(filepath.Join(folder, "sent", "manifest.yml")); !os.IsNotExist(err) {
		t.Fatalf("manifest.yml added to an existing sent/: %v", err)
	}
}

// An application ID that no new sent/ would record is refused before anything changes.
func TestApplicationIDIsNeverDropped(t *testing.T) {
	t.Parallel()
	applied := sentDraftMeta + "  - {status: Applied, at: 2026-01-02T00:00:00Z}\n"
	for _, tc := range []struct {
		name, status, meta string
		files              map[string]string
	}{
		{"sent already there", store.StatusApplied, sentDraftMeta, map[string]string{"sent/resume.md": "earlier"}},
		{"already Applied", store.StatusApplied, applied, map[string]string{}},
		{"another Status", store.StatusInterviewing, sentDraftMeta, map[string]string{}},
	} {
		root, folder := sentWorkspace(t, tc.files)
		meta := filepath.Join(folder, "meta.yml")
		if err := os.WriteFile(meta, []byte(tc.meta), 0o600); err != nil {
			t.Fatal(err)
		}
		s := openWorkspace(t, root)
		before := metaText(t, s, folder)
		if _, err := s.MoveWithID(folder, tc.status, appliedAt, "REF-7"); !errors.Is(err, store.ErrNoNewSent) {
			t.Errorf("%s: err = %v, want ErrNoNewSent", tc.name, err)
		}
		if got := metaText(t, s, folder); got != before {
			t.Errorf("%s: the record changed: %q", tc.name, got)
		}
	}
}
