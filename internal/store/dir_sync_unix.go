//go:build !windows && !darwin

package store

import (
	"errors"
	"os"
	"syscall"
)

// syncDir makes the entries of the folder at path durable. Only a file system that has no
// operation for it is let off, and its entries are then as durable as it makes them: fsync(2)
// gives EINVAL for what "does not support synchronization", and some network servers ENOTSUP.
// Any other error, such as a failing disk, is returned.
func syncDir(path string) (supported bool, err error) {
	d, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer func() { _ = d.Close() }()
	err = d.Sync()
	if dirSyncUnsupported(err) {
		return false, nil
	}
	return err == nil, err
}

func dirSyncUnsupported(err error) bool {
	return errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOTSUP)
}
