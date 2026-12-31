package mcp_test

import (
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// An old Workspace's empty status_log imports as a Lead with no Status date (#617).
func TestAnApplicationWithNoStatusHistoryIsReadAndMoved(t *testing.T) {
	t.Parallel()
	s, err := store.OpenWorkspace(testenv.EmptyHistoryWorkspace(t, "../../../fixtures"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	testenv.AllowGuardrails(t, s)
	session := newSession(t, s, pluginDir(t))
	id := map[string]any{"id": "Platform/no-entries"}

	got := decode[getOut](t, callTool(t, session, "get_application", id))
	if got.Malformed || len(got.StatusLog) != 0 || currentStatus(t, session, "Platform/no-entries") != "Lead" {
		t.Fatalf("get_application = %+v", got)
	}
	moved := decode[moveOut](t, callTool(t, session, "move_application", map[string]any{"id": "Platform/no-entries", "status": "Shortlisted"}))
	if !moved.Moved || currentStatus(t, session, "Platform/no-entries") != "Shortlisted" {
		t.Fatalf("move_application = %+v", moved)
	}
}
