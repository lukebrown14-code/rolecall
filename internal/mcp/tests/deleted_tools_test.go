package mcp_test

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

type deletedOut struct {
	DeletedItem int64 `json:"deleted_item"`
}

type trackListOut struct {
	Tracks []struct {
		Name     string             `json:"name"`
		Paused   bool               `json:"paused"`
		Revision string             `json:"revision"`
		Roles    []store.TargetRole `json:"roles"`
	} `json:"tracks"`
}

type cvFileOut struct {
	Name        string `json:"name"`
	Version     string `json:"version"`
	DeletedItem int64  `json:"deleted_item"`
}

type deletedItemsOut struct {
	Items []store.DeletedItem `json:"items"`
}

func listTracks(t *testing.T, session *sdk.ClientSession) trackListOut {
	t.Helper()
	return decode[trackListOut](t, callTool(t, session, "list_tracks", map[string]any{}))
}

// trackRevision is the revision of name in list_tracks, or "" when it is not there.
func trackRevision(t *testing.T, session *sdk.ClientSession, name string) string {
	t.Helper()
	for _, track := range listTracks(t, session).Tracks {
		if track.Name == name {
			return track.Revision
		}
	}
	return ""
}

func deleted(t *testing.T, session *sdk.ClientSession, tool string, args map[string]any) int64 {
	t.Helper()
	out := decode[deletedOut](t, callTool(t, session, tool, args))
	if out.DeletedItem == 0 {
		t.Fatalf("%s kept nothing", tool)
	}
	return out.DeletedItem
}

func restoreItem(t *testing.T, session *sdk.ClientSession, item int64, current string) {
	t.Helper()
	decode[store.DeletedItem](t, callTool(t, session, "restore_deleted_item", map[string]any{"deleted_item": item, "current": current}))
}

func role(id, track string) map[string]any {
	return map[string]any{"id": id, "track": track, "category": "Design", "priority": "primary",
		"titles": []string{"Product Designer", "UX Designer"}, "search_terms": []string{"designer"},
		"evidence": "Portfolio", "gaps": "None"}
}

// A restored Track has its place, pause state, role families, positioning, search
// preferences and remembered skips.
func TestDeleteAndRestoreTrack(t *testing.T) {
	t.Parallel()
	session, s := profileSession(t)
	for _, call := range []struct {
		tool string
		args map[string]any
	}{
		{"create_track", map[string]any{"name": "Design"}},
		{"create_track", map[string]any{"name": "Research"}},
		{"save_target_role", role("designer", "Design")},
		{"save_track_positioning", map[string]any{"name": "Design", "emphasis": "Craft", "tone": "Plain", "restrictions": "", "revision": 0}},
		{"set_track_paused", map[string]any{"name": "Design", "paused": true}},
	} {
		if result := callTool(t, session, call.tool, call.args); result.IsError {
			t.Fatalf("%s: %s", call.tool, errorText(t, result))
		}
	}
	prefs, err := s.SearchPreferences("Design")
	if err != nil {
		t.Fatal(err)
	}
	salary := "AUD 150000"
	if err := s.SaveSearchPreferences("Design", prefs.Revision, store.SearchPreferenceValues{
		Salary: &salary, Thresholds: &store.DiscoveryThresholds{MinimumFit: store.RatingHigh}}, nil); err != nil {
		t.Fatal(err)
	}
	skipped := func() string {
		t.Helper()
		reason, err := s.DiscoverySkip(store.SkippedAd{Track: "Design", URL: "https://example.test/jobs/9", Company: "Fern", Title: "Designer", Reason: ""}, "An ad.")
		if err != nil {
			t.Fatal(err)
		}
		return reason.Reason
	}
	if _, err := s.DiscoverySkip(store.SkippedAd{Track: "Design", URL: "https://example.test/jobs/9", Company: "Fern", Title: "Designer", Reason: "too junior"}, "An ad."); err != nil {
		t.Fatal(err)
	}
	before := listTracks(t, session)
	positioning, err := s.TrackPositioning("Design")
	if err != nil {
		t.Fatal(err)
	}
	prefs, err = s.SearchPreferences("Design")
	if err != nil {
		t.Fatal(err)
	}

	revision := trackRevision(t, session, "Design")
	refusedWith(t, session, "delete_track", map[string]any{"name": "Design", "revision": revision, "confirmed": false}, mcp.Refused)
	refusedWith(t, session, "delete_track", map[string]any{"name": "Design", "revision": "stale", "confirmed": true}, mcp.Refused)
	refusedWith(t, session, "delete_track", map[string]any{"name": "Nowhere", "revision": revision, "confirmed": true}, mcp.NotFound)
	if !reflect.DeepEqual(before, listTracks(t, session)) {
		t.Fatal("a refused delete changed the Tracks")
	}
	item := deleted(t, session, "delete_track", map[string]any{"name": "Design", "revision": revision, "confirmed": true})
	if trackRevision(t, session, "Design") != "" {
		t.Fatal("the Track is still listed")
	}
	restoreItem(t, session, item, "")

	after := listTracks(t, session)
	// Restoring is a new revision of the Track, so only that may differ.
	for i := range after.Tracks {
		after.Tracks[i].Revision, before.Tracks[i].Revision = "", ""
	}
	if !reflect.DeepEqual(before, after) {
		t.Errorf("tracks = %+v, want %+v", after, before)
	}
	if got, err := s.TrackPositioning("Design"); err != nil || got != positioning {
		t.Errorf("positioning = %+v %v, want %+v", got, err, positioning)
	}
	if got, err := s.SearchPreferences("Design"); err != nil || !reflect.DeepEqual(got.Effective, prefs.Effective) || !reflect.DeepEqual(got.Origins, prefs.Origins) {
		t.Errorf("preferences = %+v %v, want %+v", got, err, prefs)
	}
	if got := skipped(); got != "too junior" {
		t.Errorf("skip = %q, want too junior", got)
	}
	refusedWith(t, session, "restore_deleted_item", map[string]any{"deleted_item": item}, mcp.Refused)
}

func TestATrackInUseIsNotDeleted(t *testing.T) {
	t.Parallel()
	session, _ := profileSession(t)
	revision := trackRevision(t, session, "SWE")
	got := failureOf(t, callTool(t, session, "delete_track", map[string]any{"name": "SWE", "revision": revision, "confirmed": true}))
	if got.Code != mcp.Refused || trackRevision(t, session, "SWE") != revision {
		t.Errorf("delete of a Track in use = %+v", got)
	}
}

func TestDeleteAndRestoreRoleFamily(t *testing.T) {
	t.Parallel()
	session, s := profileSession(t)
	decode[struct{}](t, callTool(t, session, "create_track", map[string]any{"name": "Design"}))
	// The last role family takes the catalogue with it, and restoring brings both back.
	only, err := s.TargetRoles()
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range only {
		deleted(t, session, "delete_target_role", map[string]any{"id": r.ID, "revision": r.Revision})
	}
	for _, id := range []string{"first", "second"} {
		if result := callTool(t, session, "save_target_role", role(id, "Design")); result.IsError {
			t.Fatal(errorText(t, result))
		}
	}
	before, err := s.TargetRoles()
	if err != nil {
		t.Fatal(err)
	}

	refusedWith(t, session, "delete_target_role", map[string]any{"id": "first", "revision": "stale"}, mcp.Refused)
	refusedWith(t, session, "delete_target_role", map[string]any{"id": "nobody", "revision": before[0].Revision}, mcp.NotFound)
	first := deleted(t, session, "delete_target_role", map[string]any{"id": "first", "revision": before[0].Revision})
	second := deleted(t, session, "delete_target_role", map[string]any{"id": "second", "revision": before[1].Revision})
	if roles, err := s.TargetRoles(); err != nil || len(roles) != 0 {
		t.Fatalf("roles = %v %v, want none", roles, err)
	}
	restoreItem(t, session, second, "")
	restoreItem(t, session, first, "")
	if after, err := s.TargetRoles(); err != nil || !reflect.DeepEqual(before, after) {
		t.Errorf("roles = %+v %v, want %+v", after, err, before)
	}
	refusedWith(t, session, "restore_deleted_item", map[string]any{"deleted_item": first}, mcp.Refused)
	refusedWith(t, session, "restore_deleted_item", map[string]any{"deleted_item": 999}, mcp.NotFound)
}

type readCVOut struct {
	Text     string `json:"text"`
	Revision string `json:"revision"`
}

func readCVText(t *testing.T, session *sdk.ClientSession, name string) readCVOut {
	t.Helper()
	return decode[readCVOut](t, callTool(t, session, "read_cv", map[string]any{"name": name}))
}

func writeCV(t *testing.T, session *sdk.ClientSession, text string) {
	t.Helper()
	if result := callTool(t, session, "write_cv", map[string]any{"name": "general", "markdown": text, "replace": true}); result.IsError {
		t.Fatal(errorText(t, result))
	}
}

func TestDeleteAndRestoreCV(t *testing.T) {
	t.Parallel()
	session, s := profileSession(t)
	writeCV(t, session, "# Alex Quinn\n")
	out := filepath.Join(s.Root(), "cv", "out", "general")
	if err := os.MkdirAll(out, 0o700); err != nil {
		t.Fatal(err)
	}
	pdf := filepath.Join(out, "Alex Quinn.pdf")
	if err := os.WriteFile(pdf, []byte("%PDF-1.7\nSynthetic\n%%EOF"), 0o600); err != nil {
		t.Fatal(err)
	}
	before, err := s.CVs()
	if err != nil {
		t.Fatal(err)
	}
	read := readCVText(t, session, "general")

	refusedWith(t, session, "delete_cv", map[string]any{"name": "general", "revision": "stale"}, mcp.Refused)
	refusedWith(t, session, "delete_cv", map[string]any{"name": "nobody", "revision": read.Revision}, mcp.NotFound)
	refusedWith(t, session, "delete_cv", map[string]any{"name": "../general", "revision": read.Revision}, mcp.Invalid)
	item := deleted(t, session, "delete_cv", map[string]any{"name": "general", "revision": read.Revision})
	for _, path := range []string{pdf, filepath.Join(s.Root(), "cv", "general.md")} {
		if _, err := os.Lstat(path); !os.IsNotExist(err) {
			t.Fatalf("%s is still there: %v", path, err)
		}
	}
	refusedWith(t, session, "restore_deleted_item", map[string]any{"deleted_item": item, "current": read.Revision}, mcp.Refused)
	restoreItem(t, session, item, "")
	// The files have their times back, so the PDF is no staler than it was.
	if after, err := s.CVs(); err != nil || !reflect.DeepEqual(before, after) {
		t.Errorf("CVs = %+v %v, want %+v", after, err, before)
	}
}

// Every text write_cv replaces can be brought back, not only the last one.
func TestEveryReplacedCVCanBeRestored(t *testing.T) {
	t.Parallel()
	session, _ := profileSession(t)
	writeCV(t, session, "# One\n")
	writeCV(t, session, "# Two\n")
	writeCV(t, session, "# Three\n")
	items := decode[deletedItemsOut](t, callTool(t, session, "list_deleted_items", map[string]any{})).Items
	if len(items) != 2 || items[0].Kind != "cv" || items[0].Name != "general" || items[0].Actor != "Harness" {
		t.Fatalf("items = %+v, want the two replaced texts as the Harness's", items)
	}
	first := items[1].ID
	refusedWith(t, session, "restore_deleted_item", map[string]any{"deleted_item": first, "current": "stale"}, mcp.Refused)
	refusedWith(t, session, "restore_deleted_item", map[string]any{"deleted_item": first}, mcp.Refused)
	restoreItem(t, session, first, readCVText(t, session, "general").Revision)
	if got := readCVText(t, session, "general").Text; got != "# One\n" {
		t.Errorf("text = %q, want # One", got)
	}
	// What the restore replaced is kept too.
	after := decode[deletedItemsOut](t, callTool(t, session, "list_deleted_items", map[string]any{})).Items
	if len(after) != 3 {
		t.Fatalf("items = %+v, want 3", after)
	}
	restoreItem(t, session, after[0].ID, readCVText(t, session, "general").Revision)
	if got := readCVText(t, session, "general").Text; got != "# Three\n" {
		t.Errorf("text = %q, want # Three", got)
	}
}

func TestReplaceRemoveAndRestoreGeneralCVFile(t *testing.T) {
	t.Parallel()
	session, s := profileSession(t)
	read := func() cvFileOut {
		t.Helper()
		return decode[cvFileOut](t, callTool(t, session, "read_general_cv_file", map[string]any{}))
	}
	attach := func(name, version string) cvFileOut {
		t.Helper()
		return decode[cvFileOut](t, callTool(t, session, "attach_general_cv_file", map[string]any{
			"name": name, "version": version, "content_base64": base64.StdEncoding.EncodeToString([]byte(name))}))
	}
	if got := read(); got != (cvFileOut{}) {
		t.Fatalf("read = %+v, want nothing attached", got)
	}
	first := attach("First.pdf", "")
	if first.Version == "" || first.DeletedItem != 0 {
		t.Fatalf("first = %+v", first)
	}
	refusedWith(t, session, "attach_general_cv_file", map[string]any{"name": "Second.pdf", "version": "", "content_base64": "eA=="}, mcp.Refused)
	refusedWith(t, session, "attach_general_cv_file", map[string]any{"name": "../Second.pdf", "version": first.Version, "content_base64": "eA=="}, mcp.Invalid)
	second := attach("Second.pdf", first.Version)
	if second.DeletedItem == 0 {
		t.Fatalf("second = %+v, want the file replaced kept", second)
	}

	refusedWith(t, session, "remove_general_cv_file", map[string]any{"version": first.Version}, mcp.Refused)
	removed := deleted(t, session, "remove_general_cv_file", map[string]any{"version": second.Version})
	refusedWith(t, session, "remove_general_cv_file", map[string]any{"version": ""}, mcp.NotFound)

	refusedWith(t, session, "restore_deleted_item", map[string]any{"deleted_item": removed, "current": second.Version}, mcp.Refused)
	restoreItem(t, session, removed, "")
	if got := read(); got.Name != "Second.pdf" || got.Version != second.Version {
		t.Errorf("restored = %+v, want %+v", got, second)
	}
	restoreItem(t, session, second.DeletedItem, second.Version)
	if got := read(); got.Name != "First.pdf" || got.Version != first.Version {
		t.Errorf("restored = %+v, want %+v", got, first)
	}
	entries, err := os.ReadDir(filepath.Join(s.Root(), "cv", "attached"))
	if err != nil {
		t.Fatal(err)
	}
	names := []string{}
	for _, entry := range entries {
		names = append(names, entry.Name())
	}
	if !slices.Equal(names, []string{"First.pdf"}) {
		t.Errorf("cv/attached = %v", names)
	}
}
