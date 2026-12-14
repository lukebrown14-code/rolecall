package store

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// cvName is what may name a CV file.
var cvName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)

// CVName is the CV that "general", "general.md" or "cv/general.md" asks for: the <name> of
// cv/<name>.md. ok is false when it names no CV.
func CVName(name string) (stem string, ok bool) {
	stem = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(name), cvDir+"/"), ".md")
	return stem, cvName.MatchString(stem)
}

// ErrCVExists reports a CV that WriteCV was not told to replace.
var ErrCVExists = errors.New("the CV already exists")

// CVSpellingError reports a CV asked for in other capitals than its file has. Where the
// disk ignores case, writing it would write that file.
type CVSpellingError struct {
	// Name is the CV as its file spells it.
	Name string
}

func (e *CVSpellingError) Error() string { return "the CV is spelled " + e.Name }

// WriteCV writes cv/<name>.md, private to the Owner, and reports whether it replaced one.
// cv/ also holds what the Owner wrote or imported, so a file already there is replaced
// only when replace is set, and only a regular file is. No other file in cv/ is touched
// but the copy KeepingPrevious makes.
func (s *Store) WriteCV(name string, data []byte, replace bool) (replaced bool, err error) {
	return writing(s, func(s *Store) (bool, error) { return s.writeCV(name, data, replace) })
}

func (s *Store) writeCV(name string, data []byte, replace bool) (replaced bool, err error) {
	if !cvName.MatchString(name) {
		return false, fmt.Errorf("invalid CV name %q", name)
	}
	dir := filepath.Join(s.root, cvDir)
	if err := s.fs().MkdirAll(dir, privateDirMode); err != nil {
		return false, err
	}
	if _, err := s.inside(dir); err != nil {
		return false, err
	}
	file := name + ".md"
	entries, err := os.ReadDir(dir)
	if err != nil {
		return false, err
	}
	for _, entry := range entries {
		if entry.Name() != file && strings.EqualFold(entry.Name(), file) {
			return false, &CVSpellingError{Name: strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name()))}
		}
	}
	path := filepath.Join(dir, file)
	// Looked at again just before the rename, so a file that appeared meanwhile is kept.
	err = s.replace(path, data, privateFileMode, func() error {
		info, err := os.Lstat(path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			replaced = false
			return nil
		case err != nil:
			return err
		case !replace:
			return ErrCVExists
		case !info.Mode().IsRegular():
			return &os.PathError{Op: opWrite, Path: path, Err: errors.New("is not a regular file")}
		}
		replaced = true
		return nil
	})
	if err != nil {
		return false, err
	}
	return replaced, nil
}
