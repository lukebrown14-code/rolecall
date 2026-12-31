package store

import (
	"errors"
	"os"
	"syscall"
)

// syncDir makes the entries of the folder at path durable. Go asks macOS for F_FULLFSYNC,
// which the system passes to the file system as a device control. One that does not know it, as
// on a network share, answers ENOTTY ("inappropriate ioctl") or ENOTSUP. An ordinary fsync is
// then the most there is, and only one that the file system does not have either is let off.
// Any other error, such as a failing disk, is returned.
func syncDir(path string) (supported bool, err error) {
	d, err := os.Open(path)
	if err != nil {
		return false, err
	}
	defer func() { _ = d.Close() }()
	err = d.Sync()
	if errors.Is(err, syscall.ENOTTY) || errors.Is(err, syscall.ENOTSUP) {
		err = syscall.Fsync(int(d.Fd()))
	}
	if dirSyncUnsupported(err) {
		return false, nil
	}
	return err == nil, err
}

func dirSyncUnsupported(err error) bool {
	return errors.Is(err, syscall.EINVAL) || errors.Is(err, syscall.ENOTSUP)
}
