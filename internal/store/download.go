package store

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// OpenCVPDF opens a CV's built PDF for download, never through a link. A CV with no PDF,
// or one whose PDF is gone, satisfies os.ErrNotExist. The caller closes it.
func (s *Store) OpenCVPDF(cv CV) (io.ReadSeekCloser, string, time.Time, error) {
	if cv.PDF == "" || cv.Name == "" || cv.Name != filepath.Base(cv.Name) || strings.HasPrefix(cv.Name, ".") ||
		cv.PDF != filepath.Base(cv.PDF) {
		return nil, "", time.Time{}, os.ErrNotExist
	}
	dir, err := realDir(s.root, nil, cvDir, outDir, cv.Name)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, errLinkedFolder) {
		return nil, "", time.Time{}, os.ErrNotExist
	}
	if err != nil {
		return nil, "", time.Time{}, err
	}
	f, err := openRegular(filepath.Join(dir, cv.PDF))
	if err != nil {
		return nil, "", time.Time{}, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, "", time.Time{}, err
	}
	return f, cv.PDF, info.ModTime(), nil
}

// openRegular opens a regular file, so a link put in its place is never followed.
func openRegular(path string) (*os.File, error) {
	seen, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !seen.Mode().IsRegular() {
		return nil, &os.PathError{Op: opRead, Path: path, Err: errors.New("not a regular file")}
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	// The very file looked at, so never a link put in its place since.
	info, err := f.Stat()
	if err == nil && !os.SameFile(seen, info) {
		err = &os.PathError{Op: opRead, Path: path, Err: errors.New("changed while it was opened")}
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}
