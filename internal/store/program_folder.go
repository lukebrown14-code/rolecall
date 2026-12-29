package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// ErrInProgramFolder reports a folder inside Rolecall's program folder. An update replaces
// that folder as a whole, so anything the Owner keeps there is deleted with it.
var ErrInProgramFolder = errors.New("this folder is inside Rolecall's program folder, which an update deletes")

// executablePath, when a test sets it, stands in for the running binary.
var executablePath = os.Executable

// programFolder is the folder an update replaces: Rolecall.app, or the share/rolecall that
// install.sh and the Linux packages fill. It is "" for any other layout, such as a build
// from source.
func programFolder() string {
	exe, err := executablePath()
	if err != nil {
		return ""
	}
	if exe, err = filepath.EvalSymlinks(exe); err != nil {
		return ""
	}
	for dir := filepath.Dir(exe); dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		if filepath.Ext(dir) == ".app" {
			return dir
		}
	}
	dir := filepath.Dir(exe)
	if filepath.Base(dir) == "rolecall" && filepath.Base(filepath.Dir(dir)) == "share" {
		return dir
	}
	return ""
}

// refuseProgramFolder returns ErrInProgramFolder when path, which need not exist yet, is
// the program folder or inside it. Folders are compared as files, so a link or another
// spelling of the same name does not get past.
func refuseProgramFolder(path string) error {
	program := programFolder()
	if program == "" {
		return nil
	}
	want, err := os.Stat(program)
	if err != nil {
		return err
	}
	dir, err := filepath.Abs(path)
	if err != nil {
		return err
	}
	// Follow links in the part that exists, so the walk up climbs the real folders.
	missing := ""
	for {
		real, err := filepath.EvalSymlinks(dir)
		if err == nil {
			dir = filepath.Join(real, missing)
			break
		}
		if !errors.Is(err, os.ErrNotExist) || dir == filepath.Dir(dir) {
			return err
		}
		missing = filepath.Join(filepath.Base(dir), missing)
		dir = filepath.Dir(dir)
	}
	for ; ; dir = filepath.Dir(dir) {
		if info, err := os.Stat(dir); err == nil && os.SameFile(info, want) {
			return fmt.Errorf("%w: %s is in %s. Move it somewhere else, such as your home folder", ErrInProgramFolder, strings.TrimSpace(path), program)
		}
		if dir == filepath.Dir(dir) {
			return nil
		}
	}
}
