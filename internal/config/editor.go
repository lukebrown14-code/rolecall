package config

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"unicode"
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

// maxEditorShown is the most characters EditorPrompt may show between its quotes. A hidden
// character is shown as up to ten, so counting the command as typed would let a short one push
// its end several messages down.
const maxEditorShown = 600

// CheckEditor refuses an Editor command that is not a local program, or that is too long for
// the Owner to review. Call it before looking for the program, as it looks no file up.
func CheckEditor(command string) error {
	if shown := len(EditorPrompt(command)) - len(`""`); shown > maxEditorShown {
		return fmt.Errorf("The Editor command is %d characters as Rolecall shows it. Use %d or fewer. Accents, symbols and repeated spaces count for more than one.", shown, maxEditorShown)
	}
	path := strings.TrimLeftFunc(command, func(r rune) bool {
		return r == '"' || r == '\'' || unicode.IsSpace(r) || unicode.IsControl(r)
	})
	if NetworkOrDevicePath(path) || strings.HasPrefix(strings.ToLower(path), "file:") {
		return errors.New("Choose a local Editor. Network and device paths cannot be used.")
	}
	return nil
}
