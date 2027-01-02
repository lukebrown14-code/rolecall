package screens_test

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"path/filepath"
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
		page := desktop.get("/leads?app=SWE%2Ffern&tab=interviews")
		says(t, page, "First round", "Second round", "Take-home", "Asked about Go",
			"Sam Lee", "Jo Ng", "https://example.test/interview", "2026-12-23", "Pending", "Send the report")
		response := desktop.post("/record/interviews", form("fern", "event_id", secondRoundID, "revision", "1",
			"kind", "interview", "title", "Second round", "date", "2026-12-24", "time", "14:30",
			"place", "https://example.test/interview", "contacts", "Sam Lee\nJo Ng", "deadline_date", "2026-12-23",
			"outcome", "Pending", "next_step", "Send the report", "notes", "Bring a revised portfolio"))
		says(t, response, "2026-12-24T14:30", "Bring a revised portfolio", "Bring a portfolio", "First round", "Take-home")
		stale := desktop.post("/record/interviews", form("fern", "event_id", secondRoundID, "revision", "1",
			"kind", "interview", "title", "Old copy"))
		says(t, stale, "event changed since it was read", "Bring a revised portfolio")
		// What was typed stays in its form, and is not saved.
		says(t, stale, `value="Old copy"`, "data-draft")
		if strings.Contains(desktop.get("/leads?app=SWE%2Ffern&tab=interviews"), "Old copy") {
			t.Fatal("stale edit replaced the saved event")
		}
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
		says(t, desktop.get("/leads?app=SWE%2Ffern&tab=interviews"), "Previous revisions", "Bring a portfolio",
			"Bring a revised portfolio", "2026-12-24T14:30", "2026-12-22T10:00")
	})
}

// Drawing the events again without what was typed would lose it. An error leaves the form alone.
func TestEventsThatCannotBeSavedOrReadKeepTheForm(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	importWorkspace(t, root)
	desktop := signedInMover(t, startWithStore(t, migratedStore(t, root)), root)
	db, err := sql.Open("sqlite", filepath.Join(root, "rolecall.sqlite")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec("ALTER TABLE application_events RENAME TO events_out_of_reach")
	if closeErr := db.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil {
		t.Fatal(err)
	}
	for path, values := range map[string][]string{
		"/record/interviews": {"kind", "interview", "title", "Phone screen"},
		"/record/interviews/preparation": {"event_id", "1", "revision", "1", "question", "Why here?",
			"gap", "No evidence for this."},
	} {
		response := desktop.request(path, "", desktop.token, form("fern", values...))
		if response.Code != http.StatusInternalServerError || !strings.Contains(response.Body.String(), "Could not save") {
			t.Errorf("POST %s: got %d %q, want an error that leaves the form on the page", path, response.Code, response.Body)
		}
	}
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
	_, err = db.Exec("DROP TABLE application_event_revisions; DROP TABLE application_events; PRAGMA user_version=1")
	if closeErr := db.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil {
		t.Fatal(err)
	}
	desktop := signedInMover(t, startWithStore(t, migratedStore(t, root)), root)
	response := desktop.post("/record/interviews", form("fern", "kind", "interview", "title", "Phone screen",
		"date", "2026-12-24", "time", "09:30", "notes", "Prepare examples"))
	says(t, response, "Event saved.", "Phone screen", "Prepare examples")

	// Reopen an events-only workspace and verify the assessment upgrade preserves events.
	// The served app reads beside it, so wait for its turn.
	db, err = sql.Open("sqlite", filepath.Join(root, "rolecall.sqlite")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec("DROP TABLE application_assessments; PRAGMA user_version=1")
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
	says(t, reopened.get("/leads?app=SWE%2Ffern&tab=interviews"), "Phone screen", "Prepare examples")
}
