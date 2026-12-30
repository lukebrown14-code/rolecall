//go:build linux && !nogui

package window

import (
	"os"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/process"
)

func TestDesktopRenderer(t *testing.T) {
	const gib = 1 << 30
	for _, tc := range []struct {
		name     string
		ram      uint64
		hasGPU   bool
		override string
		low      bool
	}{
		{"older laptop", 4 * gib, true, "", true},
		{"eight GiB", 8 * gib, true, "", true},
		{"above eight GiB", 8*gib + 1, true, "", false},
		{"no GPU", 16 * gib, false, "", true},
		{"no GPU and unknown memory", 0, false, "", true},
		{"GPU and unknown memory", 0, true, "", false},
		{"explicit choice", 4 * gib, false, "gl", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			initial := map[string]string{
				"GSK_RENDERER":                   tc.override,
				"GDK_DISABLE":                    "",
				"WEBKIT_DISABLE_DMABUF_RENDERER": "",
			}
			for key, value := range initial {
				t.Setenv(key, value)
				if value == "" {
					if err := os.Unsetenv(key); err != nil {
						t.Fatal(err)
					}
				}
			}
			restore := prepareRenderer(tc.ram, tc.hasGPU)
			defer restore()

			want := initial
			if tc.low {
				want = map[string]string{
					"GSK_RENDERER":                   "cairo",
					"GDK_DISABLE":                    "gl,vulkan",
					"WEBKIT_DISABLE_DMABUF_RENDERER": "1",
				}
			}
			for key, value := range want {
				if got := nativeRendererSetting(key); got != value {
					t.Errorf("native %s = %q, want %q", key, got, value)
				}
			}

			env := process.Capture(t.Context(), 5*time.Second, process.Job{Name: "env"})
			if env.Err != nil {
				t.Fatal(env.Err)
			}
			child := make(map[string]string)
			for line := range strings.SplitSeq(env.Stdout, "\n") {
				if key, value, ok := strings.Cut(line, "="); ok {
					child[key] = value
				}
			}
			for key, value := range initial {
				if got, set := child[key]; got != value || set != (value != "") {
					t.Errorf("unexpected %s in external program environment", key)
				}
			}

			restore()
			for key, value := range initial {
				if got := nativeRendererSetting(key); got != value {
					t.Errorf("restored native %s = %q, want %q", key, got, value)
				}
			}
		})
	}
}

func TestGraphicsBackendOverrides(t *testing.T) {
	t.Setenv("GSK_RENDERER", "")
	if err := os.Unsetenv("GSK_RENDERER"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("GDK_DISABLE", "vulkan")
	t.Setenv("WEBKIT_DISABLE_DMABUF_RENDERER", "0")

	restore := prepareRenderer(4<<30, true)
	defer restore()

	for _, check := range []struct{ key, want string }{
		{"GSK_RENDERER", "cairo"},
		{"GDK_DISABLE", "vulkan"},
		{"WEBKIT_DISABLE_DMABUF_RENDERER", "0"},
	} {
		if got := nativeRendererSetting(check.key); got != check.want {
			t.Errorf("native %s = %q, want %q", check.key, got, check.want)
		}
	}
}
