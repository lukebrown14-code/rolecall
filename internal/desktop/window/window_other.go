//go:build nogui || (!linux && !darwin)

package window

import "context"

// Window is a placeholder handle in builds that have no desktop window.
type Window struct{}

// noWindow is why there is no window: the nogui build tag, or a platform without a shell yet.
func noWindow() error {
	if BuiltWithGUI() {
		return ErrUnsupported
	}
	return ErrNoGUI
}

// New creates a Window handle.
func New() *Window { return &Window{} }

// Run returns the noWindow error.
func (w *Window) Run(_ context.Context, opts Options) error {
	if _, _, err := normalizeOptions(opts); err != nil {
		return err
	}
	return noWindow()
}

// PickFolder returns the noWindow error.
func (w *Window) PickFolder(_ context.Context, _, _ string) (string, bool, error) {
	return "", false, noWindow()
}

// confirm returns the noWindow error.
func (w *Window) confirm(context.Context, question) (bool, error) { return false, noWindow() }

// Reveal returns the noWindow error.
func (w *Window) Reveal(_ ...string) error { return noWindow() }

// OpenExternal validates an https:// URL and returns the noWindow error.
func (w *Window) OpenExternal(rawURL string) error {
	if !isExternalHTTPS(rawURL) {
		return ErrExternalURL
	}
	return noWindow()
}

// SetAppearance returns the noWindow error.
func (w *Window) SetAppearance(_ string) error { return noWindow() }

// Appearance returns the default appearance mode in builds without a window.
func (w *Window) Appearance() string { return AppearanceSystem }

// Reload returns the noWindow error.
func (w *Window) Reload() error { return noWindow() }
