//go:build freebsd || openbsd || netbsd || dragonfly || darwin

package fsnotify

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// The reader of a folder's Create event may Add that folder while the event goroutine is
// still recording it as its parent's child. The folder must keep the watch Add gave it, or
// no file made in it later is reported.
func TestAddWhileTheParentRecordsTheFolderKeepsItsWatch(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "fresh")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Lstat(dir)
	if err != nil {
		t.Fatal(err)
	}
	w, err := NewWatcher()
	if err != nil {
		t.Fatal(err)
	}
	defer w.Close()
	k := w.b.(*kqueue)

	// Hold the descriptors while both queue for them, Add first. The pauses only set that
	// order; the test must pass in any other.
	added, recorded := make(chan error, 1), make(chan error, 1)
	k.fds.Lock()
	go func() { added <- w.Add(dir) }()
	time.Sleep(100 * time.Millisecond)
	go func() {
		_, err := k.internalWatch(dir, fi)
		recorded <- err
	}()
	time.Sleep(100 * time.Millisecond)
	k.fds.Unlock()
	if err := <-added; err != nil {
		t.Fatal(err)
	}
	if err := <-recorded; err != nil {
		t.Fatal(err)
	}

	file := filepath.Join(dir, "resume.md")
	if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	deadline := time.After(10 * time.Second)
	for {
		select {
		case ev := <-w.Events:
			if ev.Name == file && ev.Has(Create) {
				return
			}
		case err := <-w.Errors:
			t.Fatal(err)
		case <-deadline:
			t.Fatal("a file made in the folder was never reported")
		}
	}
}
