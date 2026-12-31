package mcp_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAClientIsToldOfOldRecordsThatChanged(t *testing.T) {
	s := fixtureStore(t)
	if err := os.WriteFile(filepath.Join(s.Root(), "workspace.json"), []byte(`{"tracks":["Private words"]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	said := fmt.Sprint(callTool(t, newSession(t, s, pluginDir(t)), "check_workspace", map[string]any{}).StructuredContent)
	if !strings.Contains(said, "workspace.json") || !strings.Contains(said, "not as Rolecall read it") || strings.Contains(said, "Private words") {
		t.Errorf("check_workspace = %s", said)
	}
}
