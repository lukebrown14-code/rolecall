//go:build !windows

package store

import (
	"errors"
	"syscall"
)

// dirSyncUnsupported reports the errors a file system gives when it has no way to flush a
// folder, as some network and FUSE ones do. Its entries are then as durable as it makes them.
// Any other error, such as a failing disk, is not one of these.
func dirSyncUnsupported(err error) bool {
	return errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOTSUP) ||
		errors.Is(err, syscall.EOPNOTSUPP) || errors.Is(err, syscall.ENOTTY)
}
