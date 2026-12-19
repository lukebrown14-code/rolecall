package store_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// A workspace.json write through a Store from Expect is refused when the file changed
// after it was read, so an open form never overwrites another writer's change.
func TestWorkspaceWriteRefusedWhenFileChanged(t *testing.T) {
	s := fixtureProfileStore(t)
	const before = `{"search_area":{"places":["Australia"],"remote":"in-places"},"tracks":["SWE"]}`
	writeWorkspaceJSON(t, s.Root(), before)
	_, rev, err := s.SettingsRevision()
	if err != nil {
		t.Fatal(err)
	}
	// Another writer (an editor, the MCP server, another tab) gets there first.
	const other = `{"search_area":{"places":["Australia"],"remote":"in-places"},"tracks":["SWE","Data"]}`
	writeWorkspaceJSON(t, s.Root(), other)

	if err := s.Expect(rev).SetSearchArea([]string{"APAC"}, "anywhere"); !errors.Is(err, store.ErrWorkspaceChanged) {
		t.Fatalf("SetSearchArea = %v, want ErrWorkspaceChanged", err)
	}
	if got := readWorkspaceJSON(t, s.Root()); got != other {
		t.Fatalf("the refused write changed the file:\n%s", got)
	}
}

// The same write lands when nothing changed in between.
func TestWorkspaceWriteLandsWhenFileUnchanged(t *testing.T) {
	s := fixtureProfileStore(t)
	writeWorkspaceJSON(t, s.Root(), `{"search_area":{"places":["Australia"],"remote":"in-places"},"tracks":["SWE"]}`)
	_, rev, err := s.SettingsRevision()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Expect(rev).SetSearchArea([]string{"APAC", "Sydney"}, "anywhere"); err != nil {
		t.Fatal(err)
	}
	ws, err := s.Settings()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(ws.Places, ",") != "APAC,Sydney" || ws.Remote != "anywhere" {
		t.Fatalf("settings = %+v", ws)
	}
	// Every other key and its place are kept.
	if got := readWorkspaceJSON(t, s.Root()); !strings.Contains(got, `"tracks"`) || !strings.HasPrefix(got, "{\n  \"search_area\"") {
		t.Fatalf("file = %s", got)
	}
}

// A missing file has its own revision, and a write made from it is refused once a file
// appears.
func TestWorkspaceWriteRefusedWhenAFileAppears(t *testing.T) {
	root := t.TempDir()
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	_, rev, err := s.SettingsRevision()
	if err != nil {
		t.Fatal(err)
	}
	writeWorkspaceJSON(t, root, `{"tracks":["SWE"]}`)
	if err := s.Expect(rev).SetTracks([]string{"Data"}); !errors.Is(err, store.ErrWorkspaceChanged) {
		t.Fatalf("SetTracks = %v, want ErrWorkspaceChanged", err)
	}
	if got := readWorkspaceJSON(t, root); got != `{"tracks":["SWE"]}` {
		t.Fatalf("the refused write changed the file: %s", got)
	}
}

// A workspace.json this build cannot parse names the file and the line, so the screen can
// show where it broke without losing data.
func TestSettingsRevisionNamesTheBrokenLine(t *testing.T) {
	root := t.TempDir()
	bad := "{\n  \"tracks\": [\"SWE\",],\n  \"schema\": 1\n}\n"
	if err := os.WriteFile(filepath.Join(root, "workspace.json"), []byte(bad), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	ws, rev, err := s.SettingsRevision()
	if err != nil {
		t.Fatal(err)
	}
	if ws.Err == nil || ws.ErrLine != 2 {
		t.Fatalf("Err = %v, ErrLine = %d; want an error on line 2", ws.Err, ws.ErrLine)
	}
	if !strings.HasSuffix(ws.Path, "workspace.json") {
		t.Fatalf("Path = %q", ws.Path)
	}
	if rev == "" {
		t.Fatal("a broken file still has a revision")
	}
	if err := s.Expect(rev).SetTracks([]string{"Data"}); err == nil {
		t.Fatal("a write to a broken file was allowed")
	}
	if got, _ := os.ReadFile(filepath.Join(root, "workspace.json")); string(got) != bad {
		t.Fatalf("the broken file was rewritten: %s", got)
	}
}
