// Package window hosts the Desktop app inside a thin native OS window over the
// in-process loopback server (ADR-0014). Each platform provides Run behind build tags.
package window

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/url"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/reveal"
)

const (
	// AppID is the reverse-DNS application identifier used for the Wayland application_id
	// and Linux desktop entry (dev.rolecall.Rolecall.desktop).
	AppID = "dev.rolecall.Rolecall"

	// DefaultTitle is the native window title when Options.Title is empty.
	DefaultTitle = "Rolecall"

	// DefaultWidth and DefaultHeight are the initial logical window dimensions.
	DefaultWidth  = 1280
	DefaultHeight = 840

	// MinWidth and MinHeight are the minimum logical window dimensions.
	MinWidth  = 420
	MinHeight = 480

	// Appearance modes accepted by Window.SetAppearance, matching config.Theme*.
	AppearanceSystem = "system"
	AppearanceDark   = "dark"
	AppearanceLight  = "light"

	loopbackIP  = "127.0.0.1"
	schemeHTTP  = "http"
	schemeHTTPS = "https"
)

var (
	// ErrNoDisplay reports that no graphical display is reachable: no Wayland or X11
	// server on Linux, or no logged-in window server session on macOS.
	ErrNoDisplay = errors.New("cannot open the Desktop app window: no display is available (log in to a desktop session, on Linux set WAYLAND_DISPLAY or DISPLAY, or run `rolecall --browser`)")

	// ErrNoRevealPaths reports that RevealPaths was called with no file paths.
	ErrNoRevealPaths = reveal.ErrNoPaths

	// ErrUnsupported reports that the native window shell is not implemented on this platform.
	ErrUnsupported = errors.New("the native Desktop app window is not available on this platform yet; run `rolecall --browser`")

	// ErrNoGUI reports that this binary was built with the nogui tag and has no desktop window.
	ErrNoGUI = errors.New("this build has no desktop window; use browser mode (rolecall --browser) or install the desktop build")

	// ErrWindowNotRunning reports that a native window action was requested while no window
	// is active.
	ErrWindowNotRunning = errors.New("desktop window is not running")

	// ErrExternalURL reports that an external URL is not a valid https:// address.
	ErrExternalURL = errors.New("external URL must use https://")
)

// Run opens a native desktop window pointing at opts.URL and blocks until the window is
// closed or ctx is cancelled.
func Run(ctx context.Context, opts Options) error {
	return New().Run(ctx, opts)
}

// Options configures a native desktop window session.
type Options struct {
	// URL is the loopback sign-in link to load (from screens.Server.WindowURL).
	URL string
	// Title is the native window title. Defaults to DefaultTitle.
	Title string
	// Width and Height are the initial logical window size. Non-positive values use
	// DefaultWidth and DefaultHeight.
	Width  int
	Height int
	// OpenExternal opens an external https:// URL in the system default browser.
	// When nil, the platform shell launches the system default browser itself.
	OpenExternal func(url string) error
}

// NavigationAction is the policy verdict for a navigation or new-window request in the WebView.
type NavigationAction int

const (
	// NavigationBlock ignores and drops the navigation.
	NavigationBlock NavigationAction = iota
	// NavigationAllow permits loading the URL inside the native WebView.
	NavigationAllow
	// NavigationOpenExternal ignores the navigation in the WebView and opens it in the
	// system default browser.
	NavigationOpenExternal
)

// OriginOf validates that rawURL targets the loopback HTTP server on 127.0.0.1 with an
// explicit port and returns its origin ("http://127.0.0.1:<port>").
func OriginOf(rawURL string) (string, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return "", fmt.Errorf("invalid desktop window URL: %w", err)
	}
	if !strings.EqualFold(u.Scheme, schemeHTTP) || u.User != nil || u.Opaque != "" {
		return "", errors.New("desktop window URL must use http on 127.0.0.1")
	}
	host, port, err := net.SplitHostPort(u.Host)
	if err != nil || host != loopbackIP || port == "" {
		return "", errors.New("desktop window URL must target 127.0.0.1 with a port")
	}
	return schemeHTTP + "://" + net.JoinHostPort(host, port), nil
}

// ClassifyNavigation decides how the native WebView should handle targetURL given the
// loopback server's allowedOrigin ("http://127.0.0.1:<port>"):
//   - Same origin as allowedOrigin -> NavigationAllow
//   - External https:// URL with a host -> NavigationOpenExternal
//   - Every other scheme or host -> NavigationBlock
func ClassifyNavigation(allowedOrigin, targetURL string) NavigationAction {
	if targetURL == "" {
		return NavigationBlock
	}
	allowed, err := url.Parse(allowedOrigin)
	if err != nil || !strings.EqualFold(allowed.Scheme, schemeHTTP) || allowed.Host == "" {
		return NavigationBlock
	}
	target, err := url.Parse(targetURL)
	if err != nil || target.Opaque != "" {
		return NavigationBlock
	}
	if strings.EqualFold(target.Scheme, allowed.Scheme) &&
		strings.EqualFold(target.Host, allowed.Host) &&
		target.User == nil {
		return NavigationAllow
	}
	if isExternalHTTPSURL(target) {
		return NavigationOpenExternal
	}
	return NavigationBlock
}

// isExternalHTTPS reports whether rawURL is a valid https:// URL with a host and no userinfo.
func isExternalHTTPS(rawURL string) bool {
	if rawURL == "" {
		return false
	}
	target, err := url.Parse(rawURL)
	if err != nil || target.Opaque != "" {
		return false
	}
	return isExternalHTTPSURL(target)
}

func isExternalHTTPSURL(target *url.URL) bool {
	return strings.EqualFold(target.Scheme, schemeHTTPS) && target.Host != "" && target.User == nil
}

// NormalizeAppearance maps an appearance setting string to AppearanceDark, AppearanceLight,
// or AppearanceSystem. Empty, whitespace-only, or unknown values default to AppearanceSystem.
func NormalizeAppearance(mode string) string {
	switch strings.ToLower(strings.TrimSpace(mode)) {
	case AppearanceDark:
		return AppearanceDark
	case AppearanceLight:
		return AppearanceLight
	default:
		return AppearanceSystem
	}
}

func normalizeOptions(opts Options) (Options, string, error) {
	origin, err := OriginOf(opts.URL)
	if err != nil {
		return Options{}, "", err
	}
	if opts.Title == "" {
		opts.Title = DefaultTitle
	}
	if opts.Width <= 0 {
		opts.Width = DefaultWidth
	}
	if opts.Height <= 0 {
		opts.Height = DefaultHeight
	}
	return opts, origin, nil
}
