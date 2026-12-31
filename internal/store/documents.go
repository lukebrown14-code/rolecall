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
	b, err := orAfterTrade(filepath.Join(folder, name), os.ReadFile)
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
		d, err := s.document(folder, name)
		if err != nil {
			return err
		}
		// A retry after recovery may already have published this edit.
		if d.before != nil && slices.Equal(d.before, data) {
			return s.alreadySaved(path, keptInHistory)
		}
		return d.publish(data, s.versionActor(), "Edited", mode)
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
		if !slices.Contains(Fits, fit) {
			return fmt.Errorf("invalid %s", keyFit)
		}
		a, err := s.readApplicationFile(folder)
		if err != nil {
			return err
		}
		return s.replaceDescribed(folder, fitFile, reasoning, keyFit, a.Fit, fit)
	})
}

// replaceDescribed replaces a file of an Application folder and sets the record's key that
// describes it, from was to value. The file and the record cannot be written as one, so the key is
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
	both := error(nil)
	if err := s.WriteDocument(folder, file, data); keptBoth(err) {
		both = err // the text is in place, so the record follows
	} else if err != nil {
		made := Made(err)
		if left, ok := errors.AsType[*UnfinishedError](err); ok && made && was != value {
			left.Next, left.Saved = saveAgain(key), true // the new text is there, and the record says nothing of it
		}
		if was == "" || was == value || made {
			return err
		}
		return errors.Join(err, mark(was))
	}
	if was == value {
		return both
	}
	err = mark(value)
	if err == nil {
		return both
	}
	// Put back as it was, with no copy made of the text that did not go in.
	plain := *s
	plain.keepsPrevious = false
	s, restored := &plain, error(nil)
	if missing {
		restored = s.takeAway(path, keptInHistory, holding(data), nil)
	} else {
		restored = s.WriteDocument(folder, file, before)
	}
	switch {
	case keptBoth(restored):
		if was != "" {
			err = errors.Join(err, mark(was))
		}
		return withOther(&UnfinishedError{InUse: file, Kept: keptInHistory, Cause: err, Next: "The change was not made. Make it again"}, restored)
	case Made(restored):
		// It is back, but the disk did not confirm it. The record stays as it is.
		return errors.Join(err, &os.PathError{Op: opWrite, Path: path, Err: ErrNotDurable})
	case restored != nil:
		left := &UnfinishedError{InUse: file, Kept: keptInHistory, Next: saveAgain(key), Saved: true, Cause: errors.Join(err, restored)}
		if missing {
			left.Kept = ""
		}
		if stuck, ok := errors.AsType[*UnfinishedError](restored); ok && stuck.Detail != "" {
			// Neither text has the name.
			left.InUse, left.Saved, left.Detail, left.Next = "", false, stuck.Detail, stuck.Next+". "+left.Next
			if left.Kept != "" {
				left.Detail += ". A copy of the older one is in " + left.Kept
			}
		}
		return withOther(left, both)
	case was != "":
		restored = mark(was)
	}
	return errors.Join(err, restored)
}

// saveAgain is what is left to do when a file was saved and its key was not.
func saveAgain(key string) string { return "Its " + key + " was not recorded. Save it again" }

// jdBytes is an ad's text as jd.md holds it: trimmed, with one newline at the end.
func jdBytes(jd string) []byte {
	if jd = strings.TrimSpace(jd); jd == "" {
		return nil
	}
	return []byte(jd + "\n")
}
