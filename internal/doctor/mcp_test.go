package doctor

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// stubRolecall puts a `rolecall` command on PATH that leaves a marker if anything runs it,
// so a test can tell doctor looking for the command from doctor starting the server.
func stubRolecall(t *testing.T) (binDir, marker string) {
	t.Helper()
	binDir = t.TempDir()
	marker = filepath.Join(binDir, "started")
	script := "#!/bin/sh\necho started > '" + marker + "'\n"
	if err := os.WriteFile(filepath.Join(binDir, testenv.Exe(mcpCommand)), []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir)
	return binDir, marker
}

// realTempDir is a temporary folder under its real path: macOS's own sits behind a symlink,
// and the check names the Workspace with every symlink resolved.
func realTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestCheckMCPFindsTheCommandAndTheWorkspace(t *testing.T) {
	_, marker := stubRolecall(t)
	workspace := realTempDir(t)

	check := CheckMCP(workspace)
	if !check.Found || check.Name != "MCP server" {
		t.Fatalf("check = %+v, want an OK MCP server line", check)
	}
	for _, want := range []string{"rolecall on PATH", workspace} {
		if !strings.Contains(check.Detail, want) {
			t.Errorf("detail = %q, want %q", check.Detail, want)
		}
	}
	if check.Hint != "" || check.Note != "" {
		t.Errorf("check = %+v, want no hint or note", check)
	}
	if _, err := os.Stat(marker); err == nil {
		t.Error("doctor started the MCP server; it must only look for the command")
	}
}

// A symlinked Workspace is served under its real path.
func TestCheckMCPResolvesASymlinkedWorkspace(t *testing.T) {
	stubRolecall(t)
	real := realTempDir(t)
	link := filepath.Join(t.TempDir(), "jobs")
	if err := os.Symlink(real, link); err != nil {
		t.Skip("this machine does not make symlinks:", err)
	}

	check := CheckMCP(link)
	if !check.Found || !strings.Contains(check.Detail, "Workspace "+real) {
		t.Fatalf("check = %+v, want the resolved workspace %q", check, real)
	}
}

func TestCheckMCPWarnsWhenTheCommandIsOffPath(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	workspace := realTempDir(t)

	check := CheckMCP(workspace)
	if check.Found {
		t.Fatalf("check = %+v, want a warning without the command", check)
	}
	for _, want := range []string{"rolecall not on PATH", "Workspace " + workspace} {
		if !strings.Contains(check.Detail, want) {
			t.Errorf("detail = %q, want %q", check.Detail, want)
		}
	}
	for _, want := range []string{"install rolecall", "PATH", MCPDocsURL} {
		if !strings.Contains(check.Hint, want) {
			t.Errorf("hint = %q, want %q", check.Hint, want)
		}
	}
}

func TestCheckMCPWarnsWithoutAWorkspace(t *testing.T) {
	stubRolecall(t)

	check := CheckMCP("")
	if !check.Found {
		t.Fatalf("check = %+v, want the command found", check)
	}
	for _, want := range []string{"no Workspace yet", "launch `rolecall`", "--dir PATH", MCPDocsURL} {
		if !strings.Contains(check.Note, want) {
			t.Errorf("note = %q, want %q", check.Note, want)
		}
	}
}

// A Workspace path that leads nowhere, or to a file, is named with what to do about it.
func TestCheckMCPWarnsWhenTheWorkspaceDoesNotResolve(t *testing.T) {
	stubRolecall(t)
	missing := filepath.Join(t.TempDir(), "not-there")
	aFile := filepath.Join(t.TempDir(), "a-file")
	if err := os.WriteFile(aFile, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}

	for path, want := range map[string]string{
		missing: "does not resolve",
		aFile:   "is not a folder",
	} {
		check := CheckMCP(path)
		if !check.Found || !strings.Contains(check.Note, path+" "+want) {
			t.Errorf("CheckMCP(%q) = %+v, want a note saying it %s", path, check, want)
		}
		if !strings.Contains(check.Note, MCPDocsURL) {
			t.Errorf("CheckMCP(%q) note = %q, want %q", path, check.Note, MCPDocsURL)
		}
	}
}
