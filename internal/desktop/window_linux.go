//go:build linux && !nogui

package desktop

/*
#cgo pkg-config: gtk4 webkitgtk-6.0
#include <stdlib.h>
#include "window_linux.h"
*/
import "C"

import (
	"context"
	"fmt"
	"runtime"
	"runtime/cgo"
	"unsafe"

	"github.com/lukebrown14-code/rolecall/internal/process"
)

type windowSession struct {
	allowedOrigin string
	openExternal  func(string) error
}

// Run opens a native GTK4 + WebKitGTK 6.0 window pointing at opts.URL and blocks until
// the window is closed or ctx is cancelled. Closing the window or cancelling ctx exits
// cleanly and returns nil.
func Run(ctx context.Context, opts Options) error {
	opts, origin, err := normalizeOptions(opts)
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return nil
	}

	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	if C.rolecall_has_display() == 0 {
		return ErrNoDisplay
	}

	handle := cgo.NewHandle(&windowSession{
		allowedOrigin: origin,
		openExternal:  opts.OpenExternal,
	})
	defer handle.Delete()

	cAppID := C.CString(AppID)
	cTitle := C.CString(opts.Title)
	cURL := C.CString(opts.URL)
	cfg := C.rolecall_window_config{
		app_id:     cAppID,
		title:      cTitle,
		url:        cURL,
		width:      C.int(opts.Width),
		height:     C.int(opts.Height),
		min_width:  C.int(MinWidth),
		min_height: C.int(MinHeight),
		handle:     C.uintptr_t(handle),
	}
	state := C.rolecall_state_new(&cfg)
	C.free(unsafe.Pointer(cAppID))
	C.free(unsafe.Pointer(cTitle))
	C.free(unsafe.Pointer(cURL))

	done := make(chan struct{})
	watchDone := make(chan struct{})
	go func() {
		defer close(watchDone)
		select {
		case <-ctx.Done():
			C.rolecall_request_quit(state)
		case <-done:
		}
	}()

	status := C.rolecall_run(state)
	close(done)
	<-watchDone
	C.rolecall_state_free(state)

	if status != 0 && ctx.Err() == nil {
		return fmt.Errorf("desktop window exited with status %d", int(status))
	}
	return nil
}

//export rolecallClassifyNavigation
func rolecallClassifyNavigation(handle C.uintptr_t, rawURI *C.char) C.int {
	if rawURI == nil {
		return C.int(NavigationBlock)
	}
	sess := cgo.Handle(handle).Value().(*windowSession)
	return C.int(ClassifyNavigation(sess.allowedOrigin, C.GoString(rawURI)))
}

//export rolecallOpenExternal
func rolecallOpenExternal(handle C.uintptr_t, rawURI *C.char) C.int {
	if rawURI == nil {
		return 0
	}
	sess := cgo.Handle(handle).Value().(*windowSession)
	if sess.openExternal == nil {
		return 0
	}
	uri := C.GoString(rawURI)
	go func() { _ = sess.openExternal(uri) }()
	return 1
}

//export rolecallOpenExternalFallback
func rolecallOpenExternalFallback(rawURI *C.char) {
	if rawURI == nil {
		return
	}
	uri := C.GoString(rawURI)
	go func() { _ = openExternalURL(uri) }()
}

func openExternalURL(target string) error {
	opener := "xdg-open"
	if process.IsWSL() && process.OnPath("wslview") {
		opener = "wslview"
	}
	return process.Start(process.Command(opener, target))
}
