//go:build !windows && !darwin

package store

import (
	"errors"
	"os"
	"syscall"
)

// flushDir makes the entries of the folder at path durable. Only a file system that has no
// operation for it is let off, and its entries are then as durable as it makes them: fsync(2)
// gives EINVAL for what "does not support synchronization", and some network servers ENOTSUP.
// Any other error, such as a failing disk, is returned.
func flushDir(path string) error {
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()
	if err := d.Sync(); !dirSyncUnsupported(err) {
		return err
	}
	return nil
}

func dirSyncUnsupported(err error) bool {
	return errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOTSUP)
}
