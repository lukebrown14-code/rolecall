package store

import (
	"errors"
	"os"
	"syscall"
)

// flushDir makes the entries of the folder at path durable. Go asks macOS for F_FULLFSYNC,
// which the system passes to the file system as a device control. One that does not know it, as
// on a network share, answers ENOTTY ("inappropriate ioctl") or ENOTSUP. An ordinary fsync is
// then the most there is. dirSyncUnsupported knows the error of a file system that does not have
// that either.
func flushDir(path string) error {
	d, err := os.Open(path)
	if err != nil {
		return err
	}
	defer func() { _ = d.Close() }()
	err = d.Sync()
	if errors.Is(err, syscall.ENOTTY) || errors.Is(err, syscall.ENOTSUP) {
		err = syscall.Fsync(int(d.Fd()))
	}
	return err
}

func dirSyncUnsupported(err error) bool {
	return errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOTSUP)
}
