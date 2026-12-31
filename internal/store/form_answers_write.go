package store

import (
	"database/sql"
	"errors"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// An AI client's changes to any one answer of form-answers.yml, consents, declarations and
// diversity included. Each keeps every other line and leaves the text it replaced in the
// Profile's history.

// ErrFormAnswerKey reports a key that names no answer the file takes.
var ErrFormAnswerKey = errors.New("is not a form answer that can be changed")

// ErrFormAnswerOnForm reports a question that is asked on each form, so never saved.
var ErrFormAnswerOnForm = errors.New("is asked on the form itself and never saved")

// ErrFormAnswerValue reports a value its key does not take, or that is not one line of text.
var ErrFormAnswerValue = errors.New("is not a value this form answer takes")

// FormAnswersDocument is profile/form-answers.yml with the revision that names it, which
// ChangeFormAnswer takes. A missing file is no document and the revision "".
func (s *Store) FormAnswersDocument() (ProfileDoc, error) { return s.readProfileDoc(formAnswersFile) }

// ChangeFormAnswer sets one answer of form-answers.yml to value, or removes it when value
// is nil. key is a top-level key or section.key. was is the revision of the file that was
// read; a file holding another is ErrProfileFileChanged. A missing answer to remove
// satisfies os.ErrNotExist. It returns the revision the file now has.
func (s *Store) ChangeFormAnswer(key string, value *string, was string) (revision string, err error) {
	section, field, err := formAnswerName(key)
	if err != nil {
		return "", err
	}
	if q, _ := commonQuestionFor(key); value != nil && q.onForm {
		return "", ErrFormAnswerOnForm
	}
	if value != nil && (strings.TrimSpace(*value) == "" || !utf8.ValidString(*value) || strings.ContainsFunc(*value, unicode.IsControl)) {
		return "", ErrFormAnswerValue
	}
	if !s.Imported() {
		return "", errInvalidFact
	}
	err = s.exclusively(func(s *Store) error {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()
		doc, err := sqlProfile(tx, formAnswersFile)
		if err != nil {
			return err
		}
		if doc.Revision() != was {
			return ErrProfileFileChanged
		}
		next, reason, err := editFormAnswers(string(doc.data), section, field, value)
		if err != nil {
			return err
		}
		if next, err = dateAnswer(next, key, value, time.Now()); err != nil {
			return err
		}
		revision = was
		if next == string(doc.data) {
			return nil
		}
		v := ProfileVersion{Actor: s.versionActor(), Source: "profile/" + formAnswersFile, Text: next, Reason: reason + " (" + key + ")"}
		if v.Record, err = documentRecord(tx, formAnswersFile); err != nil {
			return err
		}
		if err := replaceFormAnswers(tx, doc, v); err != nil {
			return err
		}
		revision = profileRevision([]byte(next))
		return tx.Commit()
	})
	if err != nil && !Made(err) {
		return "", err
	}
	return revision, err
}

// formAnswerName splits key into its section, "" at the top, and field. The schema and
// unknown_policy are fixed, so neither is an answer.
func formAnswerName(key string) (section, field string, err error) {
	field = key
	if a, b, nested := strings.Cut(key, "."); nested {
		section, field = a, b
		if section == "" {
			return "", "", ErrFormAnswerKey
		}
	}
	if !keyPattern.MatchString(field) || !knownFormKey(section, field) || section == answeredSection || section == "" && (field == formSchemaKey || field == formPolicyKey) {
		return "", "", ErrFormAnswerKey
	}
	return section, field, nil
}

// editFormAnswers is raw with the answer set or removed, checked, and what was done. A
// file that cannot be read is not edited.
func editFormAnswers(raw, section, field string, value *string) (next, reason string, err error) {
	parse := func(text string) (FormAnswers, error) {
		return ParseFormAnswers(DocumentText(strings.TrimPrefix(text, "\ufeff")))
	}
	if _, err := parse(raw); err != nil {
		return "", "", err
	}
	if value == nil {
		next, err = removeFormAnswer(raw, section, field)
		reason = "Removed reusable answer"
	} else {
		next, err = setFormAnswer(raw, section, field, *value)
		reason = "Changed reusable answer"
	}
	if err != nil {
		return "", "", err
	}
	checked, err := parse(next)
	if err != nil {
		return "", "", errors.Join(ErrFormAnswerValue, err)
	}
	values := checked.Answers
	if section != "" {
		values, _ = values[section].(map[string]any)
	}
	want := ""
	if value != nil {
		want = *value
	}
	if answerValue(values[field]) != want {
		return "", "", ErrFormAnswerValue
	}
	return next, reason, nil
}

// removeFormAnswer drops the line of one answer, keeping every other. A one-line section
// is written out as lines without it.
func removeFormAnswer(raw, section, field string) (string, error) {
	bom := ""
	if strings.HasPrefix(raw, "\ufeff") {
		bom, raw = "\ufeff", strings.TrimPrefix(raw, "\ufeff")
	}
	entries, err := formEntries(DocumentText(raw))
	if err != nil {
		return "", err
	}
	i := slices.IndexFunc(entries, func(e formEntry) bool { return e.section == section && e.key == field })
	if i < 0 {
		return "", &os.PathError{Op: opRead, Path: filepath.Join(profileDir, formAnswersFile), Err: os.ErrNotExist}
	}
	lines := strings.Split(raw, "\n")
	at := entries[i].line - 1
	if section == "" || strings.HasPrefix(lines[at], formIndent) {
		lines = slices.Delete(lines, at, at+1)
		return bom + strings.Join(lines, "\n"), nil
	}
	_, rest, _ := strings.Cut(lines[at], ":")
	pairs, _, err := parseFlow(strings.TrimSpace(rest))
	if err != nil {
		return "", err
	}
	delete(pairs, field)
	block := []string{section + ":"}
	for _, key := range slices.Sorted(maps.Keys(pairs)) {
		block = append(block, formIndent+key+": "+strconv.Quote(pairs[key]))
	}
	return bom + strings.Join(slices.Replace(lines, at, at+1, block...), "\n"), nil
}

// replaceFormAnswers makes v's text the file and appends v. doc, what the file holds now,
// is kept first when the history does not end with it.
func replaceFormAnswers(tx *sql.Tx, doc ProfileDoc, v ProfileVersion) error {
	var newest sql.NullString
	err := tx.QueryRow("SELECT content FROM profile_versions WHERE record=? ORDER BY id DESC LIMIT 1", v.Record).Scan(&newest)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	if errors.Is(err, sql.ErrNoRows) || newest.Valid != doc.Exists() || newest.String != string(doc.data) {
		kept := ProfileVersion{Record: v.Record, Actor: "Import", Source: "profile/" + formAnswersFile, Text: string(doc.data), Removed: !doc.Exists()}
		if err := appendVersion(tx, kept); err != nil {
			return err
		}
	}
	if err := writeDocumentSections(tx, formAnswersFile, []byte(v.Text)); err != nil {
		return err
	}
	return appendVersion(tx, v)
}
