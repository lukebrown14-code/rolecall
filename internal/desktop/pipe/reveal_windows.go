//go:build windows

package pipe

// Reveal asks Electron to select one of the supplied files in Explorer.
func (p *Pipe) Reveal(paths ...string) error {
	if err := validateRevealPaths(paths); err != nil {
		return err
	}
	return p.shortRequest(outgoing{Action: actionReveal, Paths: paths})
}
