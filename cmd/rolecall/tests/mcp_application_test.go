package main_test

import (
	"os"
	"os/exec"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// An AI client starts `rolecall mcp` as a child process, reads one Application and saves a change to
// it. This runs on every system CI covers, Windows included, through the built program and its stdio.
func TestTheMCPServerReadsAnApplicationAndSavesAChange(t *testing.T) {
	workspace := legacyWorkspace(t)
	owner, err := store.OpenWorkspace(workspace)
	if err != nil {
		t.Fatal(err)
	}
	testenv.AllowGuardrails(t, owner)
	if err := owner.Close(); err != nil {
		t.Fatal(err)
	}

	server := exec.Command(buildNoGUIRolecall(t), "mcp", "--dir", workspace)
	server.Env = append(os.Environ(), testenv.HomeEnv(t.TempDir())...)
	client := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0"}, nil)
	session, err := client.Connect(t.Context(), &sdk.CommandTransport{Command: server}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = session.Close() })

	const id = "SWE/fern"
	read, err := session.CallTool(t.Context(), &sdk.CallToolParams{Name: "get_application", Arguments: map[string]any{"id": id}})
	if err != nil || read.IsError {
		t.Fatalf("get_application: %v %+v", err, read)
	}
	revision, _ := read.StructuredContent.(map[string]any)["revision"].(string)
	if revision == "" {
		t.Fatalf("get_application returned no revision: %+v", read.StructuredContent)
	}

	const title = "Principal Engineer"
	saved, err := session.CallTool(t.Context(), &sdk.CallToolParams{Name: "update_application", Arguments: map[string]any{
		"id": id, "expected_revision": revision, "fields": map[string]any{"title": title},
	}})
	if err != nil || saved.IsError {
		t.Fatalf("update_application: %v %+v", err, saved)
	}

	again, err := session.CallTool(t.Context(), &sdk.CallToolParams{Name: "get_application", Arguments: map[string]any{"id": id}})
	if err != nil || again.IsError {
		t.Fatalf("get_application after the change: %v %+v", err, again)
	}
	meta, _ := again.StructuredContent.(map[string]any)["meta"].(map[string]any)
	if got := meta["title"]; got != title {
		t.Fatalf("title after the change = %v, want %q", got, title)
	}
}
