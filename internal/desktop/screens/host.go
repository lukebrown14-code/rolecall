package screens

import "context"

// Host is the native Desktop shell behind the loopback server: the actions only the
// operating system can perform. The native shell supplies the real implementation via
// WithHost; browser mode leaves it nil, so host-only actions stay hidden.
type Host interface {
	// PickFolder opens a native folder picker with title and an optional initial folder.
	// ok is false with a nil error when the Owner cancels the dialog.
	PickFolder(ctx context.Context, title, initial string) (path string, ok bool, err error)
	// Reveal shows one or more saved files in Finder or the system file manager.
	Reveal(paths ...string) error
	// OpenExternal opens an external URL (such as https://) in the system browser.
	OpenExternal(rawURL string) error
	// SetAppearance updates the native window's light or dark appearance to match the
	// Theme setting: "system", "light", or "dark" (config.Theme*).
	SetAppearance(mode string) error
	// Reload reloads the native window, for example after switching or recovering a
	// Workspace.
	Reload() error
}

// WithHost wires the native Desktop host into the Server. Leaving it unset (or nil) runs
// without a host, hiding host-only actions so browser mode works unchanged.
func WithHost(h Host) Option { return func(c *config) { c.host = h } }

// hasHost reports whether the Desktop app is running inside a native Host. Handlers and
// templates (through the hasHost template function) use it to show or hide host-only
// actions.
func (a *app) hasHost() bool { return a.host != nil }
