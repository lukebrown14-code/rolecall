package screens

import (
	"os/exec"
	"strings"
	"testing"
)

func TestWindowsMCPCommandQuotesTheArgumentSeparator(t *testing.T) {
	for _, client := range aiClients {
		t.Run(client.id, func(t *testing.T) {
			const workspace = `C:\My Workspace`
			command := addMCPCommand(client.add, workspace, true)
			if !strings.Contains(command, " '--' ") || strings.Contains(command, " -- ") ||
				!strings.HasSuffix(command, "--dir '"+workspace+"'") {
				t.Errorf("expected a quoted separator and Workspace argument, got %q", command)
			}
		})
	}
}

func TestPowerShellPathQuotesAllSingleQuoteCharacters(t *testing.T) {
	for _, mark := range "'‘’‚‛" {
		t.Run(string(mark), func(t *testing.T) {
			path := `C:\Fictional ` + string(mark) + " Workspace"
			want := `'C:\Fictional ` + string(mark) + string(mark) + " Workspace'"
			if got := shellPath(path, true); got != want {
				t.Errorf("PowerShell argument = %q, want %q", got, want)
			}
		})
	}
}

func TestTerminalPathWithBackslashesAndQuotes(t *testing.T) {
	const path = `/fictional/My \Workspace's \'files`
	quoted := shellPath(path, false)
	for _, shell := range []string{"sh", "bash", "zsh", "fish"} {
		t.Run(shell, func(t *testing.T) {
			executable, err := exec.LookPath(shell)
			if err != nil {
				t.Skip(shell + " is unavailable")
			}
			command := exec.CommandContext(t.Context(), executable, "-c", "printf '%s' "+quoted)
			out, err := command.CombinedOutput()
			if err != nil || string(out) != path {
				t.Errorf("shell returned %q, %v, want %q", out, err, path)
			}
		})
	}
	// Validate the common spelling even when only POSIX shells are available.
	const want = `'/fictional/My '\\'Workspace'\''s '\\''\''files'`
	if quoted != want {
		t.Errorf("terminal argument = %q, want %q", quoted, want)
	}
}
