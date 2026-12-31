package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"

	"github.com/lukebrown14-code/rolecall/internal/private"
)

// makeDir makes the folder dir, private from the start, unless it is there. Why others may read it is
// for KeepPrivate to say.
func makeDir(dir string) error {
	if err := os.MkdirAll(filepath.Dir(dir), dirMode); err != nil {
		return err
	}
	if _, err := private.Mkdir(dir); !errors.Is(err, os.ErrExist) {
		return err
	}
	return os.MkdirAll(dir, dirMode) // an error unless it is a folder
}

// tempNames is what write calls its temporary files.
var tempNames = regexp.MustCompile(`^\.config-[0-9]+$`)

// keepLeftPrivate makes private the settings that a crash of an earlier release left in dir.
func keepLeftPrivate(dir string) error {
	entries, err := os.ReadDir(dir)
	for _, entry := range entries {
		if tempNames.MatchString(entry.Name()) && entry.Type().IsRegular() {
			if _, one := private.Windows.Inside(filepath.Join(dir, entry.Name())); !errors.Is(one, os.ErrNotExist) {
				err = errors.Join(err, one)
			}
		}
	}
	return err
}

// KeepPrivate makes config.toml at path, and the folder of Rolecall's own that it is in, readable by
// the Owner's Windows account alone, and then what a crash left of an earlier save. It changes nothing
// else in the folder. A file or folder that is a link leads to the Owner's own: then only the file is
// made private, where it is. Elsewhere the modes the files are made with do this, so it does nothing.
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
		if _, err := private.Windows.Folder(dir); err != nil && !errors.Is(err, private.ErrUnknownAccount) {
			return err
		}
		return errors.Join(keepFilePrivate(path, true), keepLeftPrivate(dir))
	}
	return keepFilePrivate(path, false)
}

// keepFilePrivate makes config.toml at path private. ours is whether its folder is Rolecall's own.
func keepFilePrivate(path string, ours bool) error {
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
	return private.Windows.File(target)
}
