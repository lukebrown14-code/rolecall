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
	"errors"
	"fmt"
	"runtime"
	"runtime/cgo"
	"sync"
	"unsafe"

	"github.com/lukebrown14-code/rolecall/internal/process"
)

type pickResult struct {
	path string
	ok   bool
	err  error
}

type windowSession struct {
	window        *Window
	allowedOrigin string
	openExternal  func(string) error
}

// Window is a live native GTK4 + WebKitGTK 6.0 window implementing web.Host. Create one
// with New, pass it to web.WithHost before Run, and call Run on the main goroutine.
type Window struct {
	mu           sync.RWMutex
	state        *C.rolecall_app_state
	openExternal func(string) error
	appearance   string
	runDone      chan struct{}
	nextPick     uint64
	picks        map[uint64]chan pickResult
}

// New creates an idle native Linux window handle ready to pass to web.WithHost and Run.
func New() *Window {
	return &Window{
		appearance: AppearanceSystem,
		picks:      map[uint64]chan pickResult{},
	}
}

// Run opens a native GTK4 + WebKitGTK 6.0 window pointing at opts.URL and blocks until
// the window is closed or ctx is cancelled. Closing the window or cancelling ctx exits
// cleanly and returns nil.
func (w *Window) Run(ctx context.Context, opts Options) error {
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
		window:        w,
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
		appearance: appearanceCode(w.appearanceNow()),
		handle:     C.uintptr_t(handle),
	}
	state := C.rolecall_state_new(&cfg)
	C.free(unsafe.Pointer(cAppID))
	C.free(unsafe.Pointer(cTitle))
	C.free(unsafe.Pointer(cURL))

	runDone := make(chan struct{})
	w.mu.Lock()
	if w.state != nil {
		w.mu.Unlock()
		C.rolecall_state_free(state)
		return errors.New("desktop window is already running")
	}
	w.state = state
	w.openExternal = opts.OpenExternal
	w.runDone = runDone
	w.mu.Unlock()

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

	w.mu.Lock()
	w.state = nil
	w.openExternal = nil
	w.runDone = nil
	for id, ch := range w.picks {
		delete(w.picks, id)
		close(ch)
	}
	w.mu.Unlock()
	close(runDone)

	C.rolecall_state_free(state)

	if status != 0 && ctx.Err() == nil {
		return fmt.Errorf("desktop window exited with status %d", int(status))
	}
	return nil
}

// PickFolder opens a native GTK4 folder dialog modal to the window and returns the chosen
// local folder path. ok is false with a nil error when the Owner cancels the dialog.
func (w *Window) PickFolder(ctx context.Context, title, initial string) (string, bool, error) {
	if err := ctx.Err(); err != nil {
		return "", false, err
	}

	cTitle := C.CString(title)
	defer C.free(unsafe.Pointer(cTitle))
	cInitial := C.CString(initial)
	defer C.free(unsafe.Pointer(cInitial))

	w.mu.Lock()
	if w.state == nil {
		w.mu.Unlock()
		return "", false, ErrWindowNotRunning
	}
	w.nextPick++
	id := w.nextPick
	ch := make(chan pickResult, 1)
	if w.picks == nil {
		w.picks = map[uint64]chan pickResult{}
	}
	w.picks[id] = ch
	runDone := w.runDone
	cancellable := C.rolecall_pick_folder(w.state, cTitle, cInitial, C.uint64_t(id))
	if cancellable == nil {
		delete(w.picks, id)
		w.mu.Unlock()
		return "", false, ErrWindowNotRunning
	}
	w.mu.Unlock()
	defer C.rolecall_cancellable_unref(cancellable)

	select {
	case res, open := <-ch:
		if !open {
			return "", false, ErrWindowNotRunning
		}
		return res.path, res.ok, res.err
	case <-runDone:
		w.dropPick(id)
		return "", false, ErrWindowNotRunning
	case <-ctx.Done():
		C.rolecall_cancel_pick(cancellable)
		w.dropPick(id)
		return "", false, ctx.Err()
	}
}

func (w *Window) dropPick(id uint64) {
	w.mu.Lock()
	delete(w.picks, id)
	w.mu.Unlock()
}

func (w *Window) completePick(id uint64, res pickResult) {
	w.mu.Lock()
	ch, ok := w.picks[id]
	delete(w.picks, id)
	w.mu.Unlock()
	if ok {
		ch <- res
	}
}

// Reveal shows saved files in the system file manager.
func (w *Window) Reveal(paths ...string) error { return RevealPaths(paths...) }

// OpenExternal validates an https:// URL and opens it in the system default browser.
func (w *Window) OpenExternal(rawURL string) error {
	if !isExternalHTTPS(rawURL) {
		return ErrExternalURL
	}
	w.mu.RLock()
	custom := w.openExternal
	state := w.state
	if custom != nil {
		w.mu.RUnlock()
		return custom(rawURL)
	}
	if state != nil {
		cURI := C.CString(rawURL)
		ok := C.rolecall_open_external(state, cURI)
		C.free(unsafe.Pointer(cURI))
		w.mu.RUnlock()
		if ok != 0 {
			return nil
		}
	} else {
		w.mu.RUnlock()
	}
	return openExternalURL(rawURL)
}

// SetAppearance records the requested appearance mode ("system", "dark", or "light") and,
// when the native GTK4 window is running, applies it live on the GTK main thread. Calling
// SetAppearance before Run sets the initial appearance applied as soon as the window opens.
func (w *Window) SetAppearance(mode string) error {
	normalized := NormalizeAppearance(mode)
	w.mu.Lock()
	w.appearance = normalized
	if w.state != nil {
		C.rolecall_set_appearance(w.state, appearanceCode(normalized))
	}
	w.mu.Unlock()
	return nil
}

func (w *Window) appearanceNow() string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return w.appearance
}

// Appearance returns the normalized appearance mode currently configured on the window.
func (w *Window) Appearance() string {
	w.mu.RLock()
	defer w.mu.RUnlock()
	return NormalizeAppearance(w.appearance)
}

func appearanceCode(mode string) C.int {
	switch NormalizeAppearance(mode) {
	case AppearanceDark:
		return C.ROLECALL_APPEARANCE_DARK
	case AppearanceLight:
		return C.ROLECALL_APPEARANCE_LIGHT
	default:
		return C.ROLECALL_APPEARANCE_SYSTEM
	}
}

// Reload reloads the active WebKitGTK WebView on the GTK main thread.
func (w *Window) Reload() error {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if w.state == nil {
		return ErrWindowNotRunning
	}
	if C.rolecall_reload(w.state) == 0 {
		return ErrWindowNotRunning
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

//export rolecallPickFolderDone
func rolecallPickFolderDone(handle C.uintptr_t, reqID C.uint64_t, rawPath *C.char, okFlag C.int, rawErr *C.char) {
	sess := cgo.Handle(handle).Value().(*windowSession)
	var res pickResult
	switch {
	case okFlag != 0 && rawPath != nil:
		res = pickResult{path: C.GoString(rawPath), ok: true}
	case rawErr != nil:
		res = pickResult{err: errors.New(C.GoString(rawErr))}
	}
	sess.window.completePick(uint64(reqID), res)
}

func openExternalURL(target string) error {
	opener := "xdg-open"
	if process.IsWSL() && process.OnPath("wslview") {
		opener = "wslview"
	}
	return process.Start(process.Command(opener, target))
}
