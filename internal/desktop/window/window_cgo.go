//go:build (linux || darwin) && !nogui

package window

// The callbacks the native shells (window_linux.c, window_darwin.m) make into Go. Both
// shells share them so the navigation policy and the folder picker hand-off stay in one
// place.

/*
#include <stdint.h>
*/
import "C"

import (
	"errors"
	"runtime/cgo"
)

// pickResult is the answer to a native dialog: a chosen folder, or yes to a question.
type pickResult struct {
	path string
	ok   bool
	err  error
}

// windowSession is what a running shell reaches through its cgo.Handle.
type windowSession struct {
	restoreRenderer func()
	window          *Window
	allowedOrigin   string
	openExternal    func(string) error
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

//export rolecallClassifyNavigation
func rolecallClassifyNavigation(handle C.uintptr_t, rawURI *C.char) C.int {
	if rawURI == nil {
		return C.int(NavigationBlock)
	}
	sess := cgo.Handle(handle).Value().(*windowSession)
	return C.int(navigationDuring(sess.allowedOrigin, C.GoString(rawURI)))
}

//export rolecallQuestionOpen
func rolecallQuestionOpen() C.int {
	if asking.Load() {
		return 1
	}
	return 0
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

//export rolecallConfirmDone
func rolecallConfirmDone(handle C.uintptr_t, reqID C.uint64_t, yes C.int, rawErr *C.char) {
	sess := cgo.Handle(handle).Value().(*windowSession)
	res := pickResult{ok: yes == 1}
	if rawErr != nil {
		res = pickResult{err: errors.New(C.GoString(rawErr))}
	}
	sess.window.completePick(uint64(reqID), res)
}
