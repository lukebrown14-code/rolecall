package mcp_test

import (
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
)

// A custom blocker that RE2 refuses (a lookahead, here) stops every tool that reads
// blockers. The message names the entry and says why, and never quotes the pattern.
func TestBadCustomBlockerIsNamedByEveryToolThatReadsBlockers(t *testing.T) {
	broken := `{"tracks":["SWE"],"blockers":["fine",["COBOL(?!` + secret + `)","needs cobol"]]}`
	const reason = "entry 2 is not valid RE2: no lookahead, lookbehind, backreferences, \\Z or repeat count over 1000"

	t.Run("rules and capture", func(t *testing.T) {
		session, root := workspaceCopy(t)
		write(t, filepath.Join(root, "workspace.json"), broken)
		want := filepath.Join(root, "workspace.json") + ": blockers " + reason
		for tool, args := range map[string]map[string]any{
			"check_rules":  {},
			"apply_rules":  {"ids": []string{"SWE/orbit"}},
			"capture_lead": newLead(nil),
		} {
			if got := refuses(t, session, root, tool, args, mcp.Malformed); got.Message != want {
				t.Errorf("%s: message = %q, want %q", tool, got.Message, want)
			}
		}
	})

	t.Run("sweep tools", func(t *testing.T) {
		root := sweepWorkspace(t)
		write(t, filepath.Join(root, "workspace.json"), broken)
		session := sweepSession(t, root, pluginDir(t))
		want := filepath.Join(root, "workspace.json") + ": blockers " + reason
		for tool, args := range map[string]map[string]any{
			"run_sweep":    {},
			"fetch_ad":     {"url": "https://jobs.example.test/1"},
			"list_sources": {},
		} {
			got := failureOf(t, callTool(t, session, tool, args))
			if got.Code != mcp.Malformed || got.Message != want {
				t.Errorf("%s: %s %q, want %q", tool, got.Code, got.Message, want)
			}
		}
	})
}

func TestCheckWorkspaceReportsTheBadBlockerEntry(t *testing.T) {
	session, root := workspaceCopy(t)
	before := decode[checkOut](t, callTool(t, session, "check_workspace", map[string]any{}))

	write(t, filepath.Join(root, "workspace.json"), `{"tracks":["SWE"],"blockers":[["`+secret+`\\Z","a"],["(?<!no )y","b"]]}`)
	got := decode[checkOut](t, callTool(t, session, "check_workspace", map[string]any{}))

	if len(got.Findings) != len(before.Findings)+1 {
		t.Fatalf("findings = %+v, want one more than %+v", got.Findings, before.Findings)
	}
	last := got.Findings[len(got.Findings)-1]
	if last.Folder != "workspace.json" || !strings.HasPrefix(last.Problem, "blockers entry 1 is not valid RE2: ") {
		t.Errorf("finding = %+v", last)
	}
	if strings.Contains(last.Problem, secret) {
		t.Errorf("the finding quotes the pattern: %q", last.Problem)
	}
}
