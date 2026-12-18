//go:build nogui

package desktop_test

import (
	"context"
	"errors"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/desktop"
)

func TestNoGUIReportsUnavailableAndReturnsErrNoGUI(t *testing.T) {
	if desktop.BuiltWithGUI() {
		t.Fatal("BuiltWithGUI() = true under nogui build tag, want false")
	}
	err := desktop.Run(context.Background(), desktop.Options{
		URL: "http://127.0.0.1:43210/secret/?t=tok",
	})
	if !errors.Is(err, desktop.ErrNoGUI) {
		t.Fatalf("Run() = %v, want %v", err, desktop.ErrNoGUI)
	}
}
