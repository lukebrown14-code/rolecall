//go:build !linux

package desktop

// RevealPaths reveals one or more saved files in the system file manager.
// Non-Linux platforms provide their own shell-specific implementation.
func RevealPaths(_ ...string) error {
	return ErrUnsupported
}
