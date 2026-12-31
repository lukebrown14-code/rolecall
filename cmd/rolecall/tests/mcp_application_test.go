package main_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
	sdk "github.com/modelcontextprotocol/go-sdk/mcp"
)

// An AI client starts `rolecall mcp` as a child process, reads one Application and saves a change to
// it. The Workspace sits in a folder with a space and a non-English letter, so the path that Windows
// passes on is exercised too. The change is read back from a fresh open of the Workspace after the
// server has stopped.
func TestTheMCPServerReadsAnApplicationAndSavesAChange(t *testing.T) {
	workspace := filepath.Join(t.TempDir(), "Owner files résumé")
	if err := os.CopyFS(workspace, os.DirFS("../../../fixtures/restart-workspace")); err != nil {
		t.Fatal(err)
	}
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
	if err := session.Close(); err != nil {
		t.Fatal(err)
	}

	fresh, err := store.OpenWorkspace(workspace)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = fresh.Close() })
	meta, err := fresh.ReadText(filepath.Join(workspace, "jobs", filepath.FromSlash(id)), "meta.yml")
	if err != nil {
		t.Fatal(err)
	}
	// The store may quote a scalar, so either spelling of the same value passes.
	if !regexp.MustCompile(`(?m)^title: "?` + title + `"?$`).Match(meta) {
		t.Fatalf("meta.yml after the change in a fresh open:\n%s", meta)
	}
}
