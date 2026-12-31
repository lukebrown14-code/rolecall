//go:build linux && !nogui

package window

import (
	"runtime"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/testenv/gtkloop"
)

// GTK closes a cancelled dialog on the thread that cancelled it, so a cancel from a Go
// thread must reach the dialog on the main loop, once it has finished opening, even one asked
// before it opened.
// Not parallel: both cases run GLib's one default main loop.
func TestCancelClosesTheDialogOnTheMainLoop(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	for name, openFirst := range map[string]bool{"open dialog": true, "not yet open": false} {
		t.Run(name, func(t *testing.T) {
			runtime.LockOSThread() // a subtest is its own goroutine
			defer runtime.UnlockOSThread()
			dialog := gtkloop.New()
			defer dialog.Close()
			if openFirst {
				dialog.Run()
			}
			done := make(chan struct{})
			go func() { // runs on another thread, as this one is locked
				defer close(done)
				cancelDialog(dialog.Cancellable())
			}()
			<-done
			dialog.Run()
			if got, want := dialog.Cancelled(), (gtkloop.Cancel{Heard: true, OnLoop: true, AfterOpen: true}); got != want {
				t.Errorf("dialog saw %+v, want %+v", got, want)
			}
		})
	}
}
