package store

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"maps"
	"path/filepath"
	"slices"
)

// What an AI client's edit of an Application replaced is kept so that it can be put back:
// the meta.yml values and Owner Interest, or the text of notes.md. Each is a version in
// document_versions, with its snapshot under .versions/, so a backup carries and checks it.
// notes.md is kept under its own name, and the record under one no Document has, so no
// Document reader lists them.
const recordChangesName = "record.json"

// ApplicationEdit changes an Application record. A part left nil is left alone. It is also
// what an edit replaced, so applying that puts the record back.
type ApplicationEdit struct {
	// Fields are scalar meta.yml keys and their values as meta.yml holds them; "" clears one.
	Fields map[string]string `json:"fields,omitempty"`
	// NextStep replaces next_step; one with no At removes it.
	NextStep *NextStep `json:"next_step,omitempty"`
	// Contacts replaces the whole list; an empty one removes it.
	Contacts *[]Contact `json:"contacts,omitempty"`
	// Interest is the Owner's rating; "" goes back to the prediction.
	Interest *Rating `json:"interest,omitempty"`
}

// ApplicationChange is one kept version: what an edit of the record replaced, or the bytes
// notes.md held.
type ApplicationChange struct {
	Version                 int64
	Actor, Reason, Recorded string
	// Replaced is nil for a change to notes.md, and Notes is nil for one to the record.
	Replaced *ApplicationEdit
	Notes    []byte
	// Name is the file the version is of. Err is why what was kept cannot be read, when it
	// cannot: one damaged version does not hide the others.
	Name string
	Err  error
}

func (e ApplicationEdit) empty() bool {
	return len(e.Fields) == 0 && e.NextStep == nil && e.Contacts == nil && e.Interest == nil
}

// apply changes r by every part of e but Interest, which is not part of the record.
func (e ApplicationEdit) apply(r *applicationColumnsRow) error {
	keys := patchKeys(e.Fields, r.get)
	for _, key := range slices.Sorted(maps.Keys(keys)) {
		if err := r.set(key, keys[key]); err != nil {
			return err
		}
	}
	if e.NextStep != nil {
		r.at, r.what = sql.NullString{}, sql.NullString{}
		if e.NextStep.At != "" {
			r.at = sql.NullString{String: e.NextStep.At, Valid: true}
			r.what = sql.NullString{String: e.NextStep.What, Valid: true}
		}
	}
	if e.Contacts != nil {
		r.contacts = slices.Clone(*e.Contacts)
	}
	return nil
}

// replacedBy is what was holds wherever next differs from it.
func replacedBy(was, next *applicationColumnsRow) ApplicationEdit {
	old := ApplicationEdit{Fields: map[string]string{}}
	for _, key := range append([]string{keyTrack}, applicationColumns...) {
		if was.get(key) != next.get(key) {
			old.Fields[key] = was.get(key)
		}
	}
	// Putting back resume_only alone would let patchKeys move the Cover letter requirement.
	if _, ok := old.Fields["resume_only"]; ok {
		old.Fields[KeyCoverLetterRequirement] = was.get(KeyCoverLetterRequirement)
	}
	if was.at != next.at || was.what != next.what {
		old.NextStep = &NextStep{At: was.at.String, What: was.what.String}
	}
	if !slices.Equal(was.contacts, next.contacts) {
		contacts := append([]Contact{}, was.contacts...)
		old.Contacts = &contacts
	}
	return old
}

// PreviewEdit is what EditApplication would replace, and what with, for the same edit: a
// value the record sets by itself, such as the Cover letter requirement that follows
// resume_only, is in both. It writes nothing.
func (s *Store) PreviewEdit(folder string, edit ApplicationEdit) (before, after ApplicationEdit, err error) {
	was, err := s.applicationRow(folder)
	if err != nil {
		return before, after, err
	}
	next := was.row.editable()
	if err := edit.apply(next); err != nil {
		return before, after, err
	}
	before, after = replacedBy(was.row, next), replacedBy(next, was.row)
	if interest := was.app.OwnerInterest; edit.Interest != nil && *edit.Interest != interest {
		before.Interest, after.Interest = &interest, edit.Interest
	}
	return before, after, nil
}

// EditApplication applies edit to the Application in folder, first keeping what it
// replaces, and refuses when that cannot be kept. reason says what made the change. The
// version returned names what was kept, and is 0 when the edit changes nothing. The Status
// history is no part of an edit.
func (s *Store) EditApplication(folder string, edit ApplicationEdit, reason string) (int64, error) {
	return writing(s, func(s *Store) (int64, error) {
		if err := s.applicationRecord(folder); err != nil {
			return 0, err
		}
		was, err := s.applicationRow(folder)
		if err != nil {
			return 0, err
		}
		next := was.row.editable()
		if err = edit.apply(next); err != nil {
			return 0, err
		}
		old := replacedBy(was.row, next)
		record := !old.empty()
		if interest := was.app.OwnerInterest; edit.Interest != nil && *edit.Interest != interest {
			if !edit.Interest.valid() {
				return 0, ErrInvalidInterest
			}
			old.Interest = &interest
		}
		if old.empty() {
			return 0, nil
		}
		// An edit the record would refuse leaves no version behind.
		if _, err = next.written(folder); err != nil {
			return 0, err
		}
		data, err := json.Marshal(old)
		if err != nil {
			return 0, err
		}
		var version int64
		done := false
		// keep writes, in one transaction with the record, what is kept of it and the new
		// Interest: all of an edit is made or none, and it waits for the disk only once, while
		// other programs wait for the Workspace lock.
		keep := func(tx *sql.Tx) (err error) {
			if version, err = s.keepChange(tx, was.id, recordChangesName, data, reason); err != nil {
				return err
			}
			if old.Interest != nil {
				if err = s.assess(tx, folder, ownerInterestSQL, *edit.Interest, s.relativePath(folder)); err != nil {
					return err
				}
			}
			done = true
			return nil
		}
		if record {
			apply := func(r *applicationColumnsRow, _ Application) error { return edit.apply(r) }
			if _, err = s.editRecord(folder, "", apply, keep); err != nil {
				return 0, err
			}
		}
		if done {
			return version, nil
		}
		// The record is not written: Interest is no column of it.
		tx, err := s.db.Begin()
		if err != nil {
			return 0, err
		}
		defer func() { _ = tx.Rollback() }()
		if err = keep(tx); err != nil {
			return 0, err
		}
		return version, tx.Commit()
	})
}

// EditNotes replaces notes.md with data while it holds the revision was ("" for none),
// first keeping the text it replaces. It returns the version kept, 0 when there was nothing
// to keep, and the revision notes.md holds now, both with an UnfinishedError too.
func (s *Store) EditNotes(folder string, data []byte, was, reason string) (version int64, now string, err error) {
	err = s.exclusively(func(s *Store) error {
		if err := s.applicationRecord(folder); err != nil {
			return err
		}
		before, err := s.ReadNotes(folder)
		if err != nil {
			return err
		}
		if before.Revision() != was {
			return ErrNotesChanged
		}
		if before.has && bytes.Equal(before.data, data) {
			now = was
			return s.alreadySaved(filepath.Join(folder, notesFile), keptInHistory)
		}
		if before.has {
			if version, err = s.keepNotes(folder, before, reason); err != nil {
				return err
			}
		}
		after := Notes{data: data, has: true}
		now = after.Revision()
		return s.writeNotes(folder, after, was, keptInHistory)
	})
	if err != nil && !unfinished(err) {
		return 0, "", err
	}
	return version, now, err
}

// keepChange stores data, what a change to the Application appID replaced, as a version.
func (s *Store) keepChange(db execer, appID int64, name string, data []byte, reason string) (int64, error) {
	d := managedDocument{s: s, appID: appID, name: name}
	return d.record(db, data, s.versionActor(), reason, false)
}

// ApplicationChanges lists what edits of the Application in folder replaced, newest first.
func (s *Store) ApplicationChanges(folder string) ([]ApplicationChange, error) {
	record, err := s.applicationRow(folder)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query("SELECT id,name,actor,reason,recorded FROM document_versions WHERE application_id=? AND name IN (?,?) AND pending=0 ORDER BY id DESC",
		record.id, recordChangesName, notesFile)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var changes []ApplicationChange
	for rows.Next() {
		var c ApplicationChange
		if err = rows.Scan(&c.Version, &c.Name, &c.Actor, &c.Reason, &c.Recorded); err != nil {
			return nil, err
		}
		changes = append(changes, c)
	}
	if err = rows.Err(); err != nil {
		return nil, err
	}
	for i := range changes {
		c := &changes[i]
		d := managedDocument{s: s, appID: record.id, name: c.Name}
		data, err := d.read(c.Version)
		switch {
		case err != nil:
			c.Err = err
		case c.Name == notesFile:
			c.Notes = append([]byte{}, data...)
		default:
			c.Err = json.Unmarshal(data, &c.Replaced)
		}
	}
	return changes, nil
}
