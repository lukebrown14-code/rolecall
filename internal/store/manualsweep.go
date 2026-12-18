package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// manualSweepsDir is the folder under jobs/ that records manual searches (SCHEMA.md).
const manualSweepsDir = "manual-sweeps"

// maxManualSweep is the most bytes one recorded run of manual searches takes.
const maxManualSweep = 1 << 20

// ErrManualSweepTooBig refuses a run of manual searches past maxManualSweep.
var ErrManualSweepTooBig = fmt.Errorf("a run of manual searches takes at most %d bytes", maxManualSweep)

// WriteManualSweep saves one run of manual searches as a new file jobs/manual-sweeps/<name>,
// private to the Owner, and returns where it is. ManualSweeps reads them back. It never
// replaces a file, and refuses (ErrLinked) to write through a symlinked jobs/ or
// manual-sweeps/.
func (s *Store) WriteManualSweep(name string, data []byte) (string, error) {
	if name != filepath.Base(name) || strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".json") {
		return "", fmt.Errorf("invalid manual search file name %q", name)
	}
	if len(data) > maxManualSweep {
		return "", ErrManualSweepTooBig
	}
	return writing(s, func(s *Store) (string, error) { return s.addManualSweep(name, data) })
}

func (s *Store) addManualSweep(name string, data []byte) (string, error) {
	dir := filepath.Join(s.root, "jobs", manualSweepsDir)
	if err := s.unlinked(dir); err != nil {
		return "", err
	}
	if _, err := realDir(s.root, s.fs(), "jobs", manualSweepsDir); err != nil {
		return "", err
	}
	path := filepath.Join(dir, name)
	// Looked at again just before the rename, as the file took time to write.
	err := atomicWriteIf(s.files, path, data, privateFileMode, func(string) error {
		if err := s.unlinked(path); err != nil {
			return err
		}
		exists, err := lexists(path)
		if err == nil && exists {
			err = &os.PathError{Op: opWrite, Path: path, Err: errors.New("is already there")}
		}
		return err
	})
	if err != nil {
		return "", err
	}
	return path, nil
}
