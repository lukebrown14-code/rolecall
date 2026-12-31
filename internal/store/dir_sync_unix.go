//go:build !windows && !darwin

package store

import (
	"errors"
	"os"
	"syscall"
)

// flushDir makes the entries of the folder at path durable. dirSyncUnsupported knows
// the error of a file system that has no operation for it: fsync(2) gives EINVAL for what "does
// not support synchronization", and some network servers ENOTSUP.
func flushDir(path string) error {
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()
	return d.Sync()
}

func dirSyncUnsupported(err error) bool {
	return errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOTSUP)
}
