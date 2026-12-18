//go:build (linux || darwin) && !cgo && !nogui

package desktop

// The native window on Linux and macOS is a CGo shell, so a desktop build without CGo
// cannot work. Fail the build here, by name, rather than ship a binary with no window:
// build with CGO_ENABLED=1, or add -tags nogui for the MCP-only build.
var _ = desktop_window_needs_CGO_ENABLED_1_or_build_with_tags_nogui
