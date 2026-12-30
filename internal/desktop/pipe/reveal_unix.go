//go:build !windows

package pipe

import "github.com/lukebrown14-code/rolecall/internal/reveal"

// Reveal uses the existing native file-manager implementation on macOS and Linux.
func (p *Pipe) Reveal(paths ...string) error { return reveal.RevealPaths(paths...) }
