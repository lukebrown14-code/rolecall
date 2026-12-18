package store

import (
	"bytes"
	"database/sql"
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
			if err = recordDocument(tx, name, doc.data, "Import"); err != nil {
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
		if name == masterProfileName {
			return ErrProfileChanged
		}
		return ErrProfileFileChanged
	}
	if err = writeDocumentSections(tx, name, data); err != nil {
		return err
	}
	if err = recordDocument(tx, name, data, "Owner"); err != nil {
		return err
	}
	return tx.Commit()
}

func recordDocument(tx *sql.Tx, name string, data []byte, actor string) error {
	if _, err := tx.Exec("INSERT INTO profile_records(kind,document) VALUES('document',?) ON CONFLICT(document) DO NOTHING", name); err != nil {
		return err
	}
	v := ProfileVersion{Source: "profile/" + name, Actor: actor, Text: string(data), Removed: data == nil}
	if err := tx.QueryRow("SELECT id FROM profile_records WHERE document=?", name).Scan(&v.Record); err != nil {
		return err
	}
	return appendVersion(tx, v)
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

// Seed older Workspaces from their current SQLite sections, never from retired files.
func (s *Store) ensureProfileHistory() error {
	const check = "SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='profile_records')"
	var exists bool
	if err := s.settingsDB.QueryRow(check).Scan(&exists); err != nil || exists {
		return err
	}
	return s.exclusively(func(locked *Store) error {
		tx, err := locked.settingsDB.Begin()
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()
		if err := tx.QueryRow(check).Scan(&exists); err != nil || exists {
			return err
		}
		if _, err := tx.Exec(historySchema); err != nil {
			return err
		}
		for _, name := range append(EditableProfileFiles(), masterProfileName) {
			doc, err := sqlProfile(tx, name)
			if err != nil {
				return err
			}
			if doc.Exists() {
				if err := recordDocument(tx, name, doc.data, "Import"); err != nil {
					return err
				}
			}
		}
		return tx.Commit()
	})
}
