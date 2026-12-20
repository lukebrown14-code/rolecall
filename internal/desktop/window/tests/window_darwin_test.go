//go:build darwin && !nogui

package window_test

import (
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/desktop/window"
)

func TestSetAppearanceAcceptsOnlyThemeValues(t *testing.T) {
	w := window.New()
	for _, mode := range []string{"system", "light", "dark"} {
		if err := w.SetAppearance(mode); err != nil {
			t.Errorf("SetAppearance(%q) = %v, want nil", mode, err)
		}
	}
	for _, bad := range []string{"", "Dark", "sepia"} {
		if err := w.SetAppearance(bad); err == nil {
			t.Errorf("SetAppearance(%q) = nil, want error", bad)
		}
	}
}
