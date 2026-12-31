//go:build !linux && !darwin

package window

import "github.com/lukebrown14-code/rolecall/internal/reveal"

// RevealPaths reveals one or more saved files in the system file manager.
// Linux and macOS provide their own implementation.
func RevealPaths(paths ...string) error { return reveal.RevealPaths(paths...) }
