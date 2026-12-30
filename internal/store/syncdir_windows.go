package store

import (
	"errors"
	"os"
	"syscall"
)

// cannotFlush reports that the file system does not flush folders.
func cannotFlush(err error) bool {
	const invalidFunction, invalidParameter = syscall.Errno(1), syscall.Errno(87)
	return errors.Is(err, errors.ErrUnsupported) || errors.Is(err, invalidFunction) || errors.Is(err, invalidParameter)
}

// syncDir flushes a folder's entries to disk. Windows flushes only through a handle that
// may write, which os.Open does not give for a folder.
func syncDir(path string) error {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return &os.PathError{Op: "sync", Path: path, Err: err}
	}
	h, err := syscall.CreateFile(name, syscall.GENERIC_WRITE,
		syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,
		nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return &os.PathError{Op: "sync", Path: path, Err: err}
	}
	defer func() { _ = syscall.CloseHandle(h) }()
	if err := syscall.FlushFileBuffers(h); err != nil {
		return &os.PathError{Op: "sync", Path: path, Err: err}
	}
	return nil
}
