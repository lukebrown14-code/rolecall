package screens

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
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
}

// WithHost wires the native Desktop host into the Server. Leaving it unset (or nil) runs
// without a host, hiding host-only actions so browser mode works unchanged.
func WithHost(h Host) Option { return func(c *config) { c.host = h } }

// WithHostReload lets the Host navigate after the response. An HTMX redirect would
// bypass its wait for other unanswered saves.
func WithHostReload() Option { return func(c *config) { c.hostReload = true } }

const reloadFailed = "The Workspace opened, but the window could not reload. Reopen Rolecall to continue."

// requestHost lets Electron match native actions to the browser request that started them.
type requestHost interface {
	PickFolderForRequest(context.Context, string, string, string) (string, bool, error)
	ReloadForRequest(string) error
}

func desktopRequestID(r *http.Request) string {
	id := r.Header.Get("X-Rolecall-Request")
	if n, err := strconv.ParseUint(id, 10, 53); err == nil && n != 0 && strconv.FormatUint(n, 10) == id {
		return id
	}
	return ""
}

func (s *Server) reloadWorkspace(w http.ResponseWriter, r *http.Request) error {
	if s.cfg.hostReload {
		if host, ok := s.cfg.host.(requestHost); ok {
			return host.ReloadForRequest(desktopRequestID(r))
		}
		return s.cfg.host.Reload()
	}
	if s.cfg.host != nil {
		_ = s.cfg.host.Reload()
	}
	w.Header().Set(hxRedirectHeader, s.gate.base+"/")
	return nil
}

// pickFolder suspends the HTTP write deadline while the Owner is in a dialog.
func (s *Server) pickFolder(w http.ResponseWriter, r *http.Request, title, initial string) (string, bool, error) {
	if initial != "" && !filepath.IsAbs(initial) {
		initial, _ = filepath.Abs(initial)
	}
	conn := http.NewResponseController(w)
	_ = conn.SetWriteDeadline(time.Time{})
	defer func() { _ = conn.SetWriteDeadline(time.Now().Add(s.cfg.writeTimeout)) }()
	if host, ok := s.cfg.host.(requestHost); ok {
		return host.PickFolderForRequest(r.Context(), title, initial, desktopRequestID(r))
	}
	return s.cfg.host.PickFolder(r.Context(), title, initial)
}

// hasHost reports whether the Desktop app is running inside a native Host. Handlers and
// templates (through the hasHost template function) use it to show or hide host-only
// actions.
func (a *app) hasHost() bool { return a.host != nil }

// pickWorkspace asks the Owner to select the same folder again before using a
// Git checkout. A linked worktree has a .git file instead of a directory.
func (s *Server) pickWorkspace(w http.ResponseWriter, r *http.Request, title, initial string) (string, bool, error) {
	path, ok, err := s.pickFolder(w, r, title, initial)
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
			again, confirmed, err := s.pickFolder(w, r, "Git may publish private files. Select the same folder again to continue.", path)
			return path, confirmed && filepath.Clean(again) == filepath.Clean(path), err
		}
		if filepath.Dir(dir) == dir {
			break
		}
	}
	return path, true, nil
}
