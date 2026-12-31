package mcp

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestEveryGuardedToolCanBeAskedAbout(t *testing.T) {
	_, tools := servedTools(t)
	for _, tool := range tools {
		_, ok := askings[tool.name]
		if want := tool.effect != ReadOnly && !unguarded(tool.name); ok != want {
			t.Errorf("askings has %s = %v, want %v", tool.name, ok, want)
		}
	}
}

// No tool has two Guardrails yet, so the rule is tested where it is applied.
func TestACallUnderTwoGuardrailsTakesTheStricterMode(t *testing.T) {
	const allow, ask, block = store.GuardrailAllow, store.GuardrailAsk, store.GuardrailBlock
	two := []Guardrail{GuardrailTracks, GuardrailSettings}
	for _, c := range []struct {
		tracks, settings, want store.GuardrailMode
		by                     Guardrail
	}{
		{allow, allow, allow, GuardrailTracks},
		{allow, ask, ask, GuardrailSettings},
		{ask, allow, ask, GuardrailTracks},
		{ask, block, block, GuardrailSettings},
		{block, ask, block, GuardrailTracks},
	} {
		by, mode := strictestOf(two, map[Guardrail]store.GuardrailMode{GuardrailTracks: c.tracks, GuardrailSettings: c.settings})
		if by != c.by || mode != c.want {
			t.Errorf("%s and %s = %s by %s, want %s by %s", c.tracks, c.settings, mode, by, c.want, c.by)
		}
	}
}

// slowOwner serves the Workspace at Ask each time with a wait of moments, to a client of
// protocol that answers with elicit.
func slowOwner(t *testing.T, protocol string, wait time.Duration, options *sdk.ClientOptions) (*store.Store, *sdk.ClientSession) {
	t.Helper()
	s, tools := servedTools(t)
	if err := s.SetGuardrailModes(map[Guardrail]store.GuardrailMode{GuardrailTracks: store.GuardrailAsk}); err != nil {
		t.Fatal(err)
	}
	writerFor(s).asks.wait = wait
	clientSide, serverSide := sdk.NewInMemoryTransports()
	server, err := NewServer("1.2.3", tools).Connect(t.Context(), serverSide, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = server.Close() })
	client, err := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0"}, options).
		Connect(t.Context(), clientSide, &sdk.ClientSessionOptions{ProtocolVersion: protocol})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = client.Close() })
	return s, client
}

func refusedLate(t *testing.T, s *store.Store, result *sdk.CallToolResult, err error, outcome string) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
	text, _ := result.Content[0].(*sdk.TextContent)
	if !result.IsError || text == nil || !strings.Contains(text.Text, `"message":"`+outcome+": ") {
		t.Errorf("result = %+v, want refused as %s", result.Content, outcome)
	}
	if tracks, err := s.Tracks(); err != nil || slices.Contains(tracks, "Late") {
		t.Errorf("tracks = %v, %v", tracks, err)
	}
}

func TestNoAnswerInTimeWritesNothing(t *testing.T) {
	create := &sdk.CallToolParams{Name: "create_track", Arguments: map[string]any{"name": "Late"}}
	accept := &sdk.ElicitResult{Action: "accept"}

	t.Run("asked within the call", func(t *testing.T) {
		s, client := slowOwner(t, "2025-11-25", 20*time.Millisecond, &sdk.ClientOptions{
			ElicitationHandler: func(ctx context.Context, _ *sdk.ElicitRequest) (*sdk.ElicitResult, error) {
				<-ctx.Done() // the server says it stopped waiting
				return accept, nil
			}})
		result, err := client.CallTool(t.Context(), create)
		refusedLate(t, s, result, err, "declined")
	})
	t.Run("asked in the result", func(t *testing.T) {
		s, client := slowOwner(t, "2026-07-28", time.Nanosecond, &sdk.ClientOptions{
			ElicitationHandler: func(context.Context, *sdk.ElicitRequest) (*sdk.ElicitResult, error) {
				time.Sleep(50 * time.Millisecond) // the Windows clock can stand still for 16 ms
				return accept, nil
			}})
		result, err := client.CallTool(t.Context(), create)
		refusedLate(t, s, result, err, "unapproved")
		// The server still knew what it had asked, so the record names the Guardrail.
		log, err := os.ReadFile(filepath.Join(s.Root(), store.ActivityFile))
		if err != nil {
			t.Fatal(err)
		}
		lines := strings.Split(strings.TrimSpace(string(log)), "\n")
		if last := lines[len(lines)-1]; !strings.Contains(last, `"guardrail":"Tracks","outcome":"unapproved"`) {
			t.Errorf("record = %s, want unapproved under Tracks", last)
		}
		// One never answered is dropped when the next is put.
		if n := len(writerFor(s).asks.pending); n != 0 {
			t.Errorf("%d questions still wait", n)
		}
	})
}

// A rehearsal runs a tool before the Owner is asked. The Store starts no program in one
// (store.Rehearse), and the tools reach a program no other way: only the builds do, which
// are everyday work and never rehearsed.
func TestNoGuardedToolReachesAProgramButThroughTheStore(t *testing.T) {
	files, err := filepath.Glob("*.go")
	if err != nil || len(files) == 0 {
		t.Fatalf("no source: %v", err)
	}
	// What these packages offer that starts no program.
	harmless := map[string][]string{
		"documents": {"CheckLargeTextTemplate", "WithHostRecord", "Gates", "Profile"},
		"tracker":   {"NewSession", "MoveOptions", "ValidEmail", "NotReadyError", "ChangedError", "ErrUnsentClose", "ErrNotDismissable", "Query", "Env", "OnTrack"},
	}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, imported := range file.Imports {
			if strings.HasSuffix(imported.Path.Value, `/internal/process"`) || imported.Path.Value == `"os/exec"` {
				t.Errorf("%s imports %s: a guarded tool could start a program before the Owner is asked", name, imported.Path.Value)
			}
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if ident, ok := n.(*ast.Ident); ok && name == "build_tools.go" && ident.Name == "writeTool" {
				t.Error("build_tools.go serves a guarded tool: builds start programs, which a rehearsal would too")
			}
			used, ok := n.(*ast.SelectorExpr)
			if !ok {
				return true
			}
			pkg, _ := used.X.(*ast.Ident)
			if pkg == nil || harmless[pkg.Name] == nil || name == "build_tools.go" || slices.Contains(harmless[pkg.Name], used.Sel.Name) {
				return true
			}
			t.Errorf("%s uses %s.%s: list it here only if it starts no program", name, pkg.Name, used.Sel.Name)
			return true
		})
	}
}
