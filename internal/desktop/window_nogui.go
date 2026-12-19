//go:build nogui

package desktop

import "context"

// BuiltWithGUI reports whether this binary was compiled with GUI window support.
func BuiltWithGUI() bool { return false }

// Window is a placeholder handle in nogui builds that have no desktop window.
type Window struct{}

// New creates a Window handle.
func New() *Window { return &Window{} }

// Run returns ErrNoGUI because this binary was compiled with the nogui build tag.
func (w *Window) Run(_ context.Context, opts Options) error {
	if _, _, err := normalizeOptions(opts); err != nil {
		return err
	}
	return ErrNoGUI
}

// PickFolder returns ErrNoGUI in nogui builds.
func (w *Window) PickFolder(_ context.Context, _, _ string) (string, bool, error) {
	return "", false, ErrNoGUI
}

// Reveal returns ErrNoGUI in nogui builds.
func (w *Window) Reveal(_ ...string) error { return ErrNoGUI }

// OpenExternal validates an https:// URL and returns ErrNoGUI in nogui builds.
func (w *Window) OpenExternal(rawURL string) error {
	if !isExternalHTTPS(rawURL) {
		return ErrExternalURL
	}
	return ErrNoGUI
}

// SetAppearance returns ErrNoGUI in nogui builds.
func (w *Window) SetAppearance(_ string) error { return ErrNoGUI }

// Appearance returns the default appearance mode in nogui builds.
func (w *Window) Appearance() string { return AppearanceSystem }

// Reload returns ErrNoGUI in nogui builds.
func (w *Window) Reload() error { return ErrNoGUI }
