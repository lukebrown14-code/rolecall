//go:build !linux && !darwin && !nogui

package desktop

import "context"

// Window is a placeholder native window handle on platforms without a native shell yet.
type Window struct{}

// New creates a Window handle.
func New() *Window { return &Window{} }

// Run returns ErrUnsupported on platforms that do not yet have a native window shell.
func (w *Window) Run(_ context.Context, opts Options) error {
	if _, _, err := normalizeOptions(opts); err != nil {
		return err
	}
	return ErrUnsupported
}

// PickFolder returns ErrUnsupported on platforms without a native shell yet.
func (w *Window) PickFolder(_ context.Context, _, _ string) (string, bool, error) {
	return "", false, ErrUnsupported
}

// Reveal returns ErrUnsupported on platforms without a native shell yet.
func (w *Window) Reveal(_ ...string) error { return ErrUnsupported }

// OpenExternal validates an https:// URL and returns ErrUnsupported on platforms without
// a native shell yet.
func (w *Window) OpenExternal(rawURL string) error {
	if !isExternalHTTPS(rawURL) {
		return ErrExternalURL
	}
	return ErrUnsupported
}

// SetAppearance returns ErrUnsupported on platforms without a native shell yet.
func (w *Window) SetAppearance(_ string) error { return ErrUnsupported }

// Appearance returns the default appearance mode on unsupported platforms.
func (w *Window) Appearance() string { return AppearanceSystem }

// Reload returns ErrUnsupported on platforms without a native shell yet.
func (w *Window) Reload() error { return ErrUnsupported }
