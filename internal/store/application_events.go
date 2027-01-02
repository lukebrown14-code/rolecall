package store

import (
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

const eventAssessment = "assessment"

const applicationEventSchema = `
CREATE TABLE IF NOT EXISTS application_events (
 id INTEGER PRIMARY KEY,
 application_id INTEGER NOT NULL REFERENCES applications(id)
) STRICT;
CREATE INDEX IF NOT EXISTS application_events_by_application ON application_events(application_id);
CREATE TABLE IF NOT EXISTS application_event_revisions (
 event_id INTEGER NOT NULL REFERENCES application_events(id),
 revision INTEGER NOT NULL CHECK(revision > 0),
 kind TEXT NOT NULL CHECK(kind IN ('interview', 'assessment', 'other')),
 title TEXT NOT NULL CHECK(trim(title) <> ''),
 at TEXT NOT NULL, place TEXT NOT NULL, contacts TEXT NOT NULL, notes TEXT NOT NULL,
 deadline TEXT NOT NULL, outcome TEXT NOT NULL, next_step TEXT NOT NULL,
 PRIMARY KEY(event_id, revision)
) STRICT;
`

var (
	ErrArchivedApplicationEvent     = errors.New("events in the archive are read-only")
	ErrApplicationEventsUnavailable = errors.New("Application events require a SQLite Workspace")
	ErrApplicationEventConflict     = errors.New("event changed since it was read. Open the latest version and retry")
	ErrApplicationEventMissing      = errors.New("event does not belong to this Application")
)

// EventDetails describes one round, assessment or other event. Times use the Owner's
// local calendar and clock, like the Application's Next step.
type EventDetails struct {
	Kind     string `json:"kind" jsonschema:"interview, assessment, or other"`
	Title    string `json:"title"`
	At       string `json:"at,omitempty" jsonschema:"Local date YYYY-MM-DD or date and time YYYY-MM-DDTHH:MM"`
	Place    string `json:"place,omitempty" jsonschema:"Place or meeting link"`
	Contacts string `json:"contacts,omitempty" jsonschema:"Contact details, one per line"`
	Notes    string `json:"notes,omitempty"`
	Deadline string `json:"deadline,omitempty" jsonschema:"Local date or date and time"`
	Outcome  string `json:"outcome,omitempty"`
	NextStep string `json:"next_step,omitempty"`
}

// EventTakenBack is the outcome of an event that was added by mistake. Events are never
// deleted, so this is how one is taken off the Owner's dates.
const EventTakenBack = "Added by mistake"

// TakenBack reports an event that was added by mistake.
func (e EventDetails) TakenBack() bool { return e.Outcome == EventTakenBack }

type EventRevision struct {
	Revision int64 `json:"revision"`
	EventDetails
}

// ApplicationEvent holds the latest revision and earlier revisions, newest first.
type ApplicationEvent struct {
	ID int64 `json:"event_id"`
	EventRevision
	History []EventRevision `json:"history,omitempty"`
}

type EventInputError struct{ Reason string }

func (e *EventInputError) Error() string { return e.Reason }

func (s *Store) ApplicationEvents(id string) ([]ApplicationEvent, error) {
	folder, err := s.eventApplication(id)
	if err != nil {
		return nil, err
	}
	all, err := s.queryEvents("WHERE a.folder=?", s.relativePath(folder))
	if err != nil {
		return nil, err
	}
	if events := all[folder]; events != nil {
		return events, nil
	}
	return []ApplicationEvent{}, nil
}

// AllApplicationEvents is ApplicationEvents for every Application at once, keyed by
// Application folder, in one query. An Application with no events has no entry.
func (s *Store) AllApplicationEvents() (map[string][]ApplicationEvent, error) {
	if !s.Imported() {
		return nil, ErrApplicationEventsUnavailable
	}
	return s.queryEvents("")
}

func (s *Store) queryEvents(where string, args ...any) (map[string][]ApplicationEvent, error) {
	rows, err := s.db.Query(`
SELECT a.folder, e.id, r.revision, r.kind, r.title, r.at, r.place, r.contacts, r.notes, r.deadline, r.outcome, r.next_step
FROM applications a JOIN application_events e ON e.application_id=a.id
JOIN application_event_revisions r ON r.event_id=e.id
`+where+` ORDER BY e.id, r.revision DESC`, args...)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	all := map[string][]ApplicationEvent{}
	for rows.Next() {
		var path string
		var id int64
		var r EventRevision
		if err := rows.Scan(&path, &id, &r.Revision, &r.Kind, &r.Title, &r.At, &r.Place, &r.Contacts,
			&r.Notes, &r.Deadline, &r.Outcome, &r.NextStep); err != nil {
			return nil, err
		}
		folder := filepath.Join(s.root, path)
		events := all[folder]
		if len(events) == 0 || events[len(events)-1].ID != id {
			all[folder] = append(events, ApplicationEvent{ID: id, EventRevision: r})
		} else {
			event := &events[len(events)-1]
			event.History = append(event.History, r)
		}
	}
	return all, rows.Err()
}

// SaveApplicationEvent records a new event when eventID and seen are both zero.
// Edits append a revision only if seen is still current for that event.
func (s *Store) SaveApplicationEvent(id string, eventID, seen int64, event EventDetails) (ApplicationEvent, error) {
	event.Title = strings.TrimSpace(event.Title)
	switch {
	case eventID < 0 || seen < 0 || (eventID == 0) != (seen == 0):
		return ApplicationEvent{}, &EventInputError{"supply both the event ID and its current revision when editing"}
	case event.Kind != "interview" && event.Kind != eventAssessment && event.Kind != "other":
		return ApplicationEvent{}, &EventInputError{"choose interview, assessment or other"}
	case event.Title == "":
		return ApplicationEvent{}, &EventInputError{"enter an event title"}
	case event.At != "" && !ValidNextStepAt(event.At):
		return ApplicationEvent{}, &EventInputError{"enter a valid event date and optional time"}
	case event.Deadline != "" && !ValidNextStepAt(event.Deadline):
		return ApplicationEvent{}, &EventInputError{"enter a valid deadline date and optional time"}
	}
	return writing(s, func(s *Store) (ApplicationEvent, error) {
		folder, err := s.eventApplication(id)
		if err != nil {
			return ApplicationEvent{}, err
		}
		if s.ArchivedApplication(folder) {
			return ApplicationEvent{}, ErrArchivedApplicationEvent
		}
		tx, err := s.db.Begin()
		if err != nil {
			return ApplicationEvent{}, err
		}
		defer func() { _ = tx.Rollback() }()
		eventID, err := saveEventIdentity(tx, s.relativePath(folder), eventID, seen)
		if err != nil {
			return ApplicationEvent{}, err
		}
		revision := seen + 1
		_, err = tx.Exec(`INSERT INTO application_event_revisions
(event_id, revision, kind, title, at, place, contacts, notes, deadline, outcome, next_step)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
			eventID, revision, event.Kind, event.Title, event.At, event.Place, event.Contacts, event.Notes,
			event.Deadline, event.Outcome, event.NextStep)
		if err != nil {
			return ApplicationEvent{}, err
		}
		if err := tx.Commit(); err != nil {
			return ApplicationEvent{}, err
		}
		return ApplicationEvent{ID: eventID, EventRevision: EventRevision{Revision: revision, EventDetails: event}}, nil
	})
}

func (s *Store) eventApplication(id string) (string, error) {
	if !s.Imported() {
		return "", ErrApplicationEventsUnavailable
	}
	return s.ResolveApplicationID(id)
}

func saveEventIdentity(tx *sql.Tx, folder string, eventID, seen int64) (int64, error) {
	if eventID == 0 {
		var id int64
		err := tx.QueryRow(`INSERT INTO application_events(application_id)
SELECT id FROM applications WHERE folder=? RETURNING id`, folder).Scan(&id)
		if errors.Is(err, sql.ErrNoRows) {
			return 0, os.ErrNotExist
		}
		return id, err
	}
	var latest int64
	err := tx.QueryRow(`SELECT r.revision FROM applications a
JOIN application_events e ON e.application_id=a.id
JOIN application_event_revisions r ON r.event_id=e.id
WHERE a.folder=? AND e.id=? ORDER BY r.revision DESC LIMIT 1`, folder, eventID).Scan(&latest)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		return 0, ErrApplicationEventMissing
	case err != nil:
		return 0, err
	case latest != seen:
		return 0, ErrApplicationEventConflict
	default:
		return eventID, nil
	}
}
