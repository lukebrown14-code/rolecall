package mcp_test

import (
	"reflect"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

func TestTrackSuggestionAppliesOnlyWithApproval(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := store.InitializeStarterWorkspace(root); err != nil {
		t.Fatal(err)
	}
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	testenv.AllowGuardrails(t, s)
	t.Cleanup(func() { _ = s.Close() })
	session := connect(t, mcp.Tools(s, defaultDays))
	list := func() any {
		return callTool(t, session, "list_tracks", map[string]any{}).StructuredContent
	}
	apply := func(name, id string, approved bool) *sdk.CallToolResult {
		t.Helper()
		result, err := session.CallTool(t.Context(), &sdk.CallToolParams{
			Name: "apply_track_suggestion",
			Arguments: map[string]any{
				"approved": approved, "create_track": true,
				"role": map[string]any{"id": id, "track": name, "category": "Engineering",
					"priority": "stretch", "titles": []string{"Platform Engineer", "SRE"},
					"search_terms": []string{"platform automation"}, "evidence": "Migrated CI pipelines",
					"gaps": "On-call experience unknown"},
				"positioning": map[string]any{"emphasis": "Automation", "tone": "Plain",
					"restrictions": "No on-call claims", "revision": 0},
			},
		})
		if err != nil || result == nil {
			t.Fatalf("apply suggestion: %v", err)
		}
		return result
	}
	before := list()
	if !apply("Management", "management", false).IsError || !reflect.DeepEqual(before, list()) {
		t.Fatal("declined suggestion changed Tracks")
	}
	if apply("Platform", "platform", true).IsError {
		t.Fatal("approved suggestion was refused")
	}
	positioning := callTool(t, session, "get_track_positioning", map[string]any{"name": "Platform"})
	got := positioning.StructuredContent.(map[string]any)
	if got["emphasis"] != "Automation" || got["restrictions"] != "No on-call claims" {
		t.Fatalf("saved positioning = %v", got)
	}
	roles, err := s.TargetRoles()
	if err != nil || len(roles) != 1 || roles[0].Evidence != "Migrated CI pipelines" ||
		!reflect.DeepEqual(roles[0].Titles, []string{"Platform Engineer", "SRE"}) ||
		!reflect.DeepEqual(roles[0].SearchTerms, []string{"platform automation"}) {
		t.Fatalf("saved roles = %+v, %v", roles, err)
	}
	after := list()
	if !apply("Duplicate role", "platform", true).IsError || !reflect.DeepEqual(after, list()) {
		t.Fatal("failed suggestion partially changed Tracks")
	}
}
