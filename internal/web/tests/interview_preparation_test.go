package web_test

import (
	"database/sql"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestDesktopInterviewPreparation(t *testing.T) {
	root := restartWorkspace(t)
	if err := store.MigrateApplications(root); err != nil {
		t.Fatal(err)
	}
	// Reopen a copy migrated before event preparation was added.
	db, err := sql.Open("sqlite", filepath.Join(root, "rolecall.sqlite"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec("DROP TABLE interview_preparation")
	if closeErr := db.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil {
		t.Fatal(err)
	}
	call := restartClient(t, migratedStore(t, root))
	first := call("save_application_event", map[string]any{
		"id": restartID, "event": map[string]any{"kind": "interview", "title": "Screening",
			"at": "2000-01-01", "notes": "Explain the release verification trade-offs."},
	})
	if first.IsError {
		t.Fatalf("save earlier round: %+v", first.Content)
	}
	second := call("save_application_event", map[string]any{
		"id": restartID, "event": map[string]any{"kind": "interview", "title": "Technical round", "at": "2099-12-30"},
	})
	if second.IsError {
		t.Fatalf("save second round: %+v", second.Content)
	}
	round := eventOutput[store.ApplicationEvent](t, second.StructuredContent)
	id := strconv.FormatInt(round.ID, 10)
	prep := map[string]any{"practice": []map[string]string{{
		"question": "How did you verify releases?", "example": "Built a release test harness.",
		"evidence": "Profile, release project", "rationale": "Owner-only note: practise the trade-offs.",
	}}}
	saved := call("save_interview_preparation", map[string]any{
		"id": restartID, "event_id": round.ID, "event_revision": round.Revision, "preparation": prep,
	})
	if saved.IsError {
		t.Fatalf("save preparation: %+v", saved.Content)
	}

	desktop := signedInMover(t, startWithStore(t, migratedStore(t, root)), root)
	const interviews = "/leads?app=SWE%2Ffern&tab=interviews"
	says(t, desktop.get(interviews), "Technical round", "Built a release test harness.",
		"Owner-only note: practise the trade-offs.", "Explain the release verification trade-offs.")
	const save = "/record/interviews/preparation"
	rejected := desktop.post(save, form("fern", "event_id", id, "revision", "1", "question", "Unsupported example?",
		"example", "I led incident reviews.", "gap", "No evidence for this."))
	says(t, rejected, "sourced example or an explicit evidence gap")
	savedInDesktop := desktop.post(save, form("fern", "event_id", id, "revision", "1", "question", "Have you led incident reviews?",
		"gap", "No Profile evidence for incident reviews.", "employer_questions", "How does the team handle incident follow-up?"))
	says(t, savedInDesktop, "Preparation saved.", "No Profile evidence for incident reviews.", "Built a release test harness.")

	rescheduled := desktop.post("/record/interviews", form("fern", "event_id", id, "revision", "1",
		"kind", "interview", "title", "Technical round", "date", "2099-12-31"))
	says(t, rescheduled, "2099-12-31", "No Profile evidence for incident reviews.")
	stale := desktop.post(save, form("fern", "event_id", id, "revision", "1",
		"question", "Stale practice question", "gap", "Missing detail."))
	says(t, stale, "event changed since it was read")
	result := call("list_interview_preparation", map[string]any{"id": restartID, "event_id": round.ID})
	if result.IsError {
		t.Fatalf("read preparation history: %+v", result.Content)
	}
	history := eventOutput[struct {
		Versions []store.InterviewPreparationVersion
	}](t, result.StructuredContent).Versions
	if len(history) != 2 || history[0].Practice[0].Gap != "No Profile evidence for incident reviews." ||
		history[1].Practice[0].Rationale != "Owner-only note: practise the trade-offs." || history[0].EventRevision != 1 {
		t.Fatalf("unexpected preparation history: %+v", history)
	}
	for _, route := range []string{"/profile", "/leads?app=SWE%2Ffern&tab=docs", "/leads?app=SWE%2Ffern&tab=jd"} {
		if strings.Contains(desktop.get(route), "Owner-only note") {
			t.Fatalf("private preparation visible at %s", route)
		}
	}
}
