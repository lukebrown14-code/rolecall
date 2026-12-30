package fsnotify

import (
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// Close returns even while an error waits for a reader that never comes.
func TestCloseReturnsWhileAnErrorWaits(t *testing.T) {
	w, err := NewWatcher()
	if err != nil {
		t.Fatal(err)
	}
	if err := w.Add(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	b := w.b.(*readDirChangesW)
	b.mu.Lock()
	var watched *watch
	for _, index := range b.watches {
		for _, found := range index {
			watched = found
		}
	}
	b.mu.Unlock()
	// No bytes read is how Windows reports that its buffer overflowed, which the reader sends
	// as an error. It comes before the request to close.
	if err := windows.PostQueuedCompletionStatus(b.port, 0, 0, &watched.ov); err != nil {
		t.Fatal(err)
	}
	closed := make(chan error, 1)
	go func() { closed <- w.Close() }()
	select {
	case err := <-closed:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("Close did not return")
	}
}
