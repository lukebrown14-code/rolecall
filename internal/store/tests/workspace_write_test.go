package store_test

import (
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

const areaSettings = `{"search_area":{"places":["Australia"],"remote":"in-places"},"tracks":["SWE"]}`

// A settings write through a Store from Expect is refused when the settings changed after
// they were read, so an open form never overwrites another writer's change.
func TestWorkspaceWriteRefusedWhenSettingsChanged(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, areaSettings)
	_, rev, err := s.SettingsRevision()
	if err != nil {
		t.Fatal(err)
	}
	// Another writer (the MCP server, another window) gets there first.
	if err := openWorkspace(t, s.Root()).SetTracks([]string{"SWE", "Data"}); err != nil {
		t.Fatal(err)
	}

	if err := s.Expect(rev).SetSearchArea([]string{"APAC"}, "anywhere"); !errors.Is(err, store.ErrWorkspaceChanged) {
		t.Fatalf("SetSearchArea = %v, want ErrWorkspaceChanged", err)
	}
	ws, _ := s.Settings()
	if !reflect.DeepEqual(ws.Tracks, []string{"SWE", "Data"}) || !reflect.DeepEqual(ws.Places, []string{"Australia"}) {
		t.Fatalf("the refused write changed the settings: %+v", ws)
	}
}

// The same write lands when nothing changed in between.
func TestWorkspaceWriteLandsWhenSettingsUnchanged(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, areaSettings)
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
	// Every other setting is kept.
	if !reflect.DeepEqual(ws.Tracks, []string{"SWE"}) {
		t.Fatalf("tracks = %v", ws.Tracks)
	}
}
