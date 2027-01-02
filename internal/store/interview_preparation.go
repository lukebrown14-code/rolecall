package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"strings"
	"time"
)

const interviewPreparationSchema = `
CREATE TABLE IF NOT EXISTS interview_preparation (
 id INTEGER PRIMARY KEY,
 event_id INTEGER NOT NULL,
 event_revision INTEGER NOT NULL,
 saved_at TEXT NOT NULL,
 practice TEXT NOT NULL CHECK(json_valid(practice) AND json_type(practice) = 'array'),
 employer_questions TEXT NOT NULL CHECK(json_valid(employer_questions) AND json_type(employer_questions) = 'array'),
 FOREIGN KEY(event_id, event_revision) REFERENCES application_event_revisions(event_id, revision)
) STRICT;
CREATE INDEX IF NOT EXISTS interview_preparation_by_event ON interview_preparation(event_id, id);
`

// InterviewPractice keeps a sourced example or an explicit gap alongside a practice question.
type InterviewPractice struct {
	Question  string `json:"question"`
	Example   string `json:"example,omitempty"`
	Evidence  string `json:"evidence,omitempty" jsonschema:"Reference to confirmed professional evidence supporting the example"`
	Gap       string `json:"gap,omitempty"`
	Rationale string `json:"rationale,omitempty" jsonschema:"Owner-only rationale such as earlier round feedback"`
}

type InterviewPreparation struct {
	Practice             []InterviewPractice `json:"practice"`
	QuestionsForEmployer []string            `json:"questions_for_employer,omitempty"`
}

type InterviewPreparationVersion struct {
	ID            int64  `json:"preparation_id"`
	EventRevision int64  `json:"event_revision"`
	SavedAt       string `json:"saved_at"`
	InterviewPreparation
}

// sourced refuses preparation that does not say where each answer comes from, which is what an AI
// client must do.
func (prep InterviewPreparation) sourced() error {
	if len(prep.Practice) == 0 {
		return &EventInputError{"add at least one practice question"}
	}
	for _, item := range prep.Practice {
		example, evidence, gap := strings.TrimSpace(item.Example), strings.TrimSpace(item.Evidence), strings.TrimSpace(item.Gap)
		if strings.TrimSpace(item.Question) == "" || (example == "") != (evidence == "") || (example == "" && gap == "") {
			return &EventInputError{"each practice question needs a sourced example or an explicit evidence gap"}
		}
	}
	return nil
}

func prepareInterviewContent(prep InterviewPreparation) ([]byte, []byte, error) {
	for _, item := range prep.Practice {
		if strings.TrimSpace(item.Question) == "" {
			return nil, nil, &EventInputError{"write the question"}
		}
	}
	for _, question := range prep.QuestionsForEmployer {
		if strings.TrimSpace(question) == "" {
			return nil, nil, &EventInputError{"employer questions cannot be blank"}
		}
	}
	practice, err := json.Marshal(append([]InterviewPractice{}, prep.Practice...))
	if err != nil {
		return nil, nil, err
	}
	questions, err := json.Marshal(append([]string{}, prep.QuestionsForEmployer...))
	if err != nil {
		return nil, nil, err
	}
	if len(practice)+len(questions) > 128*1024 {
		return nil, nil, &EventInputError{"interview preparation exceeds 128 KiB"}
	}
	return practice, questions, nil
}

// CanPrepare reports whether the event is a scheduled interview or assessment that has yet to start.
func (e EventDetails) CanPrepare(now time.Time) bool {
	at := e.At
	if at == "" && e.Kind == eventAssessment {
		at = e.Deadline
	}
	if e.Kind != "interview" && e.Kind != eventAssessment {
		return false
	}
	if len(at) > len(time.DateOnly) {
		return at >= now.Format("2006-01-02T15:04")
	}
	return at >= now.Format(time.DateOnly)
}

// SaveInterviewPreparation appends private practice material tied to the event revision the Owner or Harness read.
func (s *Store) SaveInterviewPreparation(id string, eventID, seen int64, prep InterviewPreparation) (InterviewPreparationVersion, error) {
	if err := prep.sourced(); err != nil && eventID > 0 && seen > 0 {
		return InterviewPreparationVersion{}, err
	}
	return s.EditInterviewPreparation(id, eventID, seen, prep)
}

// EditInterviewPreparation is SaveInterviewPreparation for the Owner's own edits. They may write a
// question before they have an answer, and take the last one away.
func (s *Store) EditInterviewPreparation(id string, eventID, seen int64, prep InterviewPreparation) (InterviewPreparationVersion, error) {
	if eventID <= 0 || seen <= 0 {
		return InterviewPreparationVersion{}, &EventInputError{"supply the event ID and its current revision"}
	}
	practice, questions, err := prepareInterviewContent(prep)
	if err != nil {
		return InterviewPreparationVersion{}, err
	}
	return writing(s, func(s *Store) (InterviewPreparationVersion, error) {
		folder, err := s.eventApplication(id)
		if err != nil {
			return InterviewPreparationVersion{}, err
		}
		if s.ArchivedApplication(folder) {
			return InterviewPreparationVersion{}, ErrArchivedApplicationEvent
		}
		tx, err := s.db.Begin()
		if err != nil {
			return InterviewPreparationVersion{}, err
		}
		defer func() { _ = tx.Rollback() }()
		if _, err := saveEventIdentity(tx, s.relativePath(folder), eventID, seen); err != nil {
			return InterviewPreparationVersion{}, err
		}
		var event EventDetails
		err = tx.QueryRow(`SELECT kind, at, deadline FROM application_event_revisions WHERE event_id=? AND revision=?`,
			eventID, seen).Scan(&event.Kind, &event.At, &event.Deadline)
		if err != nil {
			return InterviewPreparationVersion{}, err
		}
		now := time.Now()
		if !event.CanPrepare(now) {
			return InterviewPreparationVersion{}, &EventInputError{"choose an upcoming interview or assessment"}
		}
		version := InterviewPreparationVersion{EventRevision: seen, SavedAt: now.UTC().Format(time.RFC3339), InterviewPreparation: prep}
		err = tx.QueryRow(`INSERT INTO interview_preparation(event_id, event_revision, saved_at, practice, employer_questions)
VALUES (?, ?, ?, ?, ?) RETURNING id`, eventID, seen, version.SavedAt, string(practice), string(questions)).Scan(&version.ID)
		if err != nil {
			return InterviewPreparationVersion{}, err
		}
		if err := tx.Commit(); err != nil {
			return InterviewPreparationVersion{}, err
		}
		return version, nil
	})
}

// InterviewPreparations lists private preparation versions for an event, most recent first.
func (s *Store) InterviewPreparations(id string, eventID int64) ([]InterviewPreparationVersion, error) {
	folder, err := s.eventApplication(id)
	if err != nil {
		return nil, err
	}
	var ownedID int64
	err = s.db.QueryRow(`SELECT e.id FROM application_events e JOIN applications a ON e.application_id=a.id
WHERE a.folder=? AND e.id=?`, s.relativePath(folder), eventID).Scan(&ownedID)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrApplicationEventMissing
	}
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query(`SELECT id, event_revision, saved_at, practice, employer_questions
FROM interview_preparation WHERE event_id=? ORDER BY id DESC`, ownedID)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	versions := []InterviewPreparationVersion{}
	for rows.Next() {
		var version InterviewPreparationVersion
		var practice, questions []byte
		if err := rows.Scan(&version.ID, &version.EventRevision, &version.SavedAt, &practice, &questions); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(practice, &version.Practice); err != nil {
			return nil, err
		}
		if err := json.Unmarshal(questions, &version.QuestionsForEmployer); err != nil {
			return nil, err
		}
		versions = append(versions, version)
	}
	return versions, rows.Err()
}
