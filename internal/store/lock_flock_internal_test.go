//go:build linux || darwin

package store

import (
	"errors"
	"os"
	"path/filepath"
	"syscall"
	"testing"
	"time"
)

// Some network disks have no locks, and a Workspace there can still be written. Windows
// refuses instead: see lock_windows_internal_test.go.
func TestAFileSystemWithoutLocksIsWrittenUnlocked(t *testing.T) {
	t.Parallel()
	s, folder := lockBench(t)
	s.lock.try = func(*os.File) error { return errNoLocks }
	if err := s.EnsureNotes(folder); err != nil {
		t.Fatal(err)
	}
	// One call of this process at a time still.
	s.lock.wait = 30 * time.Millisecond
	err := s.Exclusively(t.Context(), func(*Store) error { return s.EnsureNotes(folder) })
	if !errors.Is(err, ErrLocked) {
		t.Errorf("two writers at once: %v", err)
	}
}

// A pipe put where the Workspace folder was, after the lock file was opened, holds no one
// up: there is then no line to stand in.
func TestAPipeInPlaceOfTheFolderDoesNotBlockTheLine(t *testing.T) {
	t.Parallel()
	folder := filepath.Join(t.TempDir(), "workspace")
	if err := os.Mkdir(folder, privateDirMode); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(folder, lockFile))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if err := os.Rename(folder, folder+"-moved"); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(folder, uint32(privateFileMode)); err != nil {
		t.Fatal(err)
	}
	took := make(chan error)
	go func() {
		try, leave := openPlace(f)
		defer leave()
		took <- try()
	}()
	select {
	case err := <-took:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(5 * time.Second):
		// Opened for writing too, the pipe lets the stuck open return.
		if w, err := os.OpenFile(folder, os.O_WRONLY|syscall.O_NONBLOCK, 0); err == nil {
			_ = w.Close()
		}
		t.Error("the place in line was still being opened after 5 seconds")
	}
}
