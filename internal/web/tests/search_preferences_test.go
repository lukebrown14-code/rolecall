package web_test

import (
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
	root := restartWorkspace(t)
	put(t, filepath.Join(root, "workspace.json"), `{"tracks":["Software","Platform"],"search_area":{"places":["Melbourne"],"remote":"in-places"},"sources":[{"name":"Local board","type":"manual"}]}`)
	if err := store.MigrateSettingsSQLite(root); err != nil {
		t.Fatal(err)
	}
	s := migratedSettings(t, root)
	m := signedInMover(t, startWithStore(t, s), root)
	desktop := settings{run: m.run, root: root, cookie: m.cookie, token: m.token}

	a, b := sdk.NewInMemoryTransports()
	server := mcp.NewServer("test", mcp.Tools(migratedSettings(t, root), func() int { return 14 }))
	session, err := server.Connect(t.Context(), b, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer session.Close()
	client, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil).Connect(t.Context(), a, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer client.Close()
	call := func(name string, args map[string]any) string {
		t.Helper()
		result, err := client.CallTool(t.Context(), &sdk.CallToolParams{Name: name, Arguments: args})
		if err != nil {
			t.Fatal(err)
		}
		body := result.Content[0].(*sdk.TextContent).Text
		if result.IsError {
			t.Fatal(body)
		}
		return body
	}

	const path = "/settings/search-preferences"
	form := desktop.get(path + "?category=search")
	revision := preferenceRevision(t, form)
	says(t, desktop.post(path, url.Values{
		"category": {"search"}, "rev": {revision}, "avoid": {"Java-heavy roles. Occasional Java is fine."},
	}), "Saved search preferences")
	inherited := call("get_search_preferences", map[string]any{"track": "Software"})
	says(t, inherited, "Java-heavy roles. Occasional Java is fine.", "Melbourne", "Local board", "inherited")
}

func preferenceRevision(t *testing.T, form string) string {
	t.Helper()
	match := regexp.MustCompile(`name="rev" value="([^"]+)"`).FindStringSubmatch(form)
	if match == nil {
		t.Fatalf("search preference form has no revision: %.400s", strings.TrimSpace(form))
	}
	return match[1]
}
