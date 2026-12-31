package store

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// syncDir makes the entries of the folder at path durable. FlushFileBuffers needs a handle that
// may write, which os.Open does not give: without it every folder is ERROR_ACCESS_DENIED. With
// it, access denied is a real refusal and is returned. Only a file system that has no such
// operation is let off.
func syncDir(path string) (supported bool, err error) {
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		return false, err
	}
	const share = windows.FILE_SHARE_READ | windows.FILE_SHARE_WRITE | windows.FILE_SHARE_DELETE
	d, err := windows.CreateFile(name, windows.GENERIC_READ|windows.GENERIC_WRITE, share, nil,
		windows.OPEN_EXISTING, windows.FILE_FLAG_BACKUP_SEMANTICS, 0)
	if err != nil {
		return false, &os.PathError{Op: "open", Path: path, Err: err}
	}
	defer func() { _ = windows.CloseHandle(d) }()
	err = windows.FlushFileBuffers(d)
	if dirSyncUnsupported(err) {
		return false, nil
	}
	if err != nil {
		return false, &os.PathError{Op: "sync", Path: path, Err: err}
	}
	return true, nil
}

func dirSyncUnsupported(err error) bool {
	return errors.Is(err, windows.ERROR_INVALID_FUNCTION) || errors.Is(err, windows.ERROR_NOT_SUPPORTED)
}
