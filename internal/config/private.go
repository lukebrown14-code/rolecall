package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/lukebrown14-code/rolecall/internal/private"
)

// KeepPrivate makes config.toml at path, and the folder of Rolecall's own that it is in, readable by
// the Owner's Windows account alone. It changes nothing else in the folder. A file or folder that is
// a link leads to the Owner's own: then only the file is made private, where it is. Elsewhere the
// modes the files are made with do this, so it does nothing.
func KeepPrivate(path string) error {
	if private.Windows == nil {
		return nil
	}
	dir := filepath.Dir(path)
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil // no settings yet
	}
	if err != nil {
		return err
	}
	ours := info.Mode().Type() == fs.ModeDir
	if ours {
		if _, err := private.Windows.Folder(dir, false); err != nil && !errors.Is(err, private.ErrUnknownAccount) {
			return err
		}
	}
	file, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil
	case err != nil:
		return err
	case ours && file.Mode().IsRegular():
		_, err = private.Windows.Inside(path)
		return err
	}
	target, err := filepath.EvalSymlinks(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return private.Windows.File(target, false)
}
