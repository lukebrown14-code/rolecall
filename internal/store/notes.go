package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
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

// Text is notes.md as a screen or a client reads it (DocumentText).
func (n Notes) Text() string { return DocumentText(string(n.data)) }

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
		if _, err := os.Lstat(path); err == nil {
			return nil
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
		if err := s.exchange(path, nil, privateFileMode, nil, "", nil); !errors.Is(err, ErrReplacedChanged) {
			return err
		}
		return nil // another program has just made it
	})
}

// The Desktop app's writes to notes.md. Each says which text it was made against, and is
// refused when the file holds another by now, so it never writes over what someone else
// wrote.

// AddNote adds a note, under a "## " heading, to the end of notes.md, so every byte already
// there stays as it is and apart from it. was is
// the Revision the caller showed: a file that holds anything else is ErrNotesChanged and is
// left alone. before is the file as it was, and now the Revision written, both for
// PutNotesBack; they are given with an UnfinishedError too, as the note is then there. The text as
// it was goes to ApplicationChanges first.
func (s *Store) AddNote(folder, heading, note, was string) (before Notes, now string, err error) {
	err = s.exclusively(func(s *Store) error {
		before, now, err = s.addNote(folder, heading, note, was)
		return err
	})
	return before, now, err
}

func (s *Store) addNote(folder, heading, note, was string) (before Notes, now string, err error) {
	if err := s.applicationRecord(folder); err != nil {
		return Notes{}, "", err
	}
	text := "## " + heading + "\n\n" + strings.TrimSpace(strings.ReplaceAll(note, "\r\n", "\n")) + "\n"
	before, err = s.ReadNotes(folder)
	if err != nil {
		return Notes{}, "", err
	}
	if before.Revision() != was {
		return Notes{}, "", ErrNotesChanged
	}
	if old := string(before.data); old != "" {
		// A blank line between, whatever the file ends with.
		ends := len(old) - len(strings.TrimRight(old, "\n"))
		text = old + strings.Repeat("\n", max(0, len("\n\n")-ends)) + text
	}
	after := Notes{data: []byte(text), has: true}
	if before.has {
		if _, err := s.keepNotes(folder, before, "add_note"); err != nil {
			return Notes{}, "", err
		}
	}
	if err := s.writeNotes(folder, after, was, keptInHistory); Made(err) {
		return before, after.Revision(), err
	} else if err != nil {
		return Notes{}, "", err
	}
	return before, after.Revision(), nil
}

// PutNotesBack undoes an AddNote: notes.md goes back to before, unless it no longer holds
// the Revision that AddNote wrote. The text with the note stays in ApplicationChanges.
func (s *Store) PutNotesBack(folder string, before Notes, wrote string) error {
	return s.exclusively(func(s *Store) error {
		if err := s.applicationRecord(folder); err != nil {
			return err
		}
		now, err := s.ReadNotes(folder)
		if err != nil {
			return err
		}
		if now.Revision() != wrote {
			return ErrNotesChanged
		}
		if now.has {
			if _, err := s.keepNotes(folder, now, "undo"); err != nil {
				return err
			}
		}
		return s.writeNotes(folder, before, wrote, keptInHistory)
	})
}

// keepNotes makes a confirmed copy of notes.md in the history, and returns its version.
func (s *Store) keepNotes(folder string, n Notes, reason string) (int64, error) {
	row, err := s.applicationRow(folder)
	if err != nil {
		return 0, err
	}
	version, err := s.keepChange(s.db, row.id, notesFile, n.data, reason)
	if err != nil {
		return 0, err
	}
	return version, s.confirmRecords()
}

// writeNotes replaces notes.md with n, or removes it when n is no file, while it still
// holds the revision was. The caller has a confirmed copy of what is there, and kept says where.
func (s *Store) writeNotes(folder string, n Notes, was, kept string) error {
	path := filepath.Join(folder, notesFile)
	unchanged := func(string) error {
		now, err := s.ReadNotes(folder)
		if err != nil {
			return err
		}
		if now.Revision() != was {
			return ErrNotesChanged
		}
		return nil
	}
	if !n.has {
		if err := unchanged(""); err != nil {
			return err
		}
		same := func(data []byte) bool { return Notes{data: data, has: true}.Revision() == was }
		if err := s.takeAway(path, kept, same, func() error { return unchanged("") }); err != nil {
			return err
		}
		return s.confirmDeleted(path, kept)
	}
	old, err := readEarlier(path)
	if err != nil {
		return err
	}
	mode := privateFileMode
	if old != nil {
		mode = old.mode
	}
	return s.exchange(path, n.data, mode, old, kept, unchanged)
}
