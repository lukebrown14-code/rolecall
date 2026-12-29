package screens_test

import (
	"encoding/json"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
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

	const path = "/settings/search-preferences"
	form := desktop.get(path + "?category=search")
	revision := preferenceRevision(t, form)
	says(t, desktop.post(path, url.Values{
		"category": {"search"}, "rev": {revision}, "avoid": {"Java-heavy roles. Occasional Java is fine."},
	}), "Saved search preferences")
	inherited := call("get_search_preferences", map[string]any{"track": "Software"})
	says(t, inherited, "Java-heavy roles. Occasional Java is fine.", "Melbourne", "Local board", "inherited")
	says(t, desktop.get("/settings?group=Search"), path)
	says(t, desktop.get("/settings?group=Tracking"), path, "Software", "Platform")
	says(t, desktop.get(path+"?category=search&track=Software"), "Inherited from global defaults", "Occasional Java is fine.")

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
	searchForm := desktop.get(path + "?category=search&track=Software")
	says(t, searchForm, "Track override", "Reset to global defaults", "Production ownership", "Occasional Java is fine", "Java-heavy roles")
	says(t, desktop.get(path+"?category=salary&track=Software"), "AUD 150,000 per year")
	says(t, desktop.get(path+"?category=location&track=Software"), "Sydney", "Track override")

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

	says(t, desktop.post(path, url.Values{
		"track": {"Software"}, "category": {"search"}, "rev": {preferenceRevision(t, searchForm)}, "reset": {"true"},
	}), "Reset to global defaults")
	reset := get("Software")
	if reset.Origins["search"] != "inherited" || reset.Origins["salary"] != "override" ||
		reset.Effective.Search.Avoid != platform.Effective.Search.Avoid {
		t.Fatal("reset did not restore only the selected category")
	}

	location := desktop.get(path + "?category=location&track=Platform")
	says(t, location, `value="in-country"`, "In my country")
	says(t, desktop.post(path, url.Values{
		"track": {"Platform"}, "category": {"location"}, "rev": {preferenceRevision(t, location)},
		"places": {"Melbourne"}, "remote": {"in-country"},
	}), "Saved search preferences")
	if got := get("Platform"); got.Effective.Location.Remote != store.RemoteInCountry {
		t.Fatalf("Platform remote = %q, want in-country", got.Effective.Location.Remote)
	}

	call("rename_track", map[string]any{"name": "Software", "new_name": "Engineering"})
	reopened, err := openProduction(t, root).SearchPreferences("Engineering")
	if err != nil || reopened.Effective.Salary == nil || *reopened.Effective.Salary != "AUD 150,000 per year" {
		t.Fatalf("Track rename or Workspace reopen lost the override: %v", err)
	}
}

func preferenceRevision(t *testing.T, form string) string {
	t.Helper()
	match := regexp.MustCompile(`name="rev" value="([^"]+)"`).FindStringSubmatch(form)
	if match == nil {
		t.Fatalf("search preference form has no revision: %.400s", strings.TrimSpace(form))
	}
	return match[1]
}

func preferenceClient(t *testing.T, root string) func(string, map[string]any, bool) string {
	a, b := sdk.NewInMemoryTransports()
	server := mcp.NewServer("test", mcp.Tools(openProduction(t, root), func() int { return 14 }))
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
