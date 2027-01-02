package screens

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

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
	// ConfirmEditor asks the Owner, in a native message, whether Rolecall may start the Editor
	// command, which config.EditorPrompt has quoted. Only a clear yes returns true.
	ConfirmEditor(ctx context.Context, command string) (approved bool, err error)
}

// WithHost wires the native Desktop host into the Server. Leaving it unset (or nil) runs
// without a host, hiding host-only actions so browser mode works unchanged.
func WithHost(h Host) Option { return func(c *config) { c.host = h } }

// awaitOwner lifts the response's write deadline while a native question is open, as the Owner
// may take longer than writeTimeout to answer. Call what it returns once they have.
func awaitOwner(w http.ResponseWriter) (answered func()) {
	conn := http.NewResponseController(w)
	_ = conn.SetWriteDeadline(time.Time{})
	return func() { _ = conn.SetWriteDeadline(time.Now().Add(writeTimeout)) }
}

// hasHost reports whether the Desktop app is running inside a native Host. Handlers and
// templates (through the hasHost template function) use it to show or hide host-only
// actions.
func (a *app) hasHost() bool { return a.host != nil }

// pickWorkspace asks the Owner to select the same folder again before using a
// Git checkout. A linked worktree has a .git file instead of a directory.
func pickWorkspace(ctx context.Context, host Host, title, initial string) (string, bool, error) {
	path, ok, err := host.PickFolder(ctx, title, initial)
	if err != nil || !ok {
		return path, ok, err
	}
	root, err := filepath.EvalSymlinks(path)
	if err != nil {
		// The caller reports missing or inaccessible folders.
		return path, ok, nil
	}
	for dir := root; ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			again, confirmed, err := host.PickFolder(ctx, "Git may publish private files. Select the same folder again to continue.", path)
			return path, confirmed && filepath.Clean(again) == filepath.Clean(path), err
		}
		if filepath.Dir(dir) == dir {
			break
		}
	}
	return path, true, nil
}
