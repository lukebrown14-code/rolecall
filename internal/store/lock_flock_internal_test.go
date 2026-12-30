//go:build linux || darwin

package store

import (
	"errors"
	"os"
	"testing"
	"time"
)

// Some network disks have no locks, and a Workspace there can still be written. Windows
// refuses instead: see lock_windows_internal_test.go.
func TestAFileSystemWithoutLocksIsWrittenUnlocked(t *testing.T) {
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
