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
	"path/filepath"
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

// A DRM render node is usable only if this process can open it. Checking access
// avoids treating an inaccessible device (for example in a container) as a GPU.
// This probe does not load a graphics stack before GTK chooses its renderer.
func hasUsableRenderNode() bool {
	nodes, _ := filepath.Glob("/dev/dri/renderD*")
	for _, node := range nodes {
		info, err := os.Stat(node)
		if err != nil || info.Mode()&os.ModeCharDevice == 0 {
			continue
		}
		device, err := os.OpenFile(node, os.O_RDWR, 0)
		if err == nil {
			_ = device.Close()
			return true
		}
	}
	return false
}

// Use software rendering on memory-constrained desktops and when Linux has no
// accessible GPU. Respect a renderer chosen by the Owner.
func prepareRenderer(ram uint64, hasGPU bool) func() {
	const limit = 8 << 30
	if _, set := os.LookupEnv("GSK_RENDERER"); set || (hasGPU && (ram == 0 || ram > limit)) {
		return func() {}
	}

	// GTK and WebKit read libc's environment. Keep the defaults there so Go's
	// os/exec won't pass them to Editors, reminders or other external programs.
	var changed []*C.char
	for _, setting := range [...]struct{ name, value string }{
		{"GSK_RENDERER", "cairo"},
		{"GDK_DISABLE", "gl,vulkan"},
		{"WEBKIT_DISABLE_DMABUF_RENDERER", "1"},
	} {
		name := C.CString(setting.name)
		value := C.CString(setting.value)
		// overwrite=0 preserves even an explicitly empty Owner setting.
		added := C.getenv(name) == nil && C.setenv(name, value, 0) == 0
		C.free(unsafe.Pointer(value))
		if added {
			changed = append(changed, name)
		} else {
			C.free(unsafe.Pointer(name))
		}
	}
	return sync.OnceFunc(func() {
		for _, name := range changed {
			C.unsetenv(name)
			C.free(unsafe.Pointer(name))
		}
	})
}

func nativeRendererSetting(key string) string {
	name := C.CString(key)
	defer C.free(unsafe.Pointer(name))
	return C.GoString(C.getenv(name))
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
	restoreRenderer := prepareRenderer(ram, hasUsableRenderNode())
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

func openExternalURL(target string) error { return openWithDesktop(target) }
