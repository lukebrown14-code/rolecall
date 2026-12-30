package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/lukebrown14-code/rolecall/internal/private"
)

// KeepPrivate makes the settings file at path, and the folder of Rolecall's own that it is in,
// readable by the Owner's Windows account alone. A file that path links to is made private where it
// is. Elsewhere the modes the files are made with do this, so it does nothing.
func KeepPrivate(path string) error {
	if private.Windows == nil {
		return nil
	}
	dir, err := filepath.EvalSymlinks(filepath.Dir(path))
	if errors.Is(err, os.ErrNotExist) {
		return nil // no settings yet
	}
	if err != nil {
		return err
	}
	if _, err := private.Windows.Folder(dir, false); err != nil {
		return err
	}
	var failed error
	_ = filepath.WalkDir(dir, func(at string, entry fs.DirEntry, err error) error {
		if err == nil && at != dir && entry.Type()&fs.ModeSymlink == 0 {
			err = private.Windows.Inside(at)
		}
		if failed == nil && !errors.Is(err, os.ErrNotExist) {
			failed = err
		}
		return nil
	})
	target, err := filepath.EvalSymlinks(path)
	if err == nil && filepath.Dir(target) != dir {
		err = private.Windows.File(target)
	}
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return errors.Join(failed, err)
}
