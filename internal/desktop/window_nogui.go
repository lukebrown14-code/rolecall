//go:build nogui

package desktop

import "context"

// BuiltWithGUI reports whether this binary was compiled with GUI window support.
func BuiltWithGUI() bool { return false }

// Run returns ErrNoGUI because this binary was compiled with the nogui build tag.
func Run(_ context.Context, opts Options) error {
	if _, _, err := normalizeOptions(opts); err != nil {
		return err
	}
	return ErrNoGUI
}
