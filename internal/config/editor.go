package config

import "os"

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
