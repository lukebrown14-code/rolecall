package screens

import (
	"encoding/base64"
	"encoding/binary"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"unicode/utf16"
)

// The Windows command runs the client through cmd.exe, so PowerShell never looks for a .ps1
// script, and `--%` passes the rest of the line on unchanged.
func TestWindowsMCPCommandRunsTheClientThroughCmd(t *testing.T) {
	for _, client := range aiClients {
		t.Run(client.id, func(t *testing.T) {
			const workspace = `C:\My Workspace`
			command := addMCPCommand(client.add, workspace, true)
			const want = "$env:NoDefaultCurrentDirectoryInExePath = 1; cmd /d /v:off /c --% "
			if !strings.HasPrefix(command, want+client.id+" ") || !strings.HasSuffix(command, ` --dir "`+workspace+`"`) {
				t.Errorf("expected the variable, cmd /d /v:off /c --%% and a quoted Workspace argument, got %q", command)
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

// PowerShell reads the argument a Windows Owner is shown back as the path it names.
func TestPowerShellReadsThePathBack(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("PowerShell's quoting is read back by PowerShell on Windows")
	}
	const path = `C:\Fictional $HOME \Workspace's ‘own’ files`
	script := "[Console]::OutputEncoding = [Text.Encoding]::UTF8; [Console]::Out.Write(" + shellPath(path, true) + ")"
	// Base64 of UTF-16 keeps the command line from touching the quotes.
	var encoded []byte
	for _, unit := range utf16.Encode([]rune(script)) {
		encoded = binary.LittleEndian.AppendUint16(encoded, unit)
	}
	out, err := exec.CommandContext(t.Context(), "powershell", "-NoProfile", "-NonInteractive",
		"-EncodedCommand", base64.StdEncoding.EncodeToString(encoded)).Output()
	if err != nil || string(out) != path {
		t.Errorf("PowerShell returned %q, %v, want %q", out, err, path)
	}
}

func TestTerminalPathWithBackslashesAndQuotes(t *testing.T) {
	const path = `/fictional/My \Workspace's \'files`
	quoted := shellPath(path, false)
	for _, shell := range []string{"sh", "bash", "zsh", "fish"} {
		t.Run(shell, func(t *testing.T) {
			if runtime.GOOS == "windows" {
				t.Skip("this quoting is for macOS and Linux; a Windows Owner is shown the PowerShell command")
			}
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
