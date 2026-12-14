package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// ReadDocument reads one file of an Application folder for the screen: its text passes
// through DocumentText, so no control or escape sequence in it reaches the terminal. It
// is never the source of a write. A missing file returns an error satisfying
// os.IsNotExist.
func (s *Store) ReadDocument(folder, name string) ([]byte, error) {
	if err := s.application(folder); err != nil {
		return nil, err
	}
	b, err := os.ReadFile(filepath.Join(folder, name))
	if err != nil {
		return nil, err
	}
	return []byte(DocumentText(string(b))), nil
}

// WriteDocument replaces one file of an Application folder.
func (s *Store) WriteDocument(folder, name string, data []byte) error {
	if err := s.applicationRecord(folder); err != nil {
		return err
	}
	path := filepath.Join(folder, name)
	return s.writePreservingMode(path, data, privateFileMode)
}

// ReplaceJD replaces jd.md and says in jd_completeness what the new text holds. The two
// files cannot be written as one, so jd_completeness is unset while they differ: whatever
// fails, it describes the text beside it or says nothing. A failure puts back what was there.
func (s *Store) ReplaceJD(folder, jd, completeness string) error {
	if !slices.Contains(JDCompleteness, completeness) {
		return fmt.Errorf("invalid %s", keyJDCompleteness)
	}
	a, err := s.readApplicationFile(folder)
	if err != nil {
		return err
	}
	path := filepath.Join(folder, jdFile)
	before, err := readRegular(path)
	missing := errors.Is(err, os.ErrNotExist)
	if err != nil && !missing {
		return err
	}
	mark := func(value string) error {
		return s.Patch(folder, map[string]string{keyJDCompleteness: value})
	}
	was := a.JDCompleteness
	if was != "" && was != completeness {
		if err := mark(""); err != nil {
			return err
		}
	}
	if err := s.WriteDocument(folder, jdFile, jdBytes(jd)); err != nil {
		if was == "" || was == completeness {
			return err // meta.yml was not touched
		}
		return errors.Join(err, mark(was))
	}
	if was == completeness {
		return nil
	}
	err = mark(completeness)
	if err == nil {
		return nil
	}
	restored := error(nil)
	if missing {
		restored = s.fs().Remove(path)
	} else {
		restored = s.WriteDocument(folder, jdFile, before)
	}
	if restored == nil && was != "" {
		restored = mark(was)
	}
	return errors.Join(err, restored)
}

// jdBytes is an ad's text as jd.md holds it: trimmed, with one newline at the end.
func jdBytes(jd string) []byte {
	if jd = strings.TrimSpace(jd); jd == "" {
		return nil
	}
	return []byte(jd + "\n")
}
