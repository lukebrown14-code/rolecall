package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

const (
	evidenceKind       = "evidence"
	maxEvidenceBytes   = 16000
	maxProvenanceBytes = 1000
	profileDocument    = "document"
)

const historySchema = `
CREATE TABLE profile_records (
 id INTEGER PRIMARY KEY,
 kind TEXT NOT NULL CHECK(kind IN ('evidence','private','document')),
 document TEXT UNIQUE,
 CHECK((kind='document') = (document IS NOT NULL))
) STRICT;
CREATE TABLE profile_versions (
 id INTEGER PRIMARY KEY,
 record INTEGER NOT NULL REFERENCES profile_records(id),
 content TEXT,
 source TEXT NOT NULL CHECK(trim(source)<>''),
 actor TEXT NOT NULL CHECK(actor IN ('Owner','Harness','Import')),
 application TEXT NOT NULL,
 reason TEXT NOT NULL,
 created TEXT NOT NULL DEFAULT (strftime('%Y-%m-%dT%H:%M:%fZ','now'))
) STRICT;
CREATE INDEX profile_versions_by_record ON profile_versions(record,id);
`

type ProfileVersion struct {
	ID, Record                                                        int64
	Kind, Document, Text, Source, Actor, Application, Reason, Created string
	Removed                                                           bool
}

func (s *Store) addRecord(v ProfileVersion) (int64, error) {
	if err := s.validateFact(v); err != nil {
		return 0, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	id, err := insertProfileRecord(tx, v)
	if err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

func insertProfileRecord(tx *sql.Tx, v ProfileVersion) (int64, error) {
	res, err := tx.Exec("INSERT INTO profile_records(kind) VALUES(?)", v.Kind)
	if err != nil {
		return 0, err
	}
	v.Record, err = res.LastInsertId()
	if err != nil {
		return 0, err
	}
	if err = appendVersion(tx, v); err != nil {
		return 0, err
	}
	return v.Record, nil
}

func appendVersion(tx *sql.Tx, v ProfileVersion) error {
	_, err := tx.Exec("INSERT INTO profile_versions(record,content,source,actor,application,reason) VALUES(?,?,?,?,?,?)", v.Record, sql.NullString{String: v.Text, Valid: !v.Removed}, v.Source, v.Actor, v.Application, v.Reason)
	return err
}

const versionSelect = `SELECT v.id,r.id,r.kind,coalesce(r.document,''),coalesce(v.content,''),v.content IS NULL,v.source,v.actor,v.application,v.reason,v.created
 FROM profile_records r JOIN profile_versions v ON r.id=v.record `

func (s *Store) ProfileHistory(kind string) ([]ProfileVersion, error) {
	if !s.Imported() {
		return nil, errInvalidFact
	}
	filter := "r.kind=?"
	switch kind {
	case "answers":
		filter = "r.kind='document' AND r.document=?"
		kind = formAnswersFile
	case profileDocument:
		filter += " AND r.document<>'" + formAnswersFile + "'"
	}
	return s.profileVersions(filter, kind)
}

func (s *Store) CurrentEvidence() ([]ProfileVersion, error) {
	if !s.Imported() {
		return nil, errInvalidFact
	}
	return s.profileVersions("r.kind=? AND v.content IS NOT NULL AND v.id=(SELECT max(id) FROM profile_versions WHERE record=r.id)", "evidence")
}

func (s *Store) profileVersions(filter, kind string) ([]ProfileVersion, error) {
	rows, err := s.db.Query(versionSelect+"WHERE "+filter+" ORDER BY r.id DESC,v.id DESC", kind)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []ProfileVersion
	for rows.Next() {
		var v ProfileVersion
		if err := rows.Scan(&v.ID, &v.Record, &v.Kind, &v.Document, &v.Text, &v.Removed, &v.Source, &v.Actor, &v.Application, &v.Reason, &v.Created); err != nil {
			return nil, err
		}
		out = append(out, v)
	}
	return out, rows.Err()
}

// Only the current fact text enters the locked Profile used by Documents.
func (s *Store) DocumentEvidence() (string, error) {
	if !s.Imported() {
		return "", nil
	}
	var facts string
	err := s.db.QueryRow(`SELECT coalesce(group_concat(content,char(10) ORDER BY record),'') FROM profile_versions
 WHERE id IN (SELECT max(v.id) FROM profile_versions v JOIN profile_records r ON r.id=v.record WHERE r.kind='evidence' GROUP BY record)`).Scan(&facts)
	return facts, err
}

var errInvalidFact = errors.New("invalid Profile record")

func (s *Store) validateFact(v ProfileVersion) error {
	if !s.Imported() || (v.Kind != evidenceKind && v.Kind != "private") || strings.TrimSpace(v.Text) == "" || strings.TrimSpace(v.Source) == "" || len(v.Text) > maxEvidenceBytes || len(v.Source) > maxProvenanceBytes || len(v.Reason) > maxProvenanceBytes || strings.ContainsRune(v.Text+v.Source+v.Reason, 0) {
		return errInvalidFact
	}
	if v.Application != "" {
		if _, err := s.ResolveApplicationID(v.Application); err != nil {
			return errInvalidFact
		}
	}
	return nil
}

type ProfileChange struct {
	Action, Kind, Text, Source, Application, Reason string
	Was, Restore                                    int64
}

// ChangeProfileRecord adds, edits, removes or restores one Profile record: the Owner's
// editor, and an AI client's through AsHarness, whose versions name the Harness. A version
// identifies exactly one record. Even a forged restore must stay within that record and its
// privacy class.
func (s *Store) ChangeProfileRecord(c ProfileChange) error {
	return s.exclusively(func(locked *Store) error { return locked.changeRecord(c) })
}

func (s *Store) changeRecord(c ProfileChange) error {
	if !s.Imported() {
		return errInvalidFact
	}
	v := ProfileVersion{Kind: c.Kind, Actor: s.versionActor(), Text: c.Text, Source: c.Source, Application: c.Application, Reason: c.Reason}
	if c.Action == "add" {
		_, err := s.addRecord(v)
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var current ProfileVersion
	kind, answers := c.Kind, c.Kind == "answers"
	if answers {
		kind = profileDocument
	}
	err = tx.QueryRow(`SELECT r.id,r.kind,coalesce(r.document,''),v.content IS NULL,v.source,v.application
 FROM profile_records r JOIN profile_versions v ON r.id=v.record
 WHERE v.id=? AND r.kind=? AND v.id=(SELECT max(id) FROM profile_versions WHERE record=r.id)`, c.Was, kind).
		Scan(&current.Record, &current.Kind, &current.Document, &current.Removed, &current.Source, &current.Application)
	if err != nil || (current.Document == formAnswersFile) != answers {
		return ErrProfileChanged
	}
	v.Record = current.Record
	switch c.Action {
	case "edit":
		if current.Removed {
			return ErrProfileChanged
		}
		if err = s.validateFact(v); err != nil {
			return err
		}
	case "remove":
		if current.Removed || current.Kind == profileDocument {
			return errInvalidFact
		}
		v.Source, v.Application, v.Removed, v.Reason = current.Source, current.Application, true, "Removed"
	case "restore":
		var previous sql.NullString
		err = tx.QueryRow("SELECT content,source,application FROM profile_versions WHERE record=? AND id=? AND id<?", current.Record, c.Restore, c.Was).Scan(&previous, &v.Source, &v.Application)
		if err != nil || (!previous.Valid && !answers) {
			return ErrProfileChanged
		}
		v.Text, v.Removed = previous.String, !previous.Valid
		if answers {
			doc, err := sqlProfile(tx, formAnswersFile)
			if err != nil {
				return err
			}
			if reintroducesOnForm(string(doc.data), v.Text) {
				return ErrFormRestoreOnForm
			}
		}
		if current.Kind == profileDocument {
			var data []byte
			if previous.Valid {
				if current.Document == masterProfileName {
					doc, readErr := sqlProfile(tx, current.Document)
					if readErr != nil {
						return readErr
					}
					v.Text = carryExperienceKeeps(string(doc.Bytes()), v.Text)
				}
				data = []byte(v.Text)
			}
			if err = writeDocumentSections(tx, current.Document, data); err != nil {
				return err
			}
		}
		v.Reason = fmt.Sprintf("Restored version %d", c.Restore)
	default:
		return errInvalidFact
	}
	if err = appendVersion(tx, v); err != nil {
		return err
	}
	return tx.Commit()
}
