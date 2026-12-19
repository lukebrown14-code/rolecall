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
	if attachmentDocument(name) != "" {
		return ErrNoSlot
	}
	return s.exclusively(func(s *Store) error {
		if err := s.applicationRecord(folder); err != nil {
			return err
		}
		path := filepath.Join(folder, name)
		mode, err := preserveMode(path, privateFileMode)
		if err != nil {
			return err
		}
		if s.HasDocumentHistory() {
			d, err := s.document(folder, name)
			if err != nil {
				return err
			}
			// A retry after recovery may already have published this edit.
			if d.before != nil && slices.Equal(d.before, data) {
				return nil
			}
			actor := "Owner"
			if s.keepsPrevious {
				actor = "Harness"
			}
			return d.publish(data, actor, "Edited", mode)
		}
		return s.replace(path, data, mode, nil)
	})
}

// ReplaceJD replaces jd.md and says in jd_completeness what the new text holds.
func (s *Store) ReplaceJD(folder, jd, completeness string) error {
	return s.exclusively(func(s *Store) error {
		if !slices.Contains(JDCompleteness, completeness) {
			return fmt.Errorf("invalid %s", keyJDCompleteness)
		}
		a, err := s.readApplicationFile(folder)
		if err != nil {
			return err
		}
		return s.replaceDescribed(folder, jdFile, jdBytes(jd), keyJDCompleteness, a.JDCompleteness, completeness)
	})
}

// ReplaceFit replaces fit.md, the reasoning, and records in fit the verdict it gives.
func (s *Store) ReplaceFit(folder string, reasoning []byte, fit string) error {
	return s.exclusively(func(s *Store) error {
		if !slices.Contains([]string{FitStrong, FitGood, FitMarginal, FitPoor}, fit) {
			return fmt.Errorf("invalid %s", keyFit)
		}
		a, err := s.readApplicationFile(folder)
		if err != nil {
			return err
		}
		return s.replaceDescribed(folder, fitFile, reasoning, keyFit, a.Fit, fit)
	})
}

// replaceDescribed replaces a file of an Application folder and sets the meta.yml key that
// describes it, from was to value. The two files cannot be written as one, so the key is
// unset while they differ: whatever fails, a crash between the writes included, it describes
// the text beside it or says nothing. A failure puts back what was there.
func (s *Store) replaceDescribed(folder, file string, data []byte, key, was, value string) error {
	path := filepath.Join(folder, file)
	before, err := readRegular(path)
	missing := errors.Is(err, os.ErrNotExist)
	if err != nil && !missing {
		return err
	}
	mark := func(value string) error {
		return s.Patch(folder, map[string]string{key: value})
	}
	if was != "" && was != value {
		if err := mark(""); err != nil {
			return err
		}
	}
	if err := s.WriteDocument(folder, file, data); err != nil {
		if was == "" || was == value {
			return err // meta.yml was not touched
		}
		return errors.Join(err, mark(was))
	}
	if was == value {
		return nil
	}
	err = mark(value)
	if err == nil {
		return nil
	}
	// Put back as it was, with no copy made of the text that did not go in.
	plain := *s
	plain.keepsPrevious = false
	s, restored := &plain, error(nil)
	if missing {
		restored = s.fs().Remove(path)
	} else {
		restored = s.WriteDocument(folder, file, before)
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
