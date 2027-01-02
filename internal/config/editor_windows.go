package config

import (
	"os"
	"path/filepath"
	"strings"

	"golang.org/x/sys/windows"
)

// EditorArgs parses a Windows Editor preference using the native command-line quoting
// rules. An absolute executable path without flags can also be entered without quotes.
func EditorArgs(command string) []string {
	if CheckEditor(command) != nil {
		return nil
	}
	command = strings.TrimSpace(command)
	args, err := windows.DecomposeCommandLine(command)
	if len(args) > 0 && NetworkOrDevicePath(args[0]) {
		return nil
	}
	if filepath.IsAbs(command) && strings.EqualFold(filepath.Ext(command), ".exe") {
		if info, statErr := os.Stat(command); statErr == nil && info.Mode().IsRegular() {
			args = []string{command}
		}
	}
	if err != nil || len(args) == 0 {
		return nil
	}
	// These programs interpret command text. Opening an Owner file requires an
	// editor that accepts a filename as an argument.
	switch strings.TrimSuffix(strings.ToLower(filepath.Base(args[0])), ".exe") {
	case "cmd", "command", "powershell", "pwsh":
		return nil
	}
	return args
}

// CommandName returns the executable of a Windows Editor command.
func CommandName(command string) string {
	args := EditorArgs(command)
	if len(args) > 0 {
		return args[0]
	}
	return ""
}
