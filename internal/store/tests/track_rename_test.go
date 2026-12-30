package store_test

import (
	"database/sql"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
	_ "modernc.org/sqlite"
)

// trackOf reads the Track of the record in folder, as the meta.yml text the store renders.
func trackOf(t *testing.T, s *store.Store, folder string) string {
	t.Helper()
	b, err := s.ReadText(filepath.Join(s.Root(), folder), "meta.yml")
	if err != nil {
		t.Fatal(err)
	}
	for _, l := range strings.Split(string(b), "\n") {
		if v, ok := strings.CutPrefix(l, "track:"); ok {
			return strings.Trim(strings.TrimSpace(v), "\"")
		}
	}
	return ""
}

// writeArchived adds an archived Application on SWE to a Workspace that is not yet imported.
func writeArchived(t *testing.T, root string) {
	t.Helper()
	dir := filepath.Join(root, "jobs", "_archive", "gone")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	meta := "title: Gone\ncompany: Example\ntrack: SWE\nstatus_log:\n  - {status: Lead, at: 2026-01-01T00:00:00Z}\n"
	if err := os.WriteFile(filepath.Join(dir, "meta.yml"), []byte(meta), 0o600); err != nil {
		t.Fatal(err)
	}
}

// archivedStore imports the fixture Workspace plus one archived Application on SWE.
func archivedStore(t *testing.T) *store.Store {
	t.Helper()
	root := t.TempDir()
	if err := testenv.PrepareSQLiteFixture(root, "../../../fixtures/workspace"); err != nil {
		t.Fatal(err)
	}
	writeArchived(t, root)
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// onTrack counts the readable Applications Scan lists on a Track.
func onTrack(t *testing.T, s *store.Store, track string) int {
	t.Helper()
	apps, err := s.Scan()
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, a := range apps {
		if a.Track == track {
			n++
		}
	}
	return n
}

func TestRenameTrackRewritesApplicationsArchiveTracksAndRoles(t *testing.T) {
	t.Parallel()
	s := archivedStore(t)
	// The archived Application is not in Scan, so it comes on top of the count.
	want := onTrack(t, s, "SWE") + 1
	impact, err := s.TrackRenameImpact("SWE")
	if err != nil {
		t.Fatal(err)
	}
	if impact.Applications != want || !impact.Roles {
		t.Fatalf("impact = %+v, want %d Applications (archived one included) and a role", impact, want)
	}
	res, err := s.RenameTrack("SWE", "Engineering")
	if err != nil {
		t.Fatal(err)
	}
	if res.Applications != want || !res.Roles {
		t.Fatalf("result = %+v", res)
	}
	if got := trackOf(t, s, "jobs/SWE/orbit"); got != "Engineering" {
		t.Fatalf("orbit track = %q", got)
	}
	if got := trackOf(t, s, "jobs/_archive/gone"); got != "Engineering" {
		t.Fatalf("archived track = %q", got)
	}
	if _, err := os.Stat(filepath.Join(s.Root(), "jobs/SWE/orbit")); err != nil {
		t.Fatalf("folder moved: %v", err)
	}
	tracks, _ := s.Tracks()
	if !reflect.DeepEqual(tracks, []string{"Engineering", "Platform"}) {
		t.Fatalf("tracks = %v", tracks)
	}
	roles, err := s.TargetRoles()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, r := range roles {
		got[r.ID] = r.Track
	}
	if !reflect.DeepEqual(got, map[string]string{"backend": "Engineering", "sre": "Platform"}) {
		t.Fatalf("role Tracks = %v", got)
	}
}

// TrackUseAll counts every Track in one pass and agrees with the per-Track count.
func TestTrackUseAllCountsEveryTrack(t *testing.T) {
	t.Parallel()
	s := archivedStore(t)
	counts, err := s.TrackUseAll()
	if err != nil {
		t.Fatal(err)
	}
	for _, track := range []string{"SWE", "Platform"} {
		want, err := s.TrackUse(track)
		if err != nil {
			t.Fatal(err)
		}
		if counts[track] != want {
			t.Fatalf("%s: TrackUseAll=%d, TrackUse=%d", track, counts[track], want)
		}
	}
}

// A record whose fields do not read as an Application still has a Track, so a rename
// covers it with the rest.
func TestRenameTrackRenamesMalformedRecords(t *testing.T) {
	t.Parallel()
	s := fixtureProfileStore(t)
	db, err := sql.Open("sqlite", filepath.Join(s.Root(), "rolecall.sqlite")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec("UPDATE applications SET fit='nonsense' WHERE folder='jobs/SWE/orbit'"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.RenameTrack("SWE", "Engineering"); err != nil {
		t.Fatal(err)
	}
	var track string
	err = db.QueryRow("SELECT t.name FROM applications a JOIN tracks t ON t.id=a.track_id WHERE a.folder='jobs/SWE/orbit'").Scan(&track)
	if err != nil || track != "Engineering" {
		t.Fatalf("malformed record's Track = %q, %v; want Engineering", track, err)
	}
	if n, err := s.TrackUse("SWE"); err != nil || n != 0 {
		t.Fatalf("TrackUse(SWE) = %d, %v; want 0", n, err)
	}
}

func TestRenameTrackWithoutRolesFile(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := testenv.PrepareSQLiteFixture(root, "../../../fixtures/workspace"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(root, "jobs/roles.json")); err != nil {
		t.Fatal(err)
	}
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	want := onTrack(t, s, "Platform")
	res, err := s.RenameTrack("Platform", "Infra")
	if err != nil {
		t.Fatal(err)
	}
	if res.Roles || res.Applications != want {
		t.Fatalf("result = %+v, want %d Applications and no roles", res, want)
	}
}

func TestRenameTrackRefusesBadNamesBeforeWriting(t *testing.T) {
	t.Parallel()
	s := fixtureProfileStore(t)
	for _, name := range []string{"", "  ", "a/b", "platform", ".", "..", "_archive", "_Archive", "manual-sweeps", "Manual-Sweeps", ".git", `a\b`} {
		if _, err := s.RenameTrack("SWE", name); err == nil {
			t.Fatalf("%q accepted", name)
		}
	}
	if got := trackOf(t, s, "jobs/SWE/orbit"); got != "SWE" {
		t.Fatalf("changed on refusal: %q", got)
	}
	if _, err := s.RenameTrack("Nowhere", "Engineering"); err == nil {
		t.Fatal("renamed a Track the Workspace does not name")
	}
}

func TestRenameTrackAllowsChangingCaseOnly(t *testing.T) {
	t.Parallel()
	s := fixtureProfileStore(t)
	if _, err := s.RenameTrack("Platform", "PLATFORM"); err != nil {
		t.Fatal(err)
	}
	tracks, _ := s.Tracks()
	if !reflect.DeepEqual(tracks, []string{"SWE", "PLATFORM"}) {
		t.Fatalf("tracks = %v", tracks)
	}
}

// After import, Track counts come from SQLite and must agree with what the same Workspace's
// files gave before it: every Application on each Track, the archive included.
func TestTrackCountsSurviveTheImport(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS("../../../examples/workspace")); err != nil {
		t.Fatal(err)
	}
	writeArchived(t, root)
	legacy, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = legacy.Close() })
	tracks, err := legacy.Tracks()
	if err != nil || len(tracks) < 2 {
		t.Fatalf("tracks = %v, %v; want several", tracks, err)
	}
	apps, err := legacy.Scan()
	if err != nil {
		t.Fatal(err)
	}
	// Scan lists the readable Applications; the archived one added above comes on top.
	before := map[string]int{"SWE": 1}
	for _, a := range apps {
		before[a.Track]++
	}
	_ = legacy.Close()

	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	after, err := s.TrackUseAll()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(after, before) {
		t.Errorf("TrackUseAll = %v after import, %v before", after, before)
	}
	total := 0
	for _, track := range tracks {
		n, err := s.TrackUse(track)
		if err != nil || n != before[track] {
			t.Errorf("TrackUse(%s) = %d, %v; want %d", track, n, err, before[track])
		}
		total += n
		got, err := s.TrackRenameImpact(track)
		if err != nil || got.Applications != before[track] {
			t.Errorf("TrackRenameImpact(%s) = %+v, %v; want %d Applications", track, got, err, before[track])
		}
	}
	if total == 0 {
		t.Fatal("the example Workspace has no Applications on its Tracks")
	}
}
