package store

import (
	"database/sql"
	"errors"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

type ConversationCapture struct {
	Text, Source, Application, Basis string
}

type CaptureReceipt struct {
	ID, Version                           int64
	Summary, Source, Application, Created string
}

var ErrCaptureConflict = errors.New("capture conflicts with the current Profile")

func (c ConversationCapture) version(kind, reason string) (ProfileVersion, error) {
	if c.Basis != "explicit" && c.Basis != "confirmed" {
		return ProfileVersion{}, errInvalidFact
	}
	return ProfileVersion{
		Kind: kind, Text: strings.TrimSpace(c.Text), Source: strings.TrimSpace(c.Source),
		Application: c.Application, Actor: "Harness", Reason: reason,
	}, nil
}

func captureReceipt(tx *sql.Tx, record int64, summary string) (CaptureReceipt, error) {
	r := CaptureReceipt{ID: record, Summary: summary}
	err := tx.QueryRow("SELECT id, source, application, created FROM profile_versions WHERE record=? ORDER BY id DESC LIMIT 1", record).
		Scan(&r.Version, &r.Source, &r.Application, &r.Created)
	return r, err
}

func (s *Store) CaptureProfessionalFact(c ConversationCapture, was int64) (CaptureReceipt, error) {
	return writing(s, func(locked *Store) (CaptureReceipt, error) {
		v, err := c.version("evidence", c.Basis)
		if err != nil {
			return CaptureReceipt{}, err
		}
		if err := locked.validateFact(v); err != nil {
			return CaptureReceipt{}, err
		}
		tx, err := locked.settingsDB.Begin()
		if err != nil {
			return CaptureReceipt{}, err
		}
		defer func() { _ = tx.Rollback() }()
		receipt, err := recordProfessionalFact(tx, v, was)
		if err != nil {
			return CaptureReceipt{}, err
		}
		return receipt, tx.Commit()
	})
}

func recordProfessionalFact(tx *sql.Tx, v ProfileVersion, was int64) (CaptureReceipt, error) {
	var duplicate int64
	err := tx.QueryRow(`SELECT r.id FROM profile_records r JOIN profile_versions v ON v.record=r.id
 WHERE r.kind='evidence' AND v.id=(SELECT max(id) FROM profile_versions WHERE record=r.id)
 AND trim(v.content)=? ORDER BY r.id LIMIT 1`, v.Text).Scan(&duplicate)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return CaptureReceipt{}, err
	}
	summary := "Added professional fact"
	if was > 0 {
		var current sql.NullString
		err := tx.QueryRow(`SELECT r.id,v.content FROM profile_records r JOIN profile_versions v ON v.record=r.id
 WHERE r.kind='evidence' AND v.id=? AND v.id=(SELECT max(id) FROM profile_versions WHERE record=r.id)`, was).
			Scan(&v.Record, &current)
		if errors.Is(err, sql.ErrNoRows) || (err == nil && !current.Valid) {
			return CaptureReceipt{}, ErrCaptureConflict
		}
		if err != nil {
			return CaptureReceipt{}, err
		}
		if strings.TrimSpace(current.String) == v.Text {
			return captureReceipt(tx, v.Record, "Already recorded")
		}
		if duplicate != 0 {
			return CaptureReceipt{}, ErrCaptureConflict
		}
		v.Reason = "Correction (" + v.Reason + ")"
		summary = "Corrected professional fact"
	} else {
		if duplicate != 0 {
			return captureReceipt(tx, duplicate, "Already recorded")
		}
		var seen bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM profile_versions v JOIN profile_records r ON r.id=v.record
 WHERE r.kind='evidence' AND trim(v.content)=?)`, v.Text).Scan(&seen); err != nil {
			return CaptureReceipt{}, err
		}
		if seen {
			return CaptureReceipt{}, ErrCaptureConflict
		}
		res, err := tx.Exec("INSERT INTO profile_records(kind) VALUES('evidence')")
		if err != nil {
			return CaptureReceipt{}, err
		}
		v.Record, err = res.LastInsertId()
		if err != nil {
			return CaptureReceipt{}, err
		}
	}
	if err := appendVersion(tx, v); err != nil {
		return CaptureReceipt{}, err
	}
	return captureReceipt(tx, v.Record, summary)
}

func (s *Store) CaptureFormAnswer(c ConversationCapture, key string, previous *string) (CaptureReceipt, error) {
	return writing(s, func(locked *Store) (CaptureReceipt, error) {
		v, err := c.version("evidence", c.Basis)
		if err != nil {
			return CaptureReceipt{}, err
		}
		if err := locked.validateFact(v); err != nil {
			return CaptureReceipt{}, err
		}
		section, field := "", key
		if a, b, nested := strings.Cut(key, "."); nested {
			section, field = a, b
		}
		if !reusableAnswerKey(section, field) || !utf8.ValidString(c.Text) || strings.ContainsFunc(c.Text, unicode.IsControl) {
			return CaptureReceipt{}, errInvalidFact
		}
		return locked.saveFormAnswer(v, section, field, previous)
	})
}

func reusableAnswerKey(section, field string) bool {
	switch section {
	case "":
		return field == "flexible_work"
	case "identity", "address", "phone", "links", "work_rights":
		return knownFormKey(section, field)
	case "questions":
		return keyPattern.MatchString(field)
	default:
		return false
	}
}

func (s *Store) saveFormAnswer(v ProfileVersion, section, field string, previous *string) (CaptureReceipt, error) {
	tx, err := s.settingsDB.Begin()
	if err != nil {
		return CaptureReceipt{}, err
	}
	defer func() { _ = tx.Rollback() }()
	doc, err := sqlProfile(tx, formAnswersFile)
	if err != nil {
		return CaptureReceipt{}, err
	}
	raw := string(doc.Bytes())
	parse := func(text string) (FormAnswers, error) {
		return ParseFormAnswers(DocumentText(strings.TrimPrefix(text, "\ufeff")))
	}
	current, err := parse(raw)
	if err != nil {
		return CaptureReceipt{}, err
	}
	values := current.Answers
	if section != "" {
		values, _ = values[section].(map[string]any)
	}
	old := answerValue(values[field])
	if old != v.Text && ((previous == nil && old != "") || (previous != nil && *previous != old)) {
		return CaptureReceipt{}, ErrCaptureConflict
	}
	if old == v.Text {
		return CaptureReceipt{Summary: "Already recorded"}, nil
	}
	if _, err := tx.Exec("INSERT INTO profile_records(kind,document) VALUES('document',?) ON CONFLICT(document) DO NOTHING", formAnswersFile); err != nil {
		return CaptureReceipt{}, err
	}
	if err := tx.QueryRow("SELECT id FROM profile_records WHERE document=?", formAnswersFile).Scan(&v.Record); err != nil {
		return CaptureReceipt{}, err
	}
	next, err := setFormAnswer(raw, section, field, v.Text)
	if err != nil {
		return CaptureReceipt{}, err
	}
	checked, err := parse(next)
	if err != nil {
		return CaptureReceipt{}, err
	}
	values = checked.Answers
	if section != "" {
		values, _ = values[section].(map[string]any)
	}
	if answerValue(values[field]) != v.Text {
		return CaptureReceipt{}, errInvalidFact
	}
	var history bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM profile_versions WHERE record=?)", v.Record).Scan(&history); err != nil {
		return CaptureReceipt{}, err
	}
	if !history {
		baseline := ProfileVersion{Record: v.Record, Actor: "Import", Source: "profile/" + formAnswersFile, Text: raw, Removed: !doc.Exists()}
		if err := appendVersion(tx, baseline); err != nil {
			return CaptureReceipt{}, err
		}
	}
	if err := writeDocumentSections(tx, formAnswersFile, []byte(next)); err != nil {
		return CaptureReceipt{}, err
	}
	key := field
	if section != "" {
		key = section + "." + field
	}
	summary := "Added reusable answer"
	if old != "" {
		summary = "Corrected reusable answer"
	}
	v.Text, v.Reason = next, summary+" ("+key+", "+v.Reason+")"
	if err := appendVersion(tx, v); err != nil {
		return CaptureReceipt{}, err
	}
	receipt, err := captureReceipt(tx, v.Record, summary)
	if err != nil {
		return CaptureReceipt{}, err
	}
	return receipt, tx.Commit()
}

func answerValue(value any) string {
	switch value := value.(type) {
	case string:
		return value
	case bool:
		return strconv.FormatBool(value)
	default:
		return ""
	}
}
