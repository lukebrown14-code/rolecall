package store

import (
	"bytes"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// Patch re-reads and validates metadata before changing scalar keys.
func (s *Store) Patch(folder string, keys map[string]string) error {
	for k := range keys {
		if !keyPattern.MatchString(k) || k == keyStatusLog || k == keyContacts || k == keyNextStep {
			return fmt.Errorf("invalid scalar key %q", k)
		}
	}
	return s.update(folder, recordEdit{lines: func(lines []string) ([]string, error) {
		for _, k := range slices.Sorted(maps.Keys(keys)) {
			lines = setScalar(lines, k, keys[k])
		}
		// Legacy clients still write resume_only. If a newer choice is already
		// stored, update it in the same transaction.
		legacy, explicit := keys["resume_only"], keys[KeyCoverLetterRequirement]
		if explicit == "" && (legacy == "true" || legacy == "false") {
			for _, line := range lines {
				raw, ok := strings.CutPrefix(line, KeyCoverLetterRequirement+":")
				if !ok {
					continue
				}
				current, _ := scalar(raw)
				switch {
				case legacy == "true":
					lines = setScalar(lines, KeyCoverLetterRequirement, LetterOmitted)
				case current == LetterOmitted || current == LetterUnclear:
					lines = setScalar(lines, KeyCoverLetterRequirement, LetterRequested)
				}
				break
			}
		}
		return lines, nil
	}, typed: func(r *applicationColumnsRow, was Application) error {
		if err := setKeys(keys)(r, was); err != nil {
			return err
		}
		// As above: a legacy resume_only moves a stored Cover letter choice with it.
		legacy, explicit := keys["resume_only"], keys[KeyCoverLetterRequirement]
		current := r.get(KeyCoverLetterRequirement)
		if explicit != "" || (legacy != "true" && legacy != "false") || current == "" {
			return nil
		}
		switch {
		case legacy == "true":
			return r.set(KeyCoverLetterRequirement, LetterOmitted)
		case current == LetterOmitted || current == LetterUnclear:
			return r.set(KeyCoverLetterRequirement, LetterRequested)
		}
		return nil
	}})
}

// setScalar sets one scalar key in meta.yml's lines, keeping the exact whitespace and
// inline comment after the old scalar; a missing key goes just before status_log.
func setScalar(lines []string, k, v string) []string {
	value := quoteScalar(v)
	for i, line := range lines {
		if strings.HasPrefix(line, k+":") {
			_, suffix, _ := scalarToken(line[len(k)+1:])
			lines[i] = k + ": " + value + suffix
			return lines
		}
	}
	i := slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, "status_log:") })
	if i < 0 {
		i = len(lines)
	}
	return slices.Insert(lines, i, k+": "+value)
}

// ErrConflict reports that the Application record kept changing under a write, so the
// write gave up rather than overwrite another writer's change.
var ErrConflict = errors.New("the Application changed during the write; try again")

// updateAttempts bounds how often update re-applies its change to fresh bytes.
const updateAttempts = 3

// update applies change to meta.yml and publishes it only if the file still holds the
// bytes change was applied to. When another writer got in first, change is re-applied
// to the fresh bytes; after updateAttempts it returns ErrConflict.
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
		if s.applications != nil {
			return s.editRecord(folder, "", edit.typed)
		}
		return s.rewriteMeta(folder, edit.lines)
	})
}

// rewriteMeta changes a legacy folder's meta.yml with the Workspace lock held. Its look at
// the bytes just before the rename is for writers that do not take the lock: the Owner's
// Editor and the Plugin's scripts.
func (s *Store) rewriteMeta(folder string, change func([]string) ([]string, error)) (bool, error) {
	path := filepath.Join(folder, "meta.yml")
	for range updateAttempts {
		b, err := os.ReadFile(path)
		if err != nil {
			return false, err
		}
		if a := readApplication(folder, b); a.Malformed != nil {
			return false, a.Malformed
		}
		lines, err := change(strings.Split(strings.TrimSuffix(string(b), "\n"), "\n"))
		if err != nil {
			return false, err
		}
		out := []byte(strings.Join(lines, "\n") + "\n")
		if a := readApplication(folder, out); a.Malformed != nil {
			return false, a.Malformed
		}
		if bytes.Equal(out, b) {
			return false, nil
		}
		info, err := os.Stat(path)
		if err != nil {
			return false, err
		}
		err = atomicWriteIf(s.files, path, out, info.Mode().Perm(), func(string) error {
			now, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			if !bytes.Equal(now, b) {
				return errChanged
			}
			return nil
		})
		if errors.Is(err, errChanged) {
			continue
		}
		return err == nil, err
	}
	return false, ErrConflict
}

// errChanged is update's signal that meta.yml moved on before the rename.
var errChanged = errors.New("meta.yml changed")

// statusLogSpan is where status_log: sits in lines and the index just past its entries
// (indented, blank or comment lines), or -1, -1 when there is none.
func statusLogSpan(lines []string) (start, end int) {
	start = slices.IndexFunc(lines, func(l string) bool { return strings.HasPrefix(l, "status_log:") })
	if start < 0 {
		return -1, -1
	}
	end = start + 1
	for end < len(lines) && (strings.HasPrefix(lines[end], "  ") || strings.TrimSpace(lines[end]) == "" || strings.HasPrefix(lines[end], "#")) {
		end++
	}
	return start, end
}

// AppendStatus appends a change at the supplied time, normalized to UTC, and reports
// whether it wrote: an Application already at status is left alone. Moving an
// Application a Search rule dismissed out of Dismissed overrules the rule in the same
// write: filter_overruled is set and filter_reason and filter_note are removed.
func (s *Store) AppendStatus(folder, status string, at time.Time) (bool, error) {
	if !validStatus(status) {
		return false, fmt.Errorf("invalid Status %q", status)
	}
	return s.updateReport(folder, recordEdit{lines: func(lines []string) ([]string, error) {
		a := readApplication(folder, []byte(strings.Join(lines, "\n")+"\n"))
		if a.Status == status {
			return lines, nil
		}
		if a.Status == StatusDismissed && a.FilterReason != "" {
			// Restoring a Lead a Search rule dismissed overrules the rule: it never
			// dismisses this Application again.
			lines = overruleFilter(lines)
		}
		if !closedWithReason(status) {
			// A close_reason belongs to a closed Application: it goes when it reopens
			// (and so when the move to it is undone).
			lines = slices.DeleteFunc(lines, func(l string) bool { return strings.HasPrefix(l, keyCloseReason+":") })
		}
		return appendEntry(lines, status, at), nil
	}, typed: func(r *applicationColumnsRow, was Application) error {
		if was.Status == status {
			return nil
		}
		if was.Status == StatusDismissed && was.FilterReason != "" {
			r.values[column(keyFilterReason)], r.values[column(keyFilterNote)] = nil, nil
			r.values[column(keyFilterOverruled)] = int64(1)
		}
		if !closedWithReason(status) {
			r.values[column(keyCloseReason)] = nil
		}
		r.appendStatus(status, at)
		return nil
	}})
}

// appendEntry adds a status_log entry at the end of the log, its time normalised to UTC.
func appendEntry(lines []string, status string, at time.Time) []string {
	index, end := statusLogSpan(lines)
	if index < 0 {
		lines = append(lines, "status_log:")
		index, end = len(lines)-1, len(lines)
	}
	lines[index] = "status_log:"
	entry := "  - {status: " + status + ", at: " + at.UTC().Format(time.RFC3339) + "}"
	return slices.Insert(lines, end, entry)
}

// overruleFilter drops filter_reason and filter_note and sets filter_overruled: true,
// where filter_reason was.
func overruleFilter(lines []string) []string {
	out := make([]string, 0, len(lines))
	for _, l := range lines {
		switch {
		case strings.HasPrefix(l, keyFilterReason+":"):
			out = append(out, keyFilterOverruled+": true")
		case strings.HasPrefix(l, keyFilterNote+":"), strings.HasPrefix(l, keyFilterOverruled+":"):
		default:
			out = append(out, l)
		}
	}
	return out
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
		err := s.update(folder, recordEdit{lines: func(lines []string) ([]string, error) {
			return slices.DeleteFunc(lines, func(l string) bool { return strings.HasPrefix(l, keyFilterOverruled+":") }), nil
		}, typed: func(r *applicationColumnsRow, _ Application) error {
			return r.set(keyFilterOverruled, "")
		}})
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
