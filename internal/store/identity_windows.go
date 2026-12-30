package store

import (
	"os"
	"syscall"
)

// lstatIdentity takes what it says about path from an open handle, which carries the file's
// identity; os.Lstat looks that up later, by path. The handle follows no link and stops no
// other program renaming or deleting the file.
func lstatIdentity(path string) (os.FileInfo, error) {
	name, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, &os.PathError{Op: "lstat", Path: path, Err: err}
	}
	var h syscall.Handle
	err = whileInUse(func() (err error) {
		h, err = syscall.CreateFile(name, 0,
			syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE,
			nil, syscall.OPEN_EXISTING, syscall.FILE_FLAG_BACKUP_SEMANTICS|syscall.FILE_FLAG_OPEN_REPARSE_POINT, 0)
		return err
	})
	if err != nil {
		return nil, &os.PathError{Op: "lstat", Path: path, Err: err}
	}
	f := os.NewFile(uintptr(h), path)
	defer func() { _ = f.Close() }()
	return f.Stat()
}
