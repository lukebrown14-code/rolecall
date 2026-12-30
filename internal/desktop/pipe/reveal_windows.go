//go:build windows

package pipe

import "github.com/lukebrown14-code/rolecall/internal/reveal"

// Reveal selects the supplied files in Explorer.
func (p *Pipe) Reveal(paths ...string) error {
	if err := validateRevealPaths(paths); err != nil {
		return err
	}
	return reveal.RevealPaths(paths...)
}
