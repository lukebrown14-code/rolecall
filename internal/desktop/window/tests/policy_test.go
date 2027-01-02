package window_test

import (
	"context"
	"errors"
	"runtime"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/desktop/window"
)

var _ screens.Host = (*window.Window)(nil)

func TestOriginOf(t *testing.T) {
	t.Run("accepts loopback http URLs with a port", func(t *testing.T) {
		got, err := window.OriginOf("http://127.0.0.1:43210/secret/?t=abc123")
		if err != nil {
			t.Fatalf("OriginOf unexpected error: %v", err)
		}
		if got != "http://127.0.0.1:43210" {
			t.Errorf("OriginOf = %q, want %q", got, "http://127.0.0.1:43210")
		}
	})

	for _, bad := range []string{
		"",
		"not a url",
		"https://127.0.0.1:43210/",
		"http://localhost:43210/",
		"http://127.0.0.1/",
		"http://example.com:43210/",
		"http://user@127.0.0.1:43210/",
		"file:///etc/passwd",
		"javascript:alert(1)",
	} {
		t.Run("rejects "+bad, func(t *testing.T) {
			if origin, err := window.OriginOf(bad); err == nil {
				t.Errorf("OriginOf(%q) = %q, nil; want error", bad, origin)
			}
		})
	}
}

func TestClassifyNavigation(t *testing.T) {
	const allowed = "http://127.0.0.1:41234"

	cases := []struct {
		name   string
		target string
		want   window.NavigationAction
	}{
		{"sign-in link on own origin", "http://127.0.0.1:41234/abc/?t=tok", window.NavigationAllow},
		{"screen on own origin", "http://127.0.0.1:41234/abc/leads?status=Lead", window.NavigationAllow},
		{"events stream on own origin", "http://127.0.0.1:41234/abc/events", window.NavigationAllow},
		{"external https link", "https://example.com/jobs/123", window.NavigationOpenExternal},
		{"external https with query and fragment", "https://jobs.example.org/role?id=9#apply", window.NavigationOpenExternal},
		{"uppercase HTTPS scheme", "HTTPS://example.com/", window.NavigationOpenExternal},
		{"another port on 127.0.0.1", "http://127.0.0.1:41235/abc/", window.NavigationBlock},
		{"localhost same port", "http://localhost:41234/abc/", window.NavigationBlock},
		{"external plain http", "http://example.com/jobs/123", window.NavigationBlock},
		{"userinfo spoofing on own origin", "http://evil@127.0.0.1:41234/abc/", window.NavigationBlock},
		{"userinfo on https", "https://alex@example.test/", window.NavigationBlock},
		{"https with no host", "https:///path", window.NavigationBlock},
		{"file scheme", "file:///etc/passwd", window.NavigationBlock},
		{"javascript scheme", "javascript:alert(1)", window.NavigationBlock},
		{"mailto scheme", "mailto:jobs@example.test", window.NavigationBlock},
		{"data scheme", "data:text/html,<h1>hi</h1>", window.NavigationBlock},
		{"custom scheme", "custom://open", window.NavigationBlock},
		{"about blank", "about:blank", window.NavigationBlock},
		{"empty URL", "", window.NavigationBlock},
		{"malformed URL", "http://[::1", window.NavigationBlock},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := window.ClassifyNavigation(allowed, tc.target); got != tc.want {
				t.Errorf("ClassifyNavigation(%q, %q) = %v, want %v", allowed, tc.target, got, tc.want)
			}
		})
	}
}

func TestRunRejectsInvalidURL(t *testing.T) {
	if err := window.Run(context.Background(), window.Options{URL: "https://example.com"}); err == nil {
		t.Fatal("Run accepted non-loopback URL, want error")
	}
}

func TestWindowIdleHostActions(t *testing.T) {
	w := window.New()

	// A native shell (Linux, macOS) reports that no window is open yet; a nogui build
	// has no window at all; any other platform has no shell yet.
	nativeShell := window.BuiltWithGUI() && (runtime.GOOS == "linux" || runtime.GOOS == "darwin")
	wantIdleErr := window.ErrUnsupported
	switch {
	case !window.BuiltWithGUI():
		wantIdleErr = window.ErrNoGUI
	case nativeShell:
		wantIdleErr = window.ErrWindowNotRunning
	}

	if _, ok, err := w.PickFolder(context.Background(), "Choose Workspace", ""); ok || !errors.Is(err, wantIdleErr) {
		t.Errorf("idle PickFolder = (_, %v, %v), want (false, %v)", ok, err, wantIdleErr)
	}
	if ok, err := w.ConfirmEditor(context.Background(), `"code --wait"`); ok || !errors.Is(err, wantIdleErr) {
		t.Errorf("idle ConfirmEditor = (%v, %v), want (false, %v)", ok, err, wantIdleErr)
	}
	if err := w.Reload(); !errors.Is(err, wantIdleErr) {
		t.Errorf("idle Reload = %v, want %v", err, wantIdleErr)
	}
	if nativeShell {
		if err := w.Reveal(); !errors.Is(err, window.ErrNoRevealPaths) {
			t.Errorf("Reveal() = %v, want ErrNoRevealPaths", err)
		}
		if err := w.SetAppearance("dark"); err != nil {
			t.Errorf("SetAppearance = %v, want nil", err)
		}
	} else if err := w.Reveal("/tmp/file.pdf"); !errors.Is(err, wantIdleErr) {
		t.Errorf("Reveal = %v, want %v", err, wantIdleErr)
	}
	for _, bad := range []string{"", "http://example.test", "file:///etc/passwd", "javascript:alert(1)", "https://alex@example.test"} {
		if err := w.OpenExternal(bad); !errors.Is(err, window.ErrExternalURL) {
			t.Errorf("OpenExternal(%q) = %v, want ErrExternalURL", bad, err)
		}
	}
}
