//go:build windows

package store

import (
	"errors"
	"maps"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

// takeAlone opens path as a program that shares it with nobody does.
func takeAlone(t *testing.T, path string) (letGo func()) {
	t.Helper()
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	h, err := windows.CreateFile(name, windows.GENERIC_READ, 0, nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if h == windows.InvalidHandle {
		t.Fatal(err)
	}
	return func() {
		if err := windows.CloseHandle(h); err != nil {
			t.Error(err)
		}
	}
}

// A lock file that another program keeps to itself cannot be locked, so a write waits for
// it as for the lock, and is refused if it is not let go in time.
func TestAWriteWaitsForALockFileThatIsNotShared(t *testing.T) {
	t.Parallel()
	s, folder := lockBench(t)
	letGo := takeAlone(t, s.lock.path)
	s.lock.wait = 100 * time.Millisecond
	before := workspaceTree(t, s.root)
	if err := s.EnsureNotes(folder); !errors.Is(err, ErrLocked) {
		t.Errorf("write = %v, want ErrLocked", err)
	}
	if len(workspaceTree(t, s.root)) != len(before) {
		t.Error("it wrote without the lock")
	}
	s.lock.wait = lockWait
	time.AfterFunc(100*time.Millisecond, letGo)
	if err := s.EnsureNotes(folder); err != nil {
		t.Errorf("a write once the file is let go: %v", err)
	}
}

func TestTheLockFileCanBeReadWhileItIsHeld(t *testing.T) {
	t.Parallel()
	s, _ := lockBench(t)
	if err := os.WriteFile(s.lock.path, []byte("old"), privateFileMode); err != nil {
		t.Fatal(err)
	}
	defer hold(t, s.root)()
	if got, err := os.ReadFile(s.lock.path); err != nil || string(got) != "old" {
		t.Errorf("read = %q, %v", got, err)
	}
}

func TestAReadOnlyLockFileRefusesTheWrite(t *testing.T) {
	t.Parallel()
	s, folder := lockBench(t)
	if err := os.WriteFile(s.lock.path, nil, 0o400); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(s.lock.path, 0o600) })
	if err := s.EnsureNotes(folder); !errors.Is(err, os.ErrPermission) {
		t.Errorf("write = %v, want a refusal", err)
	}
}

func TestADiskThatCannotLockIsRefusedInPlainWords(t *testing.T) {
	t.Parallel()
	for _, said := range []error{windows.ERROR_NOT_SUPPORTED, windows.ERROR_CALL_NOT_IMPLEMENTED, windows.ERROR_INVALID_FUNCTION} {
		t.Run(said.Error(), func(t *testing.T) {
			if got := lockError(said); got != ErrCannotLock {
				t.Fatalf("lockError(%v) = %v, want ErrCannotLock", said, got)
			}
			s, folder := lockBench(t)
			s.lock.try = func(*os.File) error { return lockError(said) }
			before := workspaceTree(t, s.root)
			if err := s.EnsureNotes(folder); err != ErrCannotLock {
				t.Errorf("write = %v, want ErrCannotLock", err)
			}
			if !maps.Equal(before, workspaceTree(t, s.root)) {
				t.Error("the refused write changed the Workspace")
			}
		})
	}
}

func TestOtherLockFailuresAreNotTakenForADiskWithoutLocks(t *testing.T) {
	t.Parallel()
	if got := lockError(nil); got != nil {
		t.Errorf("lockError(nil) = %v", got)
	}
	if got := lockError(windows.ERROR_LOCK_VIOLATION); got != errLockHeld {
		t.Errorf("a held lock = %v, want errLockHeld", got)
	}
	if got := lockError(windows.ERROR_ACCESS_DENIED); got != windows.ERROR_ACCESS_DENIED {
		t.Errorf("another failure = %v, want it as it is", got)
	}
}
