package store_test

import (
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestSetTracksKeepsTheOtherSettings(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, `{"sources":[{"name":"a","type":"manual"}],"tracks":["SWE"],"blockers":["x"]}`)
	if err := s.SetTracks([]string{"Platform", "SWE"}); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Tracks()
	if !reflect.DeepEqual(got, []string{"Platform", "SWE"}) {
		t.Fatalf("tracks = %v", got)
	}
	if ws, _ := s.Settings(); ws.Sources != 1 || ws.Blockers != 1 {
		t.Fatalf("the other settings changed: %+v", ws)
	}
}

func TestSetTracksAddsTheKeyWhenMissing(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, `{"sources":[]}`)
	if err := s.SetTracks([]string{"SWE"}); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Tracks(); !reflect.DeepEqual(got, []string{"SWE"}) {
		t.Fatalf("tracks = %v", got)
	}
}

func TestSetTracksEmptyLeavesNoTracks(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, `{"tracks":["SWE"]}`)
	if err := s.SetTracks(nil); err != nil {
		t.Fatal(err)
	}
	if got, err := s.Tracks(); err != nil || len(got) != 0 {
		t.Fatalf("tracks = %v, %v", got, err)
	}
}

// A hand-edited tracks list is checked when the Workspace is imported with the rules
// Settings applies, so the filter never shows a blank or doubled Track; the error says
// which one and why.
func TestImportRejectsBlankDuplicateAndUntrimmedTrackNames(t *testing.T) {
	t.Parallel()
	for list, want := range map[string]string{
		`["SWE","SWE"]`:    "Track SWE is listed twice",
		`["SWE","swe"]`:    "Track swe is listed twice",
		`["SWE",""]`:       "Track name is empty",
		`["SWE"," Data "]`: "has spaces around it",
		`["a/b"]`:          "cannot contain /",
		`["x\u001b[2J"]`:   "control character",
	} {
		root := t.TempDir()
		writeWorkspaceJSON(t, root, `{"tracks":`+list+`}`)
		s, err := store.OpenWorkspace(root)
		if err == nil {
			_ = s.Close()
		}
		t.Cleanup(func() { _ = s.Close() })
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: %v, want %q", list, err, want)
		}
		if strings.Contains(err.Error(), "\x1b") {
			t.Fatalf("%q", err)
		}
	}
}

// SetTracks refuses any list the import would reject, so the app never stores a list it
// then refuses to load.
func TestSetTracksRefusesAListTracksWouldReject(t *testing.T) {
	t.Parallel()
	s := fixtureProfileStore(t)
	before, _ := s.Tracks()
	for _, tracks := range [][]string{{" SWE "}, {"SWE", "swe"}, {"a/b"}, {"x\x1b]0;y"}, {""}} {
		if err := s.SetTracks(tracks); err == nil {
			t.Fatalf("SetTracks(%q) accepted", tracks)
		}
	}
	if got, _ := s.Tracks(); !reflect.DeepEqual(got, before) {
		t.Fatalf("tracks changed to %v from %v", got, before)
	}
}

// AddTrack appends to the list, creating the first Track of an empty one.
func TestAddTrack(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, `{"tracks": []}`)
	for _, name := range []string{" Data ", "Data", "SWE"} {
		if err := s.AddTrack(name); err != nil {
			t.Fatal(err)
		}
	}
	if got, _ := s.Tracks(); !reflect.DeepEqual(got, []string{"Data", "SWE"}) {
		t.Fatalf("tracks = %q", got)
	}
}

// A new Track may not take the name of a folder jobs/ uses for something else: doctor and
// the folder check skip those, so its Applications would never be checked.
func TestANewTrackMayNotTakeAReservedFolderName(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, `{"tracks": ["SWE"]}`)
	for _, name := range []string{"_archive", "_Archive", "manual-sweeps", "Manual-Sweeps", ".git", "."} {
		if err := s.AddTrack(name); err == nil {
			t.Errorf("AddTrack(%q) accepted", name)
		}
	}
	if got, err := s.Tracks(); err != nil || !reflect.DeepEqual(got, []string{"SWE"}) {
		t.Fatalf("tracks = %q, %v", got, err)
	}
}

// A Workspace that already lists such a Track still opens and takes Leads on it, and
// renaming it is the way out.
func TestATrackWithAReservedNameCanBeRenamedAway(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, `{"tracks": ["manual-sweeps", ".hidden", "SWE"]}`)
	if err := s.SetTracks([]string{"SWE", "manual-sweeps", ".hidden"}); err != nil {
		t.Fatalf("reordering: %v", err)
	}
	if _, err := s.Create(store.CreateFields{Title: "Engineer", Company: "Acme", Track: "manual-sweeps"}, time.Now()); err != nil {
		t.Fatalf("a Lead on it: %v", err)
	}
	for old, name := range map[string]string{"manual-sweeps": "Sweeps", ".hidden": "Hidden"} {
		if _, err := s.RenameTrack(old, name); err != nil {
			t.Fatalf("renaming %s: %v", old, err)
		}
	}
	if got, err := s.Tracks(); err != nil || !reflect.DeepEqual(got, []string{"SWE", "Sweeps", "Hidden"}) {
		t.Fatalf("tracks = %q, %v", got, err)
	}
}
