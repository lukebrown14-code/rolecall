package screens_test

import (
	"encoding/json"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

func TestTrackSearchPreferencesAcrossDesktopAndMCP(t *testing.T) {
	t.Parallel()
	productionWorkspaces(t, checkSearchPreferences)
}

func checkSearchPreferences(t *testing.T, root string, upgrade bool) {
	put(t, filepath.Join(root, "workspace.json"), `{"tracks":["Software","Platform","SWE"],"search_area":{"places":["Melbourne"],"remote":"in-places"},"sources":[{"name":"Local board","type":"manual"}]}`)
	if upgrade {
		downgradeWorkspace(t, root)
	}
	s := openProduction(t, root)
	m := signedInMover(t, startWithStore(t, s), root)
	desktop := settings{run: m.run, root: root, cookie: m.cookie, token: m.token}

	invoke := preferenceClient(t, root)
	call := func(name string, args map[string]any) string { return invoke(name, args, false) }
	get := func(track string) store.SearchPreferences {
		t.Helper()
		var prefs store.SearchPreferences
		if err := json.Unmarshal([]byte(call("get_search_preferences", map[string]any{"track": track})), &prefs); err != nil {
			t.Fatal(err)
		}
		return prefs
	}

	savePreference := func(track, key, value string) string {
		return desktop.post("/settings/preference", url.Values{"track": {track}, "key": {key}, "value": {value}})
	}
	share := func(track, category, mode string) string {
		return desktop.post("/settings/track/override", url.Values{"track": {track}, "category": {category}, "mode": {mode}})
	}
	// chosen is what a Track's page says of one category: shared with Job search, or its own.
	chosen := func(track, label string) string {
		_, after, _ := strings.Cut(desktop.get("/settings?page=tracks&track="+track), `role="group" aria-label="`+label+`"`)
		return pressed(after)
	}
	says(t, savePreference("", "avoid", "Java-heavy roles. Occasional Java is fine."), "Saved · Avoid")
	inherited := call("get_search_preferences", map[string]any{"track": "Software"})
	says(t, inherited, "Java-heavy roles. Occasional Java is fine.", "Melbourne", "Local board", "inherited")
	says(t, desktop.get("/settings?page=job-search"), "Occasional Java is fine.")
	if got := chosen("Software", "What to look for"); got != "Same as Job search" {
		t.Fatalf("Software shows %q before it has its own", got)
	}

	software := get("Software")
	save := map[string]any{
		"track": "Software", "revision": software.Revision, "confirmed": false,
		"values": map[string]any{
			"salary":      "AUD 150,000 per year",
			"location":    map[string]any{"places": []string{"Sydney"}, "remote": "anywhere"},
			"arrangement": []string{"remote", "on-site"},
			"sources":     []string{},
			"search": map[string]any{
				"required": "Production ownership", "prefer": "Go",
				"avoid": "Occasional Java is fine", "deal_breaker": "Java-heavy roles",
			},
		},
	}
	says(t, invoke("save_search_preferences", save, true), "confirmation")
	if got := get("Software"); got.Revision != software.Revision {
		t.Fatal("unconfirmed request changed preferences")
	}

	save["confirmed"] = true
	call("save_search_preferences", save)
	says(t, invoke("save_search_preferences", save, true), "search preferences changed")
	overridden := get("Software")
	for _, category := range []string{"salary", "location", "arrangement", "sources", "search"} {
		if overridden.Origins[category] != "override" {
			t.Errorf("Software %s origin = %q", category, overridden.Origins[category])
		}
	}
	if sources := overridden.Effective.Sources; sources == nil || len(*sources) != 0 {
		t.Fatalf("Software cannot explicitly override with no Sources: %v", sources)
	}
	platform := get("Platform")
	if platform.Effective.Search.Avoid != "Java-heavy roles. Occasional Java is fine." ||
		platform.Effective.Search.DealBreaker != "" || platform.Origins["search"] != "inherited" {
		t.Fatalf("Software preference leaked to Platform: %+v", platform.Effective.Search)
	}
	if got := chosen("Software", "What to look for"); got != "Different for Software" {
		t.Fatalf("Software shows %q with its own preferences", got)
	}
	says(t, desktop.get("/settings?page=tracks&track=Software"), "Production ownership", "Occasional Java is fine", "Java-heavy roles", "AUD 150,000 per year", "Remove Sydney")

	var temporary struct {
		Effective    store.SearchPreferenceValues `json:"effective"`
		Instructions string                       `json:"instructions"`
	}
	body := call("resolve_temporary_search", map[string]any{
		"track": "Software", "instructions": "Include stretch roles for this search",
		"values": map[string]any{"search": map[string]any{"prefer": "Occasional Java"}},
	})
	if err := json.Unmarshal([]byte(body), &temporary); err != nil {
		t.Fatal(err)
	}
	if temporary.Effective.Search == nil || temporary.Effective.Search.Prefer != "Occasional Java" ||
		temporary.Effective.Search.DealBreaker != "" || temporary.Effective.Salary == nil ||
		*temporary.Effective.Salary != "AUD 150,000 per year" || temporary.Instructions != "Include stretch roles for this search" {
		t.Fatalf("one-off search did not resolve with saved defaults: %s", body)
	}
	if got := get("Software"); got.Revision != overridden.Revision {
		t.Fatal("one-off request changed saved preferences")
	}

	shared := share("Software", "search", "same")
	says(t, shared, "Software · What to look for: same as Job search")
	reset := get("Software")
	if reset.Origins["search"] != "inherited" || reset.Origins["salary"] != "override" ||
		reset.Effective.Search.Avoid != platform.Effective.Search.Avoid {
		t.Fatal("reset did not restore only the selected category")
	}
	// Sharing it again was a mistake: Undo brings the Track's own words back.
	says(t, desktop.post("/undo?n="+undoSeq(t, shared), nil), "Undone ·")
	if back := get("Software"); back.Origins["search"] != "override" || back.Effective.Search.Required != "Production ownership" {
		t.Fatalf("undo left %+v from %s", back.Effective.Search, back.Origins["search"])
	}

	// Made different, a category starts as a copy and is then the Track's own.
	share("Platform", "location", "different")
	if got := get("Platform"); got.Origins["location"] != "override" || !slices.Equal(got.Effective.Location.Places, []string{"Melbourne"}) {
		t.Fatalf("Platform started from %+v (%s)", got.Effective.Location, got.Origins["location"])
	}
	says(t, savePreference("Platform", "remote", "in-country"), "Saved · Platform · Remote roles")
	if got := get("Platform"); got.Effective.Location.Remote != store.RemoteInCountry {
		t.Fatalf("Platform remote = %q, want in-country", got.Effective.Location.Remote)
	}
	if got := get("SWE"); got.Effective.Location.Remote == store.RemoteInCountry {
		t.Fatal("Platform's Remote roles leaked to SWE")
	}

	call("rename_track", map[string]any{"name": "Software", "new_name": "Engineering"})
	reopened, err := openProduction(t, root).SearchPreferences("Engineering")
	if err != nil || reopened.Effective.Salary == nil || *reopened.Effective.Salary != "AUD 150,000 per year" {
		t.Fatalf("Track rename or Workspace reopen lost the override: %v", err)
	}
}

func preferenceClient(t *testing.T, root string) func(string, map[string]any, bool) string {
	a, b := sdk.NewInMemoryTransports()
	s := openProduction(t, root)
	testenv.AllowGuardrails(t, s)
	server := mcp.NewServer("test", mcp.Tools(s, func() int { return 14 }))
	session, err := server.Connect(t.Context(), b, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })
	client, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil).Connect(t.Context(), a, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return func(name string, args map[string]any, wantError bool) string {
		t.Helper()
		result, err := client.CallTool(t.Context(), &sdk.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		body := result.Content[0].(*sdk.TextContent).Text
		if result.IsError != wantError {
			t.Fatalf("%s: unexpected result (is error = %v): %s", name, result.IsError, body)
		}
		return body
	}

}
