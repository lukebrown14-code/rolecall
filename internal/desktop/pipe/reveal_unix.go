//go:build !windows

package pipe

import "github.com/lukebrown14-code/rolecall/internal/desktop/window"

// Reveal uses the existing native file-manager implementation on macOS and Linux.
func (p *Pipe) Reveal(paths ...string) error { return window.RevealPaths(paths...) }
