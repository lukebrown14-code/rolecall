//go:build linux || darwin

package screens_test

import (
	"os"
	"path/filepath"
	"strconv"
	"syscall"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"golang.org/x/sys/unix"
)

// awaitWriter returns once a write through s waits for the Workspace lock, which another Store
// has. v1 has a helper of the same name, so the tests that call it are the same there.
func awaitWriter(t *testing.T, s *store.Store) {
	t.Helper()
	awaitLockWaiters(t, s.Root(), 2)
}

// awaitLockWaiters returns once n files of this process are open on root's Workspace lock
// file for writing. A writer keeps the file open while it holds the lock and while it waits
// for it, so n is the holder and n-1 writers queued behind it.
func awaitLockWaiters(t *testing.T, root string, n int) {
	t.Helper()
	info, err := os.Stat(filepath.Join(root, ".rolecall-lock"))
	if err != nil {
		t.Fatal(err)
	}
	lock := info.Sys().(*syscall.Stat_t)
	for deadline := time.Now().Add(10 * time.Second); openOn(t, lock) < n; time.Sleep(time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("fewer than %d writers ever had the Workspace lock open", n)
		}
	}
}

// openOn counts this process's open files that are the file lock names and can be written. On
// macOS the file watcher opens each file of a folder it watches too, but never for writing.
func openOn(t *testing.T, lock *syscall.Stat_t) int {
	t.Helper()
	fds, err := os.ReadDir("/dev/fd")
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, entry := range fds {
		fd, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		var st syscall.Stat_t
		if syscall.Fstat(fd, &st) == nil && st.Dev == lock.Dev && st.Ino == lock.Ino {
			if flags, err := unix.FcntlInt(uintptr(fd), unix.F_GETFL, 0); err == nil && flags&unix.O_ACCMODE == unix.O_RDWR {
				count++
			}
		}
	}
	return count
}
