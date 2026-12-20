//go:build !nogui

package window

// BuiltWithGUI reports whether this binary was compiled with GUI window support.
func BuiltWithGUI() bool { return true }
