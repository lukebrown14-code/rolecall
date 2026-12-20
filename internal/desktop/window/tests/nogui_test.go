//go:build nogui

package window_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/desktop/window"
)

func TestNoGUIReportsUnavailableAndReturnsErrNoGUI(t *testing.T) {
	if window.BuiltWithGUI() {
		t.Fatal("BuiltWithGUI() = true under nogui build tag, want false")
	}
	err := window.Run(context.Background(), window.Options{
		URL: "http://127.0.0.1:43210/secret/?t=tok",
	})
	if !errors.Is(err, window.ErrNoGUI) {
		t.Fatalf("Run() = %v, want %v", err, window.ErrNoGUI)
	}
}
