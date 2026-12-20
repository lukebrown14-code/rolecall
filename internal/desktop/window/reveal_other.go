//go:build !linux && !darwin

package window

// RevealPaths reveals one or more saved files in the system file manager.
// Linux and macOS provide their own implementation.
func RevealPaths(_ ...string) error {
	return ErrUnsupported
}
