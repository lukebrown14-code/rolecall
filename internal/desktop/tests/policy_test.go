package desktop_test

import (
	"context"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/desktop"
)

func TestOriginOf(t *testing.T) {
	t.Run("accepts loopback http URLs with a port", func(t *testing.T) {
		got, err := desktop.OriginOf("http://127.0.0.1:43210/secret/?t=abc123")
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
			if origin, err := desktop.OriginOf(bad); err == nil {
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
		want   desktop.NavigationAction
	}{
		{"sign-in link on own origin", "http://127.0.0.1:41234/abc/?t=tok", desktop.NavigationAllow},
		{"screen on own origin", "http://127.0.0.1:41234/abc/leads?status=Lead", desktop.NavigationAllow},
		{"events stream on own origin", "http://127.0.0.1:41234/abc/events", desktop.NavigationAllow},
		{"external https link", "https://example.com/jobs/123", desktop.NavigationOpenExternal},
		{"external https with query and fragment", "https://jobs.example.org/role?id=9#apply", desktop.NavigationOpenExternal},
		{"uppercase HTTPS scheme", "HTTPS://example.com/", desktop.NavigationOpenExternal},
		{"another port on 127.0.0.1", "http://127.0.0.1:41235/abc/", desktop.NavigationBlock},
		{"localhost same port", "http://localhost:41234/abc/", desktop.NavigationBlock},
		{"external plain http", "http://example.com/jobs/123", desktop.NavigationBlock},
		{"userinfo spoofing on own origin", "http://evil@127.0.0.1:41234/abc/", desktop.NavigationBlock},
		{"userinfo on https", "https://alex@example.test/", desktop.NavigationBlock},
		{"https with no host", "https:///path", desktop.NavigationBlock},
		{"file scheme", "file:///etc/passwd", desktop.NavigationBlock},
		{"javascript scheme", "javascript:alert(1)", desktop.NavigationBlock},
		{"mailto scheme", "mailto:jobs@example.test", desktop.NavigationBlock},
		{"data scheme", "data:text/html,<h1>hi</h1>", desktop.NavigationBlock},
		{"custom scheme", "custom://open", desktop.NavigationBlock},
		{"about blank", "about:blank", desktop.NavigationBlock},
		{"empty URL", "", desktop.NavigationBlock},
		{"malformed URL", "http://[::1", desktop.NavigationBlock},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := desktop.ClassifyNavigation(allowed, tc.target); got != tc.want {
				t.Errorf("ClassifyNavigation(%q, %q) = %v, want %v", allowed, tc.target, got, tc.want)
			}
		})
	}
}

func TestRunRejectsInvalidURL(t *testing.T) {
	if err := desktop.Run(context.Background(), desktop.Options{URL: "https://example.com"}); err == nil {
		t.Fatal("Run accepted non-loopback URL, want error")
	}
}
