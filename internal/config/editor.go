package config

import (
	"errors"
	"os"
	"strings"
	"unicode"
	"unicode/utf8"
)

// ResolveEditor returns the Editor command in effect: the configured one, then
// $VISUAL, $EDITOR, then vi.
func ResolveEditor(configured string) string {
	for _, s := range []string{configured, os.Getenv("VISUAL"), os.Getenv("EDITOR")} {
		if s != "" {
			return s
		}
	}
	return "vi"
}

// NetworkOrDevicePath reports whether path names another computer or a Windows device, with
// either separator. It looks no file up.
func NetworkOrDevicePath(path string) bool {
	name := strings.ToLower(strings.ReplaceAll(path, `\`, "/"))
	return strings.HasPrefix(name, "//") || strings.HasPrefix(name, "/??/") || strings.HasPrefix(name, "/device/")
}

const (
	maxEditorCharacters = 300
	// One hidden character is up to ten in the prompt, so a short command could push its end
	// several messages down.
	maxEditorPrompt = 600
)

// CheckEditor refuses an Editor command that is not a local program, or that is too long for
// the Owner to review. Call it before looking for the program, as it looks no file up.
func CheckEditor(command string) error {
	if utf8.RuneCountInString(command) > maxEditorCharacters {
		return errors.New("Use an Editor command of 300 characters or fewer.")
	}
	if len(EditorPrompt(command)) > maxEditorPrompt {
		return errors.New("Use a shorter Editor command, with fewer special characters or repeated spaces.")
	}
	path := strings.TrimLeftFunc(command, func(r rune) bool {
		return r == '"' || r == '\'' || unicode.IsSpace(r) || unicode.IsControl(r)
	})
	if NetworkOrDevicePath(path) || strings.HasPrefix(strings.ToLower(path), "file:") {
		return errors.New("Choose a local Editor. Network and device paths cannot be used.")
	}
	return nil
}

// CommandName returns the executable of a command line: its first word, with a
// leading single- or double-quoted path unquoted. Flags are ignored.
func CommandName(command string) string {
	i := 0
	for i < len(command) && (command[i] == ' ' || command[i] == '\t') {
		i++
	}
	command = command[i:]
	if command != "" && (command[0] == '"' || command[0] == '\'') {
		for j := 1; j < len(command); j++ {
			if command[j] == command[0] {
				return command[1:j]
			}
		}
		return command[1:]
	}
	for j := 0; j < len(command); j++ {
		if command[j] == ' ' || command[j] == '\t' {
			return command[:j]
		}
	}
	return command
}
