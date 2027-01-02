//go:build darwin && !nogui

package window

/*
#cgo CFLAGS: -fobjc-arc
#cgo LDFLAGS: -framework Cocoa -framework WebKit -framework CoreGraphics
#include <stdlib.h>
#include "window_darwin.h"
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

	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/process"
)

// AppKit runs only on the process's main thread. Locking here, during package init, keeps
// the main goroutine on that thread, so Run (called from main) can enter [NSApp run].
// Locking starts no AppKit code: `rolecall mcp` still never touches it.
func init() { runtime.LockOSThread() }

// Window is a live native AppKit + WKWebView window implementing screens.Host. Create one with
// New, pass it to screens.WithHost before Run, and call Run on the main goroutine.
type Window struct {
	mu           sync.RWMutex
	state        *C.rolecall_app_state
	openExternal func(string) error
	appearance   C.int
	runDone      chan struct{}
	nextPick     uint64
	picks        map[uint64]chan pickResult
}

// New creates an idle native macOS window handle ready to pass to screens.WithHost and Run.
func New() *Window {
	return &Window{picks: map[uint64]chan pickResult{}}
}

// Run opens a native AppKit window with a WKWebView pointing at opts.URL and blocks until
// the window is closed, the Owner quits, or ctx is cancelled; each returns nil. It must be
// called from the main goroutine.
func (w *Window) Run(ctx context.Context, opts Options) error {
	opts, origin, err := normalizeOptions(opts)
	if err != nil {
		return err
	}
	if ctx.Err() != nil {
		return nil
	}
	if C.rolecall_is_main_thread() == 0 {
		return errors.New("desktop window must run on the main thread")
	}
	if C.rolecall_has_display() == 0 {
		return ErrNoDisplay
	}

	handle := cgo.NewHandle(&windowSession{
		window:        w,
		allowedOrigin: origin,
		openExternal:  opts.OpenExternal,
	})
	defer handle.Delete()

	w.mu.Lock()
	if w.state != nil {
		w.mu.Unlock()
		return errors.New("desktop window is already running")
	}
	cTitle := C.CString(opts.Title)
	cURL := C.CString(opts.URL)
	cfg := C.rolecall_window_config{
		title:      cTitle,
		url:        cURL,
		width:      C.int(opts.Width),
		height:     C.int(opts.Height),
		min_width:  C.int(MinWidth),
		min_height: C.int(MinHeight),
		appearance: w.appearance,
		handle:     C.uintptr_t(handle),
	}
	state := C.rolecall_state_new(&cfg)
	C.free(unsafe.Pointer(cTitle))
	C.free(unsafe.Pointer(cURL))
	runDone := make(chan struct{})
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

// PickFolder opens a native NSOpenPanel folder sheet on the window and returns the chosen
// local folder path. ok is false with a nil error when the Owner cancels the panel.
func (w *Window) PickFolder(ctx context.Context, title, initial string) (string, bool, error) {
	if asking.Load() {
		return "", false, errQuestionOpen
	}
	cTitle := C.CString(title)
	defer C.free(unsafe.Pointer(cTitle))
	cInitial := C.CString(initial)
	defer C.free(unsafe.Pointer(cInitial))
	res, err := w.await(ctx, func(state *C.rolecall_app_state, id C.uint64_t) C.int {
		return C.rolecall_pick_folder(state, cTitle, cInitial, id)
	})
	return res.path, res.ok, err
}

// confirm asks one question in a native NSAlert sheet on the window.
func (w *Window) confirm(ctx context.Context, q question) (bool, error) {
	cMessage := C.CString(q.message)
	defer C.free(unsafe.Pointer(cMessage))
	cDetail := C.CString(q.detail)
	defer C.free(unsafe.Pointer(cDetail))
	cAccept := C.CString(q.accept)
	defer C.free(unsafe.Pointer(cAccept))
	res, err := w.await(ctx, func(state *C.rolecall_app_state, id C.uint64_t) C.int {
		return C.rolecall_confirm(state, cMessage, cDetail, cAccept, id)
	})
	return res.ok, err
}

// await opens a native sheet and waits for its answer. open returns 0 when the window is not
// running. A cancelled ctx closes the sheet.
func (w *Window) await(ctx context.Context, open func(*C.rolecall_app_state, C.uint64_t) C.int) (pickResult, error) {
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
	w.picks[id] = ch
	runDone := w.runDone
	state := w.state
	if open(state, C.uint64_t(id)) == 0 {
		delete(w.picks, id)
		w.mu.Unlock()
		return pickResult{}, ErrWindowNotRunning
	}
	w.mu.Unlock()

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
		w.mu.RLock()
		if w.state == state {
			C.rolecall_cancel_pick(state, C.uint64_t(id))
		}
		w.mu.RUnlock()
		w.dropPick(id)
		return pickResult{}, ctx.Err()
	}
}

// Reveal shows saved files in Finder.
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

// SetAppearance sets the window's light or dark appearance from the Theme setting
// ("system", "light" or "dark"). Before the window opens it is kept for Run.
func (w *Window) SetAppearance(mode string) error {
	var code C.int
	switch mode {
	case config.ThemeSystem:
		code = C.ROLECALL_APPEARANCE_SYSTEM
	case config.ThemeLight:
		code = C.ROLECALL_APPEARANCE_LIGHT
	case config.ThemeDark:
		code = C.ROLECALL_APPEARANCE_DARK
	default:
		return fmt.Errorf("unknown appearance %q", mode)
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	w.appearance = code
	if w.state != nil {
		C.rolecall_set_appearance(w.state, code)
	}
	return nil
}

// Reload reloads the active WKWebView on the main thread.
func (w *Window) Reload() error {
	w.mu.RLock()
	defer w.mu.RUnlock()
	if w.state == nil || C.rolecall_reload(w.state) == 0 {
		return ErrWindowNotRunning
	}
	return nil
}

func openExternalURL(target string) error {
	return process.Start(process.Command(openProgram, target))
}
