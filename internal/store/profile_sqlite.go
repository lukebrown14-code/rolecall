package store

import (
	"bytes"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const profileSchema = `
CREATE TABLE profile_sections (
 document TEXT NOT NULL,
 position INTEGER NOT NULL CHECK(position>=0),
 heading TEXT NOT NULL,
 content TEXT NOT NULL,
 PRIMARY KEY(document,position)
) STRICT;`

func importProfile(tx *sql.Tx, s *Store) error {
	if _, err := tx.Exec(profileSchema + historySchema + onboardingSchema); err != nil {
		return err
	}
	for _, name := range append(EditableProfileFiles(), masterProfileName, formAnswersFile) {
		doc, err := s.readProfileDoc(name)
		if err != nil {
			return err
		}
		if !doc.Exists() {
			continue
		}
		if !utf8.Valid(doc.data) || bytes.IndexByte(doc.data, 0) >= 0 {
			return fmt.Errorf("profile/%s: expected plain UTF-8 text", name)
		}
		if name == formAnswersFile {
			if _, err = s.FormAnswers(); err != nil {
				return err
			}
		}
		if err = insertProfile(tx, name, string(doc.data)); err != nil {
			return err
		}
		if name != formAnswersFile {
			if err = recordDocument(tx, name, doc.data, actorImport, ""); err != nil {
				return err
			}
		}
		got, err := sqlProfile(tx, name)
		if err != nil {
			return err
		}
		if !got.Exists() || !bytes.Equal(got.data, doc.data) {
			return fmt.Errorf("profile/%s: verification failed", name)
		}
	}
	return nil
}

// Keep headings, comments, whitespace and line endings with their records.
// Contact is its own section. Answers use one row per original YAML line.
func insertProfile(tx *sql.Tx, name, text string) error {
	pos := 0
	insert := func(heading, content string) error {
		_, err := tx.Exec("INSERT INTO profile_sections VALUES(?,?,?,?)", name, pos, heading, content)
		pos++
		return err
	}
	if name == formAnswersFile && text != "" {
		for line := range strings.Lines(text) {
			if err := insert("", line); err != nil {
				return err
			}
		}
		return nil
	}
	start := 0
	heading := ""
	for _, span := range profileSpans(text) {
		at := span.start
		if err := insert(heading, text[start:at]); err != nil {
			return err
		}
		heading, start = span.heading, at
	}
	return insert(heading, text[start:])
}

func sqlProfile(tx *sql.Tx, name string) (ProfileDoc, error) {
	var text sql.NullString
	err := tx.QueryRow("SELECT group_concat(content,'' ORDER BY position) FROM profile_sections WHERE document=?", name).Scan(&text)
	if err != nil || !text.Valid {
		return ProfileDoc{}, err
	}
	return ProfileDoc{data: []byte(text.String), has: true}, nil
}

func (s *Store) storedProfile(name string) (ProfileDoc, error) {
	tx, err := s.settingsDB.Begin()
	if err != nil {
		return ProfileDoc{}, err
	}
	defer func() { _ = tx.Rollback() }()
	return sqlProfile(tx, name)
}

func (s *Store) replaceProfile(name string, data []byte, was string) error {
	return s.replaceProfileFor(name, data, was, "")
}

// replaceProfileFor is replaceProfile with the reason its version records: reasonUndo for
// an undo, which brings back text and never the trust of a link (ADR-0022).
func (s *Store) replaceProfileFor(name string, data []byte, was, reason string) error {
	tx, err := s.settingsDB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	cur, err := sqlProfile(tx, name)
	if err != nil {
		return err
	}
	if cur.Revision() != was {
		return profileChanged(name)
	}
	if err = writeDocumentSections(tx, name, data); err != nil {
		return err
	}
	if err = recordDocument(tx, name, data, s.versionActor(), reason); err != nil {
		return err
	}
	return tx.Commit()
}

// profileChanged is the error for the Profile file name holding another revision than the
// one its writer read.
func profileChanged(name string) error {
	if name == masterProfileName {
		return ErrProfileChanged
	}
	return ErrProfileFileChanged
}

func recordDocument(tx *sql.Tx, name string, data []byte, actor, reason string) error {
	id, err := documentRecord(tx, name)
	if err != nil {
		return err
	}
	return appendVersion(tx, ProfileVersion{Record: id, Source: "profile/" + name, Actor: actor, Reason: reason, Text: string(data), Removed: data == nil})
}

// documentRecord is the id of the record a Profile file's versions hang from, made on its
// first version.
func documentRecord(tx *sql.Tx, name string) (id int64, err error) {
	if _, err = tx.Exec("INSERT INTO profile_records(kind,document) VALUES('document',?) ON CONFLICT(document) DO NOTHING", name); err != nil {
		return 0, err
	}
	err = tx.QueryRow("SELECT id FROM profile_records WHERE document=?", name).Scan(&id)
	return id, err
}

func writeDocumentSections(tx *sql.Tx, name string, data []byte) error {
	if _, err := tx.Exec("DELETE FROM profile_sections WHERE document=?", name); err != nil {
		return err
	}
	if data != nil {
		if err := insertProfile(tx, name, string(data)); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) profileBytes(name string) ([]byte, error) {
	path := filepath.Join(s.root, "profile", name)
	if s.settingsDB == nil {
		return os.ReadFile(path)
	}
	doc, err := s.storedProfile(name)
	if err == nil && !doc.has {
		err = &os.PathError{Op: opRead, Path: path, Err: os.ErrNotExist}
	}
	return doc.data, err
}

// linkedProfileFiles are the Profile files whose links the Document build fetches.
var linkedProfileFiles = []string{masterProfileName, "projects.md"}

// LinkVersion is one version of master-profile.md or projects.md, for the link check.
type LinkVersion struct {
	// File is the file's name, and Text what the version holds ("" for a file removed).
	File, Text string
	// Adds reports a version whose new links the Owner added: one the Owner saved or that
	// was imported. A client's version adds none, and nor does an undo or a restore, which
	// bring back text, never the trust of a link.
	Adds bool
}

// ProfileLinkVersions is every version of master-profile.md and projects.md, each file's
// oldest first, for the link check (ADR-0022): a link is trusted only when a version that
// Adds holds it and the version before it did not. A file whose text predates its history,
// with no version at all, is one version that Adds. versioned is false for a Workspace with
// no Profile history, whose files no client can write.
func (s *Store) ProfileLinkVersions() (versions []LinkVersion, versioned bool, err error) {
	if !s.HasProfileHistory() {
		return nil, false, nil
	}
	tx, err := s.settingsDB.Begin()
	if err != nil {
		return nil, true, err
	}
	defer func() { _ = tx.Rollback() }()
	for _, name := range linkedProfileFiles {
		rows, err := tx.Query(`SELECT coalesce(v.content,''),v.actor,v.reason FROM profile_versions v JOIN profile_records r ON r.id=v.record
 WHERE r.kind='document' AND r.document=? ORDER BY v.id`, name)
		if err != nil {
			return nil, true, err
		}
		found := 0
		for rows.Next() {
			var text, actor, reason string
			if err := rows.Scan(&text, &actor, &reason); err != nil {
				_ = rows.Close()
				return nil, true, err
			}
			adds := (actor == actorOwner || actor == actorImport) && reason != reasonUndo && !strings.HasPrefix(reason, reasonRestored)
			versions = append(versions, LinkVersion{File: name, Text: text, Adds: adds})
			found++
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return nil, true, err
		}
		if found == 0 {
			doc, err := sqlProfile(tx, name)
			if err != nil {
				return nil, true, err
			}
			versions = append(versions, LinkVersion{File: name, Text: string(doc.data), Adds: true})
		}
	}
	return versions, true, nil
}
