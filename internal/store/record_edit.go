package store

import (
	"cmp"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"
)

// recordEdit changes r, a record, in place. was is the record as it read before the edit,
// for an edit that depends on it.
type recordEdit func(r *applicationColumnsRow, was Application) error

// column is where key's value sits in applicationColumns, or -1.
func column(key string) int { return slices.Index(applicationColumns, key) }

// get is key's value as meta.yml text, or "" when the column is NULL.
func (r *applicationColumnsRow) get(key string) string {
	if key == keyTrack {
		return r.track
	}
	i := column(key)
	if i < 0 || r.values[i] == nil {
		return ""
	}
	return columnText(key, r.values[i])
}

// set gives key the value v as meta.yml text would hold it; "" clears it. A key with no
// column is refused. The value is checked with the whole record, as a read checks it.
func (r *applicationColumnsRow) set(key, v string) error {
	switch key {
	case keyTrack:
		r.track = v
		return nil
	case formSchemaKey:
		// Every record is schema 1; a client that says so changes nothing.
		var a Application
		return a.readField(key, v)
	}
	i := column(key)
	if i < 0 {
		return errors.New("unsupported Application field")
	}
	if v != "" && r.values[i] != nil && columnText(key, r.values[i]) == v {
		return nil // as it is, in whatever type the column holds it
	}
	switch {
	case v == "":
		r.values[i] = nil
	case applicationFlag(key):
		if v != "true" && v != "false" {
			return fmt.Errorf("invalid %s", key)
		}
		r.values[i] = map[bool]int64{false: 0, true: 1}[v == "true"]
	default:
		r.values[i] = v
	}
	return nil
}

// replaceWith makes r the record next holds, keeping each column next does not change in
// the type r stores it in.
func (r *applicationColumnsRow) replaceWith(next *applicationColumnsRow) error {
	for _, key := range append([]string{keyTrack}, applicationColumns...) {
		if err := r.set(key, next.get(key)); err != nil {
			return err
		}
	}
	r.at, r.what, r.contacts, r.history = next.at, next.what, next.contacts, next.history
	return nil
}

// appendStatus adds an entry to the end of the Status history, at in UTC. corrects is the Status
// it takes back as recorded by mistake, or "". on is the day to record in place of at, or "".
func (r *applicationColumnsRow) appendStatus(status, corrects, on string, at time.Time) {
	r.history = append(r.history, StatusEntry{Status: status, At: cmp.Or(on, at.UTC().Format(time.RFC3339)), Corrects: corrects})
}

// editable is a copy of r that an edit can change without changing r.
func (r *applicationColumnsRow) editable() *applicationColumnsRow {
	c := *r
	c.values = slices.Clone(r.values)
	c.contacts = slices.Clone(r.contacts)
	c.history = slices.Clone(r.history)
	return &c
}

// sameRecord reports that an edit left r's record as it was.
func (r *applicationColumnsRow) sameRecord(o *applicationColumnsRow) bool {
	return r.track == o.track && r.at == o.at && r.what == o.what && reflect.DeepEqual(r.values, o.values) &&
		slices.Equal(r.contacts, o.contacts) && slices.Equal(r.history, o.history)
}

// written checks an edited record by the rules a read applies, and the rules only a
// write applies, and returns the Application it reads as.
func (r *applicationColumnsRow) written(folder string) (Application, error) {
	a, err := r.typed(folder)
	if err == nil && r.get(keyFollowedUp) != "" && a.FollowedUp == "" {
		// A read takes a bad followed_up as unset; a write does not store one.
		err = errors.New("invalid followed_up date")
	}
	if err != nil {
		return a, &ParseError{Path: folder, Reason: err}
	}
	return a, nil
}

// rowFromText is the record meta.yml text describes, and what the text reads as. Only the
// import and the Owner's raw edit view start from the text form.
func rowFromText(folder string, text []byte) (*applicationColumnsRow, Application, error) {
	a := readApplication(folder, text)
	if a.Malformed != nil {
		return nil, a, a.Malformed
	}
	args, err := applicationValues(a, strings.Split(string(text), "\n"))
	if err != nil {
		return nil, a, err
	}
	r := &applicationColumnsRow{values: make([]any, len(applicationColumns)), track: a.Track,
		contacts: a.Contacts, history: a.StatusLog}
	for i := range r.values {
		switch v := args[i].(type) {
		case bool:
			r.values[i] = map[bool]int64{false: 0, true: 1}[v]
		case string:
			r.values[i] = v
		}
	}
	if a.NextStep != nil {
		r.at = sql.NullString{String: a.NextStep.At, Valid: true}
		r.what = sql.NullString{String: a.NextStep.What, Valid: true}
	}
	return r, a, nil
}

// editRecord applies edit to folder's SQLite record and writes it, reporting whether it
// changed anything. The edited record must pass every check a read makes, keep the Status
// history it had and add to its end, and leave the Status alone while a browser submission
// is open unless attempt is that submission's. A record another writer changed since it
// was read is ErrConflict.
// with is run in the same transaction, so what it writes stays only if the edit does.
func (s *Store) editRecord(folder, attempt string, edit recordEdit, with ...func(*sql.Tx) error) (bool, error) {
	was, err := s.applicationRow(folder)
	if err != nil {
		return false, err
	}
	row := was.row.editable()
	if err = edit(row, was.app); err != nil || row.sameRecord(was.row) {
		return false, err
	}
	a, err := row.written(folder)
	if err != nil {
		return false, err
	}
	if a.Status != was.app.Status && was.app.SubmissionState != "" && attempt == "" {
		return false, ErrSubmission
	}
	if len(a.StatusLog) < len(was.app.StatusLog) || !slices.Equal(a.StatusLog[:len(was.app.StatusLog)], was.app.StatusLog) {
		return false, errors.New("cannot rewrite Status history")
	}
	at, what := a.NextStep.columns()
	args := append(slices.Clone(row.values), at, what, a.Track, was.id, was.revision)
	tx, err := s.db.Begin()
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.Exec("UPDATE applications SET "+strings.Join(applicationColumns, "=?,")+"=?,next_at=?,next_what=?,track_id=(SELECT id FROM tracks WHERE name=?),revision=revision+1 WHERE id=? AND revision=?", args...)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if n != 1 {
		return false, ErrConflict
	}
	if err = saveChildren(tx, was.id, a, len(was.app.StatusLog)); err != nil {
		return false, err
	}
	if attempt != "" && a.Status == StatusApplied && was.app.Status != StatusApplied {
		if err = s.recordSubmitted(tx, folder, attempt, was.id); err != nil {
			return false, err
		}
	}
	// Last, as it may change the revision that the update above matched.
	for _, also := range with {
		if err = also(tx); err != nil {
			return false, err
		}
	}
	err = tx.Commit()
	return err == nil, err
}

// recordSubmitted closes the browser submission attempt and indexes sent/ unless it already is,
// for an Application that the attempt has just made Applied.
func (s *Store) recordSubmitted(tx *sql.Tx, folder, attempt string, id int64) error {
	res, err := tx.Exec("DELETE FROM browser_submissions WHERE application_id=? AND attempt=? AND manifest IS NOT NULL", id, attempt)
	if err != nil {
		return err
	}
	if n, err := res.RowsAffected(); err != nil || n != 1 {
		return ErrSubmission
	}
	var indexed bool
	prefix := s.relativePath(filepath.Join(folder, sentDir)) + "/"
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM application_sent_files WHERE application_id=? AND instr(path,?)=1)", id, prefix).Scan(&indexed); err != nil {
		return err
	}
	if indexed {
		return nil
	}
	return s.indexSentFiles(tx, folder, id, true)
}

// fieldChange describes a decision made against the latest record. An empty change leaves
// the record alone.
type fieldChange struct {
	set                  map[string]string
	overrule, clearClose bool
	status, corrects, on string
	at                   time.Time
}

// changeFields applies the decision to a record, which is then checked whole.
func changeFields(decide func(Application) fieldChange) recordEdit {
	return func(r *applicationColumnsRow, was Application) error {
		change := decide(was)
		keys := patchKeys(change.set, r.get)
		for _, key := range slices.Sorted(maps.Keys(keys)) {
			if err := r.set(key, keys[key]); err != nil {
				return err
			}
		}
		if change.overrule {
			r.values[column(keyFilterReason)], r.values[column(keyFilterNote)] = nil, nil
			r.values[column(keyFilterOverruled)] = int64(1)
		}
		if change.clearClose {
			r.values[column(keyCloseReason)] = nil
		}
		if change.status != "" {
			r.appendStatus(change.status, change.corrects, change.on, change.at)
		}
		return nil
	}
}
