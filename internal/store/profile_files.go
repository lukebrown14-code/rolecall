package store

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"
)

// ProfileFileText reads one file of the Owner's profile/ for a reader: its text passes
// through DocumentText, so no control or escape sequence reaches the reader. name must be
// a plain file name; a missing file returns an error satisfying os.ErrNotExist, and a link
// that leads outside the Workspace is ErrOutsideWorkspace. Read-only.
func (s *Store) ProfileFileText(name string) (string, error) {
	if name == "" || name != filepath.Base(name) || name == "." || name == ".." {
		return "", fmt.Errorf("invalid Profile file name %q", name)
	}
	b, err := s.ReadBuildFile(filepath.Join(s.root, "profile", name))
	if err != nil {
		return "", err
	}
	return DocumentText(string(b)), nil
}

// ProfileFiles reads every Profile file that exists: master-profile.md first, then the
// other Profile files in profileFileNames order. Read-only.
func (s *Store) ProfileFiles() ([]ProfileFile, error) {
	return s.profileFiles(append([]string{masterProfileName}, profileFileNames...))
}

func (s *Store) profileFiles(names []string) ([]ProfileFile, error) {
	var files []ProfileFile
	for _, name := range names {
		text, err := s.ProfileFileText(name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		files = append(files, ProfileFile{Name: name, Path: filepath.Join("profile", name), Body: text})
	}
	return files, nil
}

// The Desktop app's writes to the three other Profile files that SCHEMA.md ("Who may change
// what") lets it write: profile/projects.md, profile/writing-preferences.md and
// profile/phrasing-bank.md. One writer, WriteProfileFile, takes the file by its fixed name
// and never by a path, so nothing outside that list can be reached through it. master-profile.md
// has its own section writer (profile_write.go) and is not on the list.
//
// A write is refused when the file no longer holds the revision the editor read
// (ErrProfileFileChanged); the text is kept byte for byte, with the file's own line ending,
// so a save with nothing changed writes nothing; and what it replaces is kept once in
// profile/.previous/ (KeepingPrevious). The file's own bytes are what the Owner reads and the
// AI client reads: nothing is added to them.

// maxProfileFileBytes is the most one of these files may hold, so an editor never carries
// more than a form can send back.
const maxProfileFileBytes = 256 << 10

var (
	// ErrProfileFileName reports a name that is not one of the Profile files the Desktop
	// app may write.
	ErrProfileFileName = errors.New("is not a Profile file the Desktop app may write")
	// ErrProfileFileChanged reports a Profile file that is not the one the editor read.
	ErrProfileFileChanged = errors.New("changed since it was read")
	// ErrProfileFileText reports a file or text the editor cannot keep byte for byte: it
	// is not UTF-8, holds a NUL, or is larger than an editor carries.
	ErrProfileFileText = errors.New("is not plain UTF-8 text of a size the editor can keep exactly")
	// ErrProfileFileEnding reports a file whose line endings are mixed, or bare CRs, which
	// a text box cannot hand back unchanged.
	ErrProfileFileEnding = errors.New("mixes line endings, which the editor cannot keep exactly")
	// ErrProfileFolder reports a Workspace with no profile/ folder: the editor never makes it.
	ErrProfileFolder = errors.New("is not there, and the editor does not make it")
)

// EditableProfileFiles are the names of the Profile files the Desktop app may write, in the
// order the Profile screen lists them.
func EditableProfileFiles() []string { return slices.Clone(profileFileNames) }

// checkProfileFileName refuses any name but one of the three, whatever else it is.
func checkProfileFileName(name string) error {
	if !slices.Contains(profileFileNames, name) {
		return &os.PathError{Op: opWrite, Path: name, Err: ErrProfileFileName}
	}
	return nil
}

// ReadProfileFile reads one of the three Profile files for its editor: the bytes as they are
// and the revision that names them, never through a link. A missing file is no document
// (Exists false) and no error, so the editor can make it. A name outside the three is
// ErrProfileFileName.
func (s *Store) ReadProfileFile(name string) (ProfileDoc, error) {
	if err := checkProfileFileName(name); err != nil {
		return ProfileDoc{}, err
	}
	return s.readProfileDoc(name)
}

// Text is the document as an editor holds it: its exact text, or the reason it cannot be
// edited exactly (ErrProfileFileText, ErrProfileFileEnding). A missing file is "".
func (p ProfileDoc) Text() (string, error) {
	if err := editableText(p.data); err != nil {
		return "", err
	}
	if _, err := lineEndingOf(string(p.data)); err != nil {
		return "", err
	}
	return string(p.data), nil
}

// editableText refuses what an editor would change on the way through: bytes that are not
// UTF-8, a NUL, or more than it carries.
func editableText(b []byte) error {
	if len(b) > maxProfileFileBytes || !utf8.Valid(b) || bytes.IndexByte(b, 0) >= 0 {
		return ErrProfileFileText
	}
	return nil
}

// lineEndingOf is the one line ending text uses: "\r\n" or "\n" (also when it has no line
// break). Mixed endings, and a CR that is not half of CRLF, are ErrProfileFileEnding, as a
// text box turns every break into one kind and could not hand the rest back as it was.
func lineEndingOf(text string) (string, error) {
	crlf := strings.Count(text, "\r\n")
	lf := strings.Count(text, "\n") - crlf
	cr := strings.Count(text, "\r") - crlf
	switch {
	case cr > 0 || (crlf > 0 && lf > 0):
		return "", ErrProfileFileEnding
	case crlf > 0:
		return "\r\n", nil
	}
	return "\n", nil
}

// inFileEnding is text, as a browser hands it back (every break CRLF, or a bare CR or LF
// from a script), with each break as eol.
func inFileEnding(text, eol string) string {
	text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
	if eol == "\n" {
		return text
	}
	return strings.ReplaceAll(text, "\n", eol)
}

// ProfileFileEdit is one WriteProfileFile, with what PutProfileFileBack needs to take it
// back.
type ProfileFileEdit struct {
	before  []byte
	existed bool
	wrote   string
	changed bool
}

// Changed reports that the file now holds other bytes than it did. A save of the text the
// file already held writes nothing, and there is nothing to undo.
func (e ProfileFileEdit) Changed() bool { return e.changed }

// Created reports that the file was not there before.
func (e ProfileFileEdit) Created() bool { return e.changed && !e.existed }

// Revision names the file as the write left it.
func (e ProfileFileEdit) Revision() string { return e.wrote }

// WriteProfileFile writes text as profile/<name>, one of EditableProfileFiles, and only
// while the file still holds the revision was (ErrProfileFileChanged; "" for a file that is
// not there, which is then made, in a profile/ folder that must already exist). Nothing but
// a regular file is written, and never through a link. The text is kept as it is typed, apart
// from its line breaks, which become the file's own (LF for a new file); a text equal to the
// file's writes nothing. The file is private and written atomically, and what it replaces is
// copied to profile/.previous/<name> first (KeepingPrevious); a copy that cannot be made
// refuses the write. The read, the compare and the write are one change under the Workspace
// lock.
func (s *Store) WriteProfileFile(name, text, was string) (ProfileFileEdit, error) {
	if err := checkProfileFileName(name); err != nil {
		return ProfileFileEdit{}, err
	}
	path := filepath.Join(s.root, "profile", name)
	if err := editableText([]byte(text)); err != nil {
		return ProfileFileEdit{}, &os.PathError{Op: opWrite, Path: path, Err: err}
	}
	return writing(s, func(tx *Store) (ProfileFileEdit, error) {
		if _, err := realDir(tx.root, nil, "profile"); err != nil && tx.settingsDB == nil {
			if errors.Is(err, os.ErrNotExist) {
				err = ErrProfileFolder
			}
			return ProfileFileEdit{}, &os.PathError{Op: opWrite, Path: filepath.Dir(path), Err: err}
		}
		cur, err := tx.readProfileDoc(name)
		if err != nil {
			return ProfileFileEdit{}, err
		}
		if cur.Revision() != was {
			return ProfileFileEdit{}, &os.PathError{Op: opWrite, Path: path, Err: ErrProfileFileChanged}
		}
		eol := "\n"
		if cur.Exists() {
			if eol, err = lineEndingOf(string(cur.data)); err != nil {
				return ProfileFileEdit{}, &os.PathError{Op: opWrite, Path: path, Err: err}
			}
		}
		data := []byte(inFileEnding(text, eol))
		if cur.Exists() && bytes.Equal(data, cur.data) {
			return ProfileFileEdit{existed: true, wrote: was}, nil
		}
		if tx.settingsDB != nil {
			if err = tx.replaceProfile(name, data, was); err != nil {
				return ProfileFileEdit{}, err
			}
			return ProfileFileEdit{before: cur.data, existed: cur.Exists(), wrote: profileRevision(data), changed: true}, nil
		}
		if err := tx.unlinked(path); err != nil {
			return ProfileFileEdit{}, err
		}
		unchanged := tx.profileFileUnchanged(name, was)
		err = tx.KeepingPrevious(nil).replace(path, data, privateFileMode, func() error { return unchanged("") })
		if err != nil {
			return ProfileFileEdit{}, err
		}
		return ProfileFileEdit{before: cur.data, existed: cur.Exists(), wrote: profileRevision(data), changed: true}, nil
	})
}

// PutProfileFileBack undoes a WriteProfileFile: the file goes back to the exact bytes it
// held, or is removed when the write made it, unless it no longer holds the revision the
// write left (ErrProfileFileChanged). It is one change under the Workspace lock, and the
// copy in .previous/ is not touched.
func (s *Store) PutProfileFileBack(name string, e ProfileFileEdit) error {
	if err := checkProfileFileName(name); err != nil {
		return err
	}
	return s.exclusively(func(tx *Store) error {
		if tx.settingsDB != nil {
			return tx.replaceProfile(name, e.before, e.wrote)
		}
		path := filepath.Join(tx.root, "profile", name)
		if err := tx.unlinked(path); err != nil {
			return err
		}
		unchanged := tx.profileFileUnchanged(name, e.wrote)
		if err := unchanged(""); err != nil {
			return err
		}
		if e.existed {
			return atomicWriteIf(tx.files, path, e.before, privateFileMode, unchanged)
		}
		return tx.fs().Remove(path)
	})
}

// profileFileUnchanged is the precondition of a write to a Profile file: it still holds the
// revision was ("" for no file). It is asked again just before the rename.
func (s *Store) profileFileUnchanged(name, was string) func(string) error {
	return func(string) error {
		now, err := s.readProfileDoc(name)
		if err != nil {
			return err
		}
		if now.Revision() != was {
			return &os.PathError{Op: opWrite, Path: filepath.Join(s.root, "profile", name), Err: ErrProfileFileChanged}
		}
		return nil
	}
}
