//go:build linux && !nogui

package window

import (
	"os"
	"testing"
)

func TestDesktopRenderer(t *testing.T) {
	const gib = 1 << 30
	for _, tc := range []struct {
		name     string
		ram      uint64
		override string
		want     string
	}{
		{"older laptop", 4 * gib, "", "cairo"},
		{"eight GiB", 8 * gib, "", "cairo"},
		{"more memory", 16 * gib, "", ""},
		{"unknown memory", 0, "", ""},
		{"explicit choice", 4 * gib, "gl", "gl"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("GSK_RENDERER", tc.override)
			if tc.override == "" {
				if err := os.Unsetenv("GSK_RENDERER"); err != nil {
					t.Fatal(err)
				}
			}
			restore := prepareRenderer(tc.ram)
			if got := os.Getenv("GSK_RENDERER"); got != tc.want {
				t.Errorf("renderer = %q, want %q", got, tc.want)
			}
			restore()
			if got, ok := os.LookupEnv("GSK_RENDERER"); got != tc.override || ok != (tc.override != "") {
				t.Errorf("renderer after presentation = %q, set = %v", got, ok)
			}
		})
	}
}

func TestGraphicsBackends(t *testing.T) {
	for _, override := range []string{"", "vulkan"} {
		t.Setenv("GSK_RENDERER", "")
		t.Setenv("GDK_DISABLE", override)
		if err := os.Unsetenv("GSK_RENDERER"); err != nil {
			t.Fatal(err)
		}
		want := override
		if override == "" {
			if err := os.Unsetenv("GDK_DISABLE"); err != nil {
				t.Fatal(err)
			}
			want = "gl,vulkan"
		}
		restore := prepareRenderer(4 << 30)
		if got := os.Getenv("GDK_DISABLE"); got != want {
			t.Errorf("disabled backends = %q, want %q", got, want)
		}
		restore()
		if got, ok := os.LookupEnv("GDK_DISABLE"); got != override || ok != (override != "") {
			t.Errorf("restored backends = %q, set = %v", got, ok)
		}
	}
}
