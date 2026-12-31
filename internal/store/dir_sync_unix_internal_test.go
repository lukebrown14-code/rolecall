//go:build !windows

package store

import (
	"os"
	"syscall"
	"testing"
)

// Only a file system that has no way to flush a folder is let off. A disk that fails is not.
func TestOnlyAFolderThatCannotBeFlushedAtAllIsLetOff(t *testing.T) {
	t.Parallel()
	for err, want := range map[syscall.Errno]bool{
		syscall.EINVAL: true, syscall.ENOTSUP: true, syscall.ENOTTY: false,
		syscall.EIO: false, syscall.ENOSPC: false, syscall.EDQUOT: false, syscall.EACCES: false, syscall.ENOENT: false,
	} {
		if got := dirSyncUnsupported(&os.PathError{Op: "sync", Path: "folder", Err: err}); got != want {
			t.Errorf("%v: %v, want %v", err, got, want)
		}
	}
}
