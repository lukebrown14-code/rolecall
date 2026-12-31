package mcp_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/private"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

func TestAClientIsToldWhenOthersCanReadTheWorkspace(t *testing.T) {
	testenv.UseKeeper(t, &testenv.Keeper{Err: private.ErrNoPermissions})
	s := fixtureStore(t)
	const note = "on a disk that cannot limit who reads it"

	clientSide, serverSide := sdk.NewInMemoryTransports()
	server, err := mcp.NewServer("1.2.3", nil, s.NewPrivacyNotes()...).Connect(t.Context(), serverSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	client, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0"}, nil).Connect(t.Context(), clientSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	if said := client.InitializeResult().Instructions; !strings.Contains(said, "Tell the Owner") || !strings.Contains(said, note) {
		t.Errorf("instructions = %q", said)
	}

	if err := s.DismissPrivacyNotes(); err != nil {
		t.Fatal(err)
	}
	if said := fmt.Sprint(callTool(t, newSession(t, s, pluginDir(t)), "check_workspace", map[string]any{}).StructuredContent); !strings.Contains(said, note) {
		t.Errorf("check_workspace = %s", said)
	}
}

func TestAClientIsNotToldOfLeftoversTheOwnerDismissed(t *testing.T) {
	testenv.UseKeeper(t, &testenv.Keeper{})
	root := testenv.ImportedFixture(t, "../../../fixtures/workspace")
	if err := os.Mkdir(filepath.Join(filepath.Dir(root), ".rolecall-retiring-6"), 0o700); err != nil {
		t.Fatal(err)
	}
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	session := newSession(t, s, pluginDir(t))
	check := func() string {
		return fmt.Sprint(callTool(t, session, "check_workspace", map[string]any{}).StructuredContent)
	}
	if said := check(); !strings.Contains(said, ".rolecall-retiring-6") {
		t.Fatalf("check_workspace = %s", said)
	}
	if err := s.DismissPrivacyNotes(); err != nil {
		t.Fatal(err)
	}
	if said := check(); strings.Contains(said, ".rolecall-retiring-6") {
		t.Errorf("check_workspace = %s", said)
	}
	if left := s.NewPrivacyNotes(); len(left) != 0 {
		t.Errorf("instructions would still say %q", left)
	}
}
