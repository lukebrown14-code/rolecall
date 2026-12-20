package screens

import (
	"errors"
	"strconv"
	"strings"
	"sync"
	"testing"
)

// undoN is the sequence number of a button's Href.
func undoN(a *undoAction) uint64 {
	i := strings.LastIndex(a.Href, "=")
	n, _ := strconv.ParseUint(a.Href[i+1:], 10, 64)
	return n
}

// A stale button (drawn before a newer change) undoes nothing, so it can never overwrite
// the newer change.
func TestUndoHolderRefusesAStaleButton(t *testing.T) {
	h := newUndoHolder(func(p string) string { return p })
	ran := 0
	first := h.record("first", func() error { ran++; return nil })
	second := h.record("second", func() error { ran++; return nil })
	if _, _, err := h.run(undoN(first)); !errors.Is(err, errStaleUndo) {
		t.Fatalf("the stale button ran: %v", err)
	}
	if ran != 0 {
		t.Fatal("the stale button changed something")
	}
	if label, _, err := h.run(undoN(second)); err != nil || label != "second" {
		t.Fatalf("the last button = %q, %v", label, err)
	}
	if ran != 1 || h.current() != nil {
		t.Fatalf("after the undo: ran %d, current %v", ran, h.current())
	}
}

// A failed undo keeps the change available, so it can be tried again.
func TestUndoHolderKeepsAFailedUndo(t *testing.T) {
	h := newUndoHolder(func(p string) string { return p })
	action := h.record("change", func() error { return errors.New("no") })
	if _, _, err := h.run(undoN(action)); err == nil {
		t.Fatal("a failed undo reported success")
	}
	if h.current() == nil {
		t.Fatal("a failed undo dropped the change")
	}
}

// Several requests at once must not race the holder.
func TestUndoHolderIsSafeConcurrently(t *testing.T) {
	h := newUndoHolder(func(p string) string { return p })
	var wg sync.WaitGroup
	for i := 0; i < 50; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			action := h.record("change", func() error { return nil })
			h.current()
			_, _, _ = h.run(undoN(action))
		}()
	}
	wg.Wait()
}
