package screens_test

import (
	"database/sql"
	"encoding/json"
	"html"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestApplicationEvents(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	importWorkspace(t, root)
	var secondRoundID string
	t.Run("record", func(t *testing.T) {
		call := restartClient(t, migratedStore(t, root))
		for _, event := range []struct{ kind, title, notes string }{
			{"interview", "First round", "Asked about Go"},
			{"interview", "Second round", "Bring a portfolio"},
			{"assessment", "Take-home", "Submit the report"},
		} {
			result := call("save_application_event", map[string]any{
				"id": restartID, "event": map[string]any{"kind": event.kind, "title": event.title,
					"at": "2026-12-22T10:00", "notes": event.notes, "place": "https://example.test/interview",
					"contacts": "Sam Lee\nJo Ng", "deadline": "2026-12-23", "outcome": "Pending",
					"next_step": "Send the report"},
			})
			if result.IsError {
				t.Fatalf("save %s: %+v", event.title, result.Content)
			}
			if event.title == "Second round" {
				secondRoundID = strconv.FormatInt(eventOutput[store.ApplicationEvent](t, result.StructuredContent).ID, 10)
			}
		}
	})
	t.Run("reschedule from Desktop", func(t *testing.T) {
		desktop := signedInMover(t, startWithStore(t, migratedStore(t, root)), root)
		page := desktop.get("/leads?app=SWE%2Ffern")
		dates := recordPart(t, page, "dates")
		says(t, dates, "First round", "Second round", "Take-home", "Asked about Go", "Sam Lee, Jo Ng", "https://example.test/interview", "Pending")
		edit := address(t, page, "hx-get", "/record/event?app=SWE%2Ffern&event="+secondRoundID)
		dialog := desktop.get(strings.TrimPrefix(edit, desktop.base))
		says(t, dialog, "Edit Second round", "Bring a portfolio")
		change := hiddenValues(dialog)
		for name, value := range map[string]string{"kind": "interview", "title": "Second round", "day": "2026-12-24", "time": "14:30",
			"place": "https://example.test/interview", "contacts": "Sam Lee\nJo Ng", "deadline": "2026-12-23",
			"outcome": "Pending", "next_step": "Send the report", "notes": "Bring a revised portfolio"} {
			change.Set(name, value)
		}
		target := strings.TrimPrefix(address(t, dialog, "hx-post", "/record/event"), desktop.base)
		says(t, desktop.postFrom("/leads?app=SWE%2Ffern", target, change), "24 Dec", "14:30", "Bring a revised portfolio", "First round", "Take-home")
		change.Set("title", "Old copy")
		says(t, desktop.post(target, change), "This date changed since you opened it.")
		silent(t, recordPart(t, desktop.get("/leads?app=SWE%2Ffern"), "dates"), "Old copy")
	})

	t.Run("reopen", func(t *testing.T) {
		call := restartClient(t, migratedStore(t, root))
		result := call("list_application_events", map[string]any{"id": restartID})
		if result.IsError {
			t.Fatalf("list events: %+v", result.Content)
		}
		out := eventOutput[struct {
			Events []store.ApplicationEvent `json:"events"`
		}](t, result.StructuredContent)
		if len(out.Events) != 3 || out.Events[0].Title != "First round" || out.Events[0].Notes != "Asked about Go" ||
			out.Events[2].Kind != "assessment" || out.Events[2].Notes != "Submit the report" {
			t.Fatalf("want two rounds and the assessment after restart, got %+v", out.Events)
		}
		round := out.Events[1]
		if round.Revision != 2 || round.At != "2026-12-24T14:30" || round.Notes != "Bring a revised portfolio" ||
			round.Contacts != "Sam Lee\nJo Ng" || len(round.History) != 1 || round.History[0].Revision != 1 ||
			round.History[0].At != "2026-12-22T10:00" || round.History[0].Notes != "Bring a portfolio" {
			t.Fatalf("want the rescheduled round and its original revision, got %+v", round)
		}
		desktop := signedInMover(t, startWithStore(t, migratedStore(t, root)), root)
		says(t, recordPart(t, desktop.get("/leads?app=SWE%2Ffern"), "dates"), "Bring a revised portfolio", "24 Dec", "14:30")
	})
}

func eventOutput[T any](t *testing.T, content any) T {
	t.Helper()
	var out T
	data, err := json.Marshal(content)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestApplicationEventsOnPreviouslyMigratedWorkspace(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	importWorkspace(t, root)
	db, err := sql.Open("sqlite", filepath.Join(root, "rolecall.sqlite")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	// Recreate the pre-events SQLite schema (version 1) on a disposable fixture.
	_, err = db.Exec("DROP TABLE application_event_revisions; DROP TABLE application_events; ALTER TABLE applications DROP COLUMN offer_pay; ALTER TABLE status_history DROP COLUMN corrects; PRAGMA user_version=1")
	if closeErr := db.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil {
		t.Fatal(err)
	}
	desktop := signedInMover(t, startWithStore(t, migratedStore(t, root)), root)
	addEvent(t, desktop, "Phone screen", "2026-12-24", "09:30", "Prepare examples")

	// Reopen an events-only workspace and verify the assessment upgrade preserves events.
	// The served app reads beside it, so wait for its turn.
	db, err = sql.Open("sqlite", filepath.Join(root, "rolecall.sqlite")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec("DROP TABLE application_assessments; ALTER TABLE applications DROP COLUMN offer_pay; ALTER TABLE status_history DROP COLUMN corrects; PRAGMA user_version=1")
	if closeErr := db.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil {
		t.Fatal(err)
	}
	upgraded := migratedStore(t, root)
	if err := upgraded.SetOwnerInterest(filepath.Join(root, "jobs", "SWE", "fern"), "High", ""); err != nil {
		t.Fatal(err)
	}
	reopened := signedInMover(t, startWithStore(t, upgraded), root)
	says(t, recordPart(t, reopened.get("/leads?app=SWE%2Ffern"), "dates"), "Phone screen", "Prepare examples")
}

// addEvent adds an interview to SWE/fern through the record's own dialog, and is the answer.
func addEvent(t *testing.T, m *mover, title, day, clock, notes string) string {
	t.Helper()
	const at = "/leads?app=SWE%2Ffern"
	dialog := m.get(strings.TrimPrefix(address(t, m.get(at), "hx-get", "/record/event?app=SWE%2Ffern"), m.base))
	values := hiddenValues(dialog)
	for name, value := range map[string]string{"kind": "interview", "title": title, "day": day, "time": clock, "notes": notes} {
		values.Set(name, value)
	}
	saved := m.postFrom(at, strings.TrimPrefix(address(t, dialog, "hx-post", "/record/event"), m.base), values)
	says(t, saved, "Added "+title, `id="record-body"`, notes)
	return saved
}

// change opens the dialog a button of SWE/fern's record asks for, fills it in and saves it.
func (m *mover) change(button string, set ...string) string {
	m.t.Helper()
	const at = "/leads?app=SWE%2Ffern"
	found := regexp.MustCompile(`id="` + regexp.QuoteMeta(button) + `"[^>]* hx-get="([^"]*)"`).FindStringSubmatch(m.get(at))
	if found == nil {
		m.t.Fatalf("the record has no %s", button)
	}
	dialog := m.get(strings.TrimPrefix(html.UnescapeString(found[1]), m.base))
	values := hiddenValues(dialog)
	for i := 0; i < len(set); i += 2 {
		values.Set(set[i], set[i+1])
	}
	target := regexp.MustCompile(`<form class="record-form[^>]* hx-post="([^"]*)"`).FindStringSubmatch(dialog)
	if target == nil {
		m.t.Fatalf("no form behind %s: %s", button, dialog)
	}
	return m.postFrom(at, strings.TrimPrefix(html.UnescapeString(target[1]), m.base), values)
}

// A date that is also the next step moves, ends and comes back with it. One taken off the
// record is kept in its history, because nothing recorded is ever deleted.
func TestADateAndTheNextStepMoveTogether(t *testing.T) {
	t.Parallel()
	m := moveStart(t, moveRecord{slug: "fern", company: "Fern", status: "Interviewing", lines: []string{`next_step: {at: 2026-12-03T10:30, what: "Phone screen"}`}})
	dates := func() (out []string) {
		events, err := m.other().ApplicationEvents("SWE/fern")
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range events {
			out = append(out, strings.TrimSpace(e.At+" "+e.Title+" "+e.Outcome))
		}
		return out
	}
	want := func(step string, events ...string) {
		t.Helper()
		if got := dates(); !slices.Equal(got, events) {
			t.Errorf("the dates are %q, want %q", got, events)
		}
		if step == "" {
			silent(t, m.meta("fern"), "next_step")
			return
		}
		says(t, m.meta("fern"), step)
	}

	// It starts as a next step alone, so moving it moves only that.
	page := m.change("move-next", "day", "2026-12-04", "time", "11:00")
	says(t, page, "Fern is now Fri 4 Dec at 11:00.")
	want("2026-12-04T11:00")
	says(t, m.undo(page), "Undone")
	want("2026-12-03T10:30")

	// Edited, it has more to keep than a day, and becomes an event.
	m.change("edit-next", "kind", "interview", "title", "Phone screen", "day", "2026-12-03", "time", "10:30", "place", "By phone")
	want("2026-12-03T10:30", "2026-12-03T10:30 Phone screen")
	page = m.change("move-1", "day", "2026-12-05", "time", "")
	want("2026-12-05", "2026-12-05 Phone screen")
	says(t, m.undo(page), "Undone")
	want("2026-12-03T10:30", "2026-12-03T10:30 Phone screen")

	// Taken off, it is an event added by mistake, and both come back.
	page = m.change("edit-1", "remove", "1")
	want("", "2026-12-03T10:30 Phone screen Added by mistake")
	silent(t, pane(t, m.get("/applications?app=SWE%2Ffern")), `id="move-1"`)
	says(t, pane(t, m.get("/applications?app=SWE%2Ffern")), "Phone screen. Added by mistake")
	says(t, m.undo(page), "Undone")
	want("2026-12-03T10:30", "2026-12-03T10:30 Phone screen")
}

func TestRecordHowItWent(t *testing.T) {
	t.Parallel()
	m := moveStart(t, moveRecord{slug: "fern", company: "Fern", status: "Interviewing", lines: []string{`next_step: {at: 2026-11-19T10:30, what: "Phone screen"}`}})
	record := m.get("/applications?app=SWE%2Ffern")
	says(t, record, "The interview has passed. How did it go?")
	says(t, m.change("do-record", "outcome", " "), "A few words are enough.")
	says(t, m.change("do-record", "outcome", "Good", "next_step", "Send samples"), "Say by when")
	says(t, m.change("do-record", "outcome", "Good", "by", "2026-11-25"), "Say what happens next.")
	page := m.change("do-record", "outcome", "They liked the demo.", "next_step", "Send samples", "by", "2026-11-25")
	says(t, page, "Recorded how it went: Phone screen.", "They liked the demo.")
	says(t, m.meta("fern"), `next_step: {at: 2026-11-25, what: "Send samples"}`)
	says(t, pane(t, m.get("/applications?app=SWE%2Ffern")), "Send samples.")
	says(t, m.undo(page), "Undone")
	says(t, m.meta("fern"), `what: "Phone screen"`)
	says(t, m.get("/applications?app=SWE%2Ffern"), "The interview has passed. How did it go?")
}

// A date at a time already taken says so before it is saved, and is not refused.
func TestADateSaysWhatItClashesWith(t *testing.T) {
	t.Parallel()
	m := moveStart(t,
		moveRecord{slug: "fern", company: "Fern", status: "Interviewing"},
		moveRecord{slug: "orbit", company: "Orbit", status: "Interviewing", lines: []string{`next_step: {at: 2026-12-03T10:30, what: "Panel"}`}})
	says(t, m.get("/record/event/clash?app=SWE%2Ffern&day=2026-12-03"), "→ Thu 3 Dec 2026", "Orbit")
	says(t, m.get("/record/event/clash?app=SWE%2Ffern&of=day&day=3+dec"), "→ Thu 3 Dec 2026", "Orbit")
	silent(t, m.get("/record/event/clash?app=SWE%2Ffern&day=2026-12-04"), "Orbit")
	silent(t, m.get("/record/event/clash?app=SWE%2Forbit&event=next&day=2026-12-03"), "Orbit")
}
