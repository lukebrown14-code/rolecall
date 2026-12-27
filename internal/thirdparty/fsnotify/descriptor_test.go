package fsnotify

import (
	"bytes"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"
)

// A Watcher closed or given a new path while files come and go never closes a descriptor
// that is not its own: files that others open meanwhile keep what was written to them.
func TestWatcherLeavesOtherDescriptorsAlone(t *testing.T) {
	root := t.TempDir()
	stop := make(chan struct{})
	var wg sync.WaitGroup
	running := func() bool {
		select {
		case <-stop:
			return false
		default:
			return true
		}
	}

	// Files nobody watches, opened and closed all the time, so a number that is freed is
	// soon theirs.
	for i := range 4 {
		wg.Go(func() {
			path := filepath.Join(root, fmt.Sprintf("bystander-%d", i))
			want := bytes.Repeat([]byte{byte('a' + i)}, 512)
			for running() {
				if err := os.WriteFile(path, want, 0o600); err != nil {
					t.Errorf("write a file nobody watches: %v", err)
					return
				}
				if got, err := os.ReadFile(path); err != nil || !bytes.Equal(got, want) {
					t.Errorf("read a file nobody watches: %d bytes, %v", len(got), err)
					return
				}
			}
		})
	}

	// Folders that are watched, with files made and removed in them as a database makes and
	// removes its journal.
	for i := range 4 {
		dir := filepath.Join(root, fmt.Sprintf("watched-%d", i))
		if err := os.MkdirAll(filepath.Join(dir, "inner"), 0o700); err != nil {
			t.Fatal(err)
		}
		wg.Go(func() {
			for n := 0; running(); n++ {
				path := filepath.Join(dir, fmt.Sprintf("journal-%d", n%3))
				if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
					t.Errorf("write a watched file: %v", err)
					return
				}
				if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
					t.Errorf("remove a watched file: %v", err)
					return
				}
			}
		})
		wg.Go(func() {
			for running() {
				w, err := NewWatcher()
				if err != nil {
					t.Errorf("start a Watcher: %v", err)
					return
				}
				drained := make(chan struct{})
				go func() {
					defer close(drained)
					for range w.Events {
					}
				}()
				go func() {
					for range w.Errors {
					}
				}()
				_ = w.Add(dir)
				_ = w.Add(filepath.Join(dir, "inner"))
				time.Sleep(time.Millisecond)
				if err := w.Close(); err != nil {
					t.Errorf("close a Watcher: %v", err)
				}
				<-drained
			}
		})
	}

	time.Sleep(3 * time.Second)
	close(stop)
	finished := make(chan struct{})
	go func() { wg.Wait(); close(finished) }()
	select {
	case <-finished:
	case <-time.After(20 * time.Second):
		// Its queue or its quit pipe was closed by another Watcher.
		t.Fatal("a closed Watcher never ended")
	}
}
