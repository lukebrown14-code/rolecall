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

// NetworkOrDevicePath recognises both separator styles before any file lookup.
func NetworkOrDevicePath(path string) bool {
	name := strings.ToLower(strings.ReplaceAll(path, `\`, "/"))
	return strings.HasPrefix(name, "//") || strings.HasPrefix(name, "/??/") || strings.HasPrefix(name, "/device/")
}

const (
	maxEditorCharacters = 300
	// One hidden character is up to ten in the prompt, so a short command could push its
	// harmful part several messages down.
	maxEditorPrompt = 600
)

// CheckEditor runs before even checking whether the executable exists. On
// Windows parsing an unquoted path with spaces can itself require a file lookup.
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
