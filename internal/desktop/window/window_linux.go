//go:build linux && !nogui

package window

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
	"os"
	"runtime"
	"runtime/cgo"
	"sync"
	"syscall"
	"unsafe"
)

// Window is a live native GTK4 + WebKitGTK 6.0 window implementing screens.Host. Create one
// with New, pass it to screens.WithHost before Run, and call Run on the main goroutine.
type Window struct {
	mu           sync.RWMutex
	state        *C.rolecall_app_state
	openExternal func(string) error
	appearance   string
	runDone      chan struct{}
	nextPick     uint64
	picks        map[uint64]chan pickResult
}

// New creates an idle native Linux window handle ready to pass to screens.WithHost and Run.
func New() *Window {
	return &Window{
		appearance: AppearanceSystem,
		picks:      map[uint64]chan pickResult{},
	}
}

// On memory-constrained desktops Vulkan can fail even a small swapchain
// allocation and crash GTK. Respect a renderer chosen by the user.
func prepareRenderer(ram uint64) func() {
	const limit = 8 << 30
	const renderer = "GSK_RENDERER"
	const disable = "GDK_DISABLE"
	if _, set := os.LookupEnv(renderer); set || ram == 0 || ram > limit {
		return func() {}
	}
	if os.Setenv(renderer, "cairo") != nil {
		return func() {}
	}
	// Avoid loading unused graphics drivers even when Cairo draws the window.
	_, configured := os.LookupEnv(disable)
	changed := !configured && os.Setenv(disable, "gl,vulkan") == nil
	return sync.OnceFunc(func() {
		if changed {
			_ = os.Unsetenv(disable)
		}
		_ = os.Unsetenv(renderer)
	})
}

// Restore the environment before the user can launch an external editor.
//
//export rolecallWindowPresented
func rolecallWindowPresented(handle C.uintptr_t) {
	cgo.Handle(handle).Value().(*windowSession).restoreRenderer()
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

	var info syscall.Sysinfo_t
	var ram uint64
	if syscall.Sysinfo(&info) == nil {
		ram = uint64(info.Totalram) * uint64(info.Unit)
	}
	restoreRenderer := prepareRenderer(ram)
	defer restoreRenderer()

	if C.rolecall_has_display() == 0 {
		return ErrNoDisplay
	}

	handle := cgo.NewHandle(&windowSession{
		restoreRenderer: restoreRenderer,
		window:          w,
		allowedOrigin:   origin,
		openExternal:    opts.OpenExternal,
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
// local folder path. ok is false with a nil error when the Owner cancels the dialog. A
// cancelled ctx returns at once but leaves the dialog for the Owner to close.
func (w *Window) PickFolder(ctx context.Context, title, initial string) (string, bool, error) {
	if asking.Load() {
		return "", false, errQuestionOpen
	}
	cTitle := C.CString(title)
	defer C.free(unsafe.Pointer(cTitle))
	cInitial := C.CString(initial)
	defer C.free(unsafe.Pointer(cInitial))
	res, err := w.await(ctx, func(state *C.rolecall_app_state, id C.uint64_t) (unsafe.Pointer, bool) {
		return nil, C.rolecall_pick_folder(state, cTitle, cInitial, id) != 0
	})
	return res.path, res.ok, err
}

// confirm asks one question in a native GTK4 message modal to the window.
func (w *Window) confirm(ctx context.Context, q question) (bool, error) {
	cMessage := C.CString(q.message)
	defer C.free(unsafe.Pointer(cMessage))
	cDetail := C.CString(q.detail)
	defer C.free(unsafe.Pointer(cDetail))
	cAccept := C.CString(q.accept)
	defer C.free(unsafe.Pointer(cAccept))
	res, err := w.await(ctx, func(state *C.rolecall_app_state, id C.uint64_t) (unsafe.Pointer, bool) {
		cancellable := C.rolecall_confirm(state, cMessage, cDetail, cAccept, id)
		return cancellable, cancellable != nil
	})
	return res.ok, err
}

// await opens a native dialog and waits for its answer. open reports false when the window
// is not running. A cancelled ctx closes the dialog if open returned its GCancellable.
func (w *Window) await(ctx context.Context, open func(*C.rolecall_app_state, C.uint64_t) (unsafe.Pointer, bool)) (pickResult, error) {
	if err := ctx.Err(); err != nil {
		return pickResult{}, err
	}
	w.mu.Lock()
	if w.state == nil {
		w.mu.Unlock()
		return pickResult{}, ErrWindowNotRunning
	}
	w.nextPick++
	id := w.nextPick
	ch := make(chan pickResult, 1)
	if w.picks == nil {
		w.picks = map[uint64]chan pickResult{}
	}
	w.picks[id] = ch
	runDone := w.runDone
	cancellable, ok := open(w.state, C.uint64_t(id))
	if !ok {
		delete(w.picks, id)
		w.mu.Unlock()
		return pickResult{}, ErrWindowNotRunning
	}
	w.mu.Unlock()
	defer C.rolecall_cancellable_unref(cancellable)

	select {
	case res, open := <-ch:
		if !open {
			return pickResult{}, ErrWindowNotRunning
		}
		return res, res.err
	case <-runDone:
		w.dropPick(id)
		return pickResult{}, ErrWindowNotRunning
	case <-ctx.Done():
		cancelDialog(cancellable)
		w.dropPick(id)
		return pickResult{}, ctx.Err()
	}
}

// cancelDialog asks the GTK main loop to close a dialog. It is safe from any thread.
func cancelDialog(cancellable unsafe.Pointer) { C.rolecall_cancel_pick(cancellable) }

// Reveal shows saved files in the system file manager.
func (w *Window) Reveal(paths ...string) error {
	if asking.Load() {
		return errQuestionOpen
	}
	return RevealPaths(paths...)
}

// OpenExternal validates an https:// URL and opens it in the system default browser.
func (w *Window) OpenExternal(rawURL string) error {
	if asking.Load() {
		return errQuestionOpen
	}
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

func openExternalURL(target string) error { return openWithDesktop(target) }
