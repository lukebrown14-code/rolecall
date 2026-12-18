package doctor

import (
	"os"
	"path/filepath"

	"github.com/lukebrown14-code/rolecall/internal/process"
)

// MCPDocsURL is the guide's section on connecting the MCP server, for a hint a person may
// read from a terminal where the guide is not at hand.
const MCPDocsURL = HarnessDocsURL + "#connect-the-mcp-server"

const (
	mcpCheckLabel = "MCP server"
	// mcpCommand is what a client starts; it finds the command on PATH itself.
	mcpCommand = "rolecall"
)

// CheckMCP reports whether a Harness can start the MCP server: the client runs
// `rolecall mcp` from PATH as its child process, so doctor looks for the command there,
// and the server serves one Workspace, so doctor checks that one resolves. It starts
// nothing, reads no other program's configuration and prints no file contents.
func CheckMCP(workspace string) CheckResult {
	served, workspaceHint := mcpWorkspace(workspace)
	found := process.OnPath(mcpCommand)
	detail := mcpCommand + " not on PATH"
	if found {
		detail = mcpCommand + " on PATH"
	}
	if served != "" {
		detail += "; Workspace " + served
	}
	switch {
	case found && workspaceHint == "":
		return CheckResult{Name: mcpCheckLabel, Found: true, Detail: detail}
	case found:
		return CheckResult{Name: mcpCheckLabel, Found: true, Detail: detail,
			Note: workspaceHint + "; see " + MCPDocsURL}
	}
	hint := "the Harness starts " + mcpCommand + " itself, so install rolecall or put its folder on PATH"
	if workspaceHint != "" {
		hint += "; " + workspaceHint
	}
	return CheckResult{Name: mcpCheckLabel, Detail: detail, Hint: hint + "; see " + MCPDocsURL}
}

// mcpWorkspace returns the Workspace the server would serve, every symlink resolved, or a
// hint saying why the path does not lead to a Workspace.
func mcpWorkspace(workspace string) (served, hint string) {
	if workspace == "" {
		return "", "no Workspace yet: launch `rolecall` to create one, or add --dir PATH to the client's command"
	}
	served, err := filepath.EvalSymlinks(workspace)
	if err != nil {
		return "", workspace + " does not resolve: fix the path, or add --dir PATH to the client's command"
	}
	if info, err := os.Stat(served); err != nil || !info.IsDir() {
		return "", workspace + " is not a folder: point workspace in config.toml at a Workspace folder"
	}
	return served, ""
}
