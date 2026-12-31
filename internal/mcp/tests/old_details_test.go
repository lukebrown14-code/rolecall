package mcp_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// The lines of an old meta.yml that Rolecall does not use are not given to an AI client in
// this version (#636): an old salary may be private.
func TestOldDetailsAreNotGivenToAnAIClient(t *testing.T) {
	t.Parallel()
	s, err := store.OpenWorkspace(testenv.OldDetailsWorkspace(t, "../../../fixtures", testenv.UnknownKeys, testenv.OddFollowUp, testenv.UnlistedOnly, testenv.NoRecord))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	testenv.AllowGuardrails(t, s)
	session := connect(t, append(mcp.Tools(s, defaultDays), mcp.BuildTools(s, pluginDir(t))...))
	calls := []struct {
		tool string
		args map[string]any
	}{
		{"list_applications", map[string]any{}},
		{"check_workspace", map[string]any{}},
		{"get_settings", map[string]any{}},
	}
	for folder := range testenv.OldLines(testenv.UnknownKeys, testenv.OddFollowUp) {
		id := strings.TrimPrefix(folder, "jobs/")
		for tool, args := range map[string]map[string]any{
			"get_application":     {"id": id},
			"application_history": {"id": id},
		} {
			calls = append(calls, struct {
				tool string
				args map[string]any
			}{tool, args})
		}
	}
	for _, call := range calls {
		result := callTool(t, session, call.tool, call.args)
		if result.IsError {
			t.Fatalf("%s: %s", call.tool, errorText(t, result))
		}
		b, err := json.Marshal(result)
		if err != nil {
			t.Fatal(err)
		}
		for _, old := range []string{"150k", "Spoke to Robin", "nice team", "last   Tuesday", "old_details", "rolecall_import_notes"} {
			if strings.Contains(string(b), old) {
				t.Errorf("%s gives %q", call.tool, old)
			}
		}
	}
}
