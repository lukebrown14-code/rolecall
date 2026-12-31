package config

import (
	"errors"
	"os"
	"strings"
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

const maxEditorCharacters = 300

// CheckEditor runs before even checking whether the executable exists. On
// Windows parsing an unquoted path with spaces can itself require a file lookup.
func CheckEditor(command string) error {
	if utf8.RuneCountInString(command) > maxEditorCharacters {
		return errors.New("Use an Editor command of 300 characters or fewer.")
	}
	if NetworkOrDevicePath(strings.TrimLeft(strings.TrimSpace(command), `"'`)) {
		return errors.New("Choose a local Editor. Network and device paths cannot be used.")
	}
	return nil
}
