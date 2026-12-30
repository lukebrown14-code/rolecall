//go:build windows

package store

import (
	"errors"
	"syscall"
)

// dirSyncUnsupported reports the errors Windows gives when asked to flush a folder, which it
// has no call for: NTFS keeps folder entries in its own journal. Any other error, such as a
// failing disk, is not one of these.
func dirSyncUnsupported(err error) bool {
	const invalidFunction, invalidHandle = syscall.Errno(1), syscall.Errno(6)
	return errors.Is(err, syscall.ERROR_ACCESS_DENIED) || errors.Is(err, invalidHandle) || errors.Is(err, invalidFunction)
}
