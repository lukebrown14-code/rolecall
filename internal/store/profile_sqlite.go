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
		path := filepath.Join(s.root, profileDir, name)
		doc, err := s.readProfileDoc(name)
		if err != nil {
			return stopImport(path, err)
		}
		if !doc.Exists() {
			continue
		}
		if bytes.IndexByte(doc.data, 0) >= 0 {
			return stopImport(path, &advised{err: errors.New("expected plain UTF-8 text, but it has NUL characters"), do: fixNUL})
		}
		if !utf8.Valid(doc.data) {
			return stopImport(path, &advised{err: errors.New("expected plain UTF-8 text"), do: fixUTF8})
		}
		if name == formAnswersFile {
			if _, err = s.FormAnswers(); err != nil {
				return stopImport(path, err)
			}
		}
		if err = insertProfile(tx, name, string(doc.data)); err != nil {
			return err
		}
		if name != formAnswersFile {
			if err = recordDocument(tx, name, doc.data, actorImport); err != nil {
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
	tx, err := s.db.Begin()
	if err != nil {
		return ProfileDoc{}, err
	}
	defer func() { _ = tx.Rollback() }()
	return sqlProfile(tx, name)
}

func (s *Store) replaceProfile(name string, data []byte, was string) error {
	tx, err := s.db.Begin()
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
	if err = recordDocument(tx, name, data, s.versionActor()); err != nil {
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

func recordDocument(tx *sql.Tx, name string, data []byte, actor string) error {
	id, err := documentRecord(tx, name)
	if err != nil {
		return err
	}
	return appendVersion(tx, ProfileVersion{Record: id, Source: "profile/" + name, Actor: actor, Text: string(data), Removed: data == nil})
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
	if !s.Imported() {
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

// ProfileText is the text of one version of a Profile file.
type ProfileText struct{ File, Text string }

// ProfileLinkSeed is the text of master-profile.md and projects.md that seeds the Owner's
// trusted links before they first trust one (trusted_links.go, ADR-0022): each version the
// Owner saved or that was imported before the file's first Harness version, the first a client
// wrote. No client wrote these, and no Rolecall before ADR-0022 let a client write a Profile
// file. A file whose text predates its history, with no version at all, gives its text.
// versioned is false for a Workspace with no Profile history, whose files no client can write.
func (s *Store) ProfileLinkSeed() (texts []ProfileText, versioned bool, err error) {
	if !s.Imported() {
		return nil, false, nil
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, true, err
	}
	defer func() { _ = tx.Rollback() }()
	for _, name := range linkedProfileFiles {
		var versions int
		if err := tx.QueryRow(`SELECT count(*) FROM profile_versions v JOIN profile_records r ON r.id=v.record
 WHERE r.kind='document' AND r.document=?`, name).Scan(&versions); err != nil {
			return nil, true, err
		}
		if versions == 0 {
			doc, err := sqlProfile(tx, name)
			if err != nil {
				return nil, true, err
			}
			texts = append(texts, ProfileText{File: name, Text: string(doc.data)})
			continue
		}
		rows, err := tx.Query(`SELECT v.content FROM profile_versions v JOIN profile_records r ON r.id=v.record
 WHERE r.kind='document' AND r.document=?1 AND v.actor IN (?2,?3) AND v.content IS NOT NULL
 AND v.id < coalesce((SELECT min(h.id) FROM profile_versions h WHERE h.record=r.id AND h.actor NOT IN (?2,?3)), 9223372036854775807)
 ORDER BY v.id`, name, actorOwner, actorImport)
		if err != nil {
			return nil, true, err
		}
		for rows.Next() {
			var text string
			if err := rows.Scan(&text); err != nil {
				_ = rows.Close()
				return nil, true, err
			}
			texts = append(texts, ProfileText{File: name, Text: text})
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			return nil, true, err
		}
	}
	return texts, true, nil
}
