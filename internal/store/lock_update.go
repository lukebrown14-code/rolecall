package store

import (
	"errors"
	"os"
	"path/filepath"
)

const updateUseFile = ".rolecall-update-use"

var ErrUpdateInUse = errors.New("Rolecall is in use")

// HoldWorkspaceUpdateUse holds a shared lock while an AI client uses this Workspace,
// or an exclusive lock during update handoff. It does not take the Workspace write
// lock. The OS releases it even if a process exits without closing the handle.
func HoldWorkspaceUpdateUse(workspace string, updating bool) (*os.File, error) {
	lock := workspaceLock{path: filepath.Join(workspace, updateUseFile)}
	file, err := lock.open()
	if err != nil {
		return nil, err
	}
	if err := lockUpdateUse(file, updating); err != nil {
		_ = file.Close()
		return nil, err
	}
	now, err := os.Lstat(lock.path)
	mine, statErr := file.Stat()
	if err != nil || statErr != nil || !os.SameFile(now, mine) {
		_ = file.Close()
		return nil, errors.New("the update lock file moved while Rolecall opened it")
	}
	return file, nil
}
