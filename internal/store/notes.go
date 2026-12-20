package store

import (
	"errors"
	"os"
	"path/filepath"
)

const notesFile = "notes.md"

// ErrNotesChanged reports a notes.md that is not the one the caller read.
var ErrNotesChanged = errors.New("notes.md changed since it was read")

// Notes is notes.md as the Owner wrote it, and the revision that names it. A missing file
// is no notes and the revision "". It is read as it is, so AddNote can keep every byte.
type Notes struct {
	data []byte
	has  bool
}

// Revision names this text of notes.md.
func (n Notes) Revision() string {
	if !n.has {
		return ""
	}
	return string(revisionOf(n.data))
}

// ReadNotes reads notes.md of the Application in folder, never through a link.
func (s *Store) ReadNotes(folder string) (Notes, error) {
	if err := s.application(folder); err != nil {
		return Notes{}, err
	}
	b, err := readRegular(filepath.Join(folder, notesFile))
	if errors.Is(err, os.ErrNotExist) {
		return Notes{}, nil
	}
	if err != nil {
		return Notes{}, err
	}
	return Notes{data: b, has: true}, nil
}

// EnsureNotes creates an empty notes file without changing existing notes.
func (s *Store) EnsureNotes(folder string) error {
	return s.exclusively(func(s *Store) error {
		if err := s.applicationRecord(folder); err != nil {
			return err
		}
		path := filepath.Join(folder, notesFile)
		if _, err := os.Stat(path); err == nil {
			return nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		return s.atomicWrite(path, nil, privateFileMode)
	})
}
