package store

import (
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"
)

// Patch re-reads and validates metadata before changing scalar keys.
func (s *Store) Patch(folder string, keys map[string]string) error {
	for k := range keys {
		if !keyPattern.MatchString(k) || k == keyStatusLog || k == keyContacts || k == keyNextStep {
			return fmt.Errorf("invalid scalar key %q", k)
		}
	}
	return s.update(folder, changeFields(func(Application) fieldChange {
		return fieldChange{set: keys}
	}))
}

// Legacy clients still write resume_only. Keep an explicit Cover letter
// choice in sync, without changing the caller's map or a newer explicit patch.
// Read the stored field because resume_only:false also implies "requested"
// when the record has no explicit requirement.
func patchKeys(keys map[string]string, get func(string) string) map[string]string {
	if _, explicit := keys[KeyCoverLetterRequirement]; explicit || keys["resume_only"] == "" {
		return keys
	}
	current := get(KeyCoverLetterRequirement)
	if current == "" {
		return keys
	}
	var requirement string
	switch keys["resume_only"] {
	case "true":
		requirement = LetterOmitted
	case "false":
		if current == LetterOmitted || current == LetterUnclear {
			requirement = LetterRequested
		}
	}
	if requirement == "" {
		return keys
	}
	updated := maps.Clone(keys)
	updated[KeyCoverLetterRequirement] = requirement
	return updated
}

// ErrConflict reports that another writer changed the Application record between the read
// and the write, so the write gave up rather than overwrite it.
var ErrConflict = errors.New("the Application changed during the write; try again")

// update applies edit to the Application record in folder.
func (s *Store) update(folder string, edit recordEdit) error {
	_, err := s.updateReport(folder, edit)
	return err
}

// updateReport is update, also reporting whether it wrote.
func (s *Store) updateReport(folder string, edit recordEdit) (bool, error) {
	return writing(s, func(s *Store) (bool, error) {
		if err := s.applicationRecord(folder); err != nil {
			return false, err
		}
		return s.editRecord(folder, "", edit)
	})
}

// AppendStatus appends a change at the supplied time, normalized to UTC, and reports
// whether it wrote: an Application already at status is left alone. Moving an
// Application a Search rule dismissed out of Dismissed overrules the rule in the same
// write: filter_overruled is set and filter_reason and filter_note are removed.
func (s *Store) AppendStatus(folder, status string, at time.Time) (bool, error) {
	if !validStatus(status) {
		return false, fmt.Errorf("invalid Status %q", status)
	}
	return s.updateReport(folder, statusChange(status, at))
}

// statusChange is the edit AppendStatus makes.
func statusChange(status string, at time.Time) recordEdit { return correction(status, "", at) }

// datedStatus is statusChange with the day on as the entry's date, or at for "".
func datedStatus(status, on string, at time.Time) recordEdit {
	return changeStatus(fieldChange{status: status, on: on, at: at})
}

// correction is statusChange that also marks the entry as putting right corrects, which must be
// the Status it leaves.
func correction(status, corrects string, at time.Time) recordEdit {
	return changeStatus(fieldChange{status: status, corrects: corrects, at: at})
}

// changeStatus is the change to a new Status, with what always goes along with one.
func changeStatus(to fieldChange) recordEdit {
	return changeFields(func(was Application) fieldChange {
		if was.Status == to.status {
			return fieldChange{}
		}
		to.overrule = was.Status == StatusDismissed && was.FilterReason != ""
		to.clearClose = !ClosedStatus(to.status)
		return to
	})
}

// SetFilter puts back the Search rule that dismissed an Application, as an undo of its
// restore does: filter_reason and filter_note are written and filter_overruled removed.
// An empty reason does nothing.
func (s *Store) SetFilter(folder, reason, note string) error {
	return s.exclusively(func(s *Store) error {
		if reason == "" {
			return nil
		}
		if !slices.Contains(FilterReasons, reason) {
			return fmt.Errorf("invalid filter_reason %q", reason)
		}
		err := s.update(folder, clearKey(keyFilterOverruled))
		if err != nil {
			return err
		}
		keys := map[string]string{keyFilterReason: reason}
		if note != "" {
			keys[keyFilterNote] = note
		}
		return s.Patch(folder, keys)
	})
}
