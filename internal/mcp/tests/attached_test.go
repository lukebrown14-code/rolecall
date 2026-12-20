package mcp_test

import (
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
)

// A move through the MCP server freezes what the Owner attached, like any other move.
func TestMoveToAppliedFreezesAttachedFiles(t *testing.T) {
	t.Parallel()
	session, root := workspaceCopy(t)
	callOK(t, session, "move_application", map[string]any{"id": "SWE/docs-none", "status": "Applied", "force": true})
	const file = "attached/resume/Owner Resume Cover Letter.txt"
	if got, want := read(t, inJobs(root, "SWE/docs-none/sent/"+file)), read(t, inJobs(root, "SWE/docs-none/"+file)); got != want {
		t.Errorf("sent/%s = %q, want %q", file, got, want)
	}
	if manifest := read(t, inJobs(root, "SWE/docs-none/sent/manifest.yml")); !strings.Contains(manifest, file) {
		t.Errorf("manifest = %s", manifest)
	}
}

// Attached files are the Owner's: no tool writes one.
func TestNoToolWritesAnAttachedFile(t *testing.T) {
	t.Parallel()
	session, root := workspaceCopy(t)
	for _, kind := range []string{"attached", "attached/resume/x.md", "../attached/resume/x.md"} {
		refuses(t, session, root, "write_document", map[string]any{"id": "SWE/docs-none", "kind": kind, "markdown": "x"}, mcp.Invalid)
	}
	refuses(t, session, root, "write_cv", map[string]any{"name": "attached/general", "markdown": "# x", "replace": true}, mcp.Invalid)
}
