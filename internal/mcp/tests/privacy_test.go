package mcp_test

import (
	"fmt"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/private"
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
