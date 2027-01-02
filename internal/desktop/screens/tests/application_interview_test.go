package screens_test

import (
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestDesktopInterviewPreparation(t *testing.T) {
	t.Parallel()
	productionWorkspaces(t, checkInterviewPreparation)
}

func checkInterviewPreparation(t *testing.T, root string, upgrade bool) {
	if upgrade {
		downgradeWorkspace(t, root)
	}
	call := restartClient(t, openProduction(t, root))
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

	desktop := signedInMover(t, startWithStore(t, openProduction(t, root)), root)
	brief := "/leads?app=SWE%2Ffern&brief=" + id
	page := desktop.get(brief)
	says(t, page, "Technical round", "How did you verify releases?", "Built a release test harness.", "From your Profile, release project",
		"Private: Owner-only note: practise the trade-offs.", "Wednesday 30 December 2099")

	// ask works the briefing's dialog for one question, n, or for a new one.
	ask := func(n string, set ...string) string {
		t.Helper()
		target := "/record/practice?app=SWE%2Ffern&event=" + id
		if n != "" {
			target += "&n=" + n
		}
		values := hiddenValues(desktop.get(target))
		for i := 0; i < len(set); i += 2 {
			values.Set(set[i], set[i+1])
		}
		return desktop.postFrom(brief, target, values)
	}
	says(t, ask("", "question", ""), "Write the question.")
	says(t, ask("", "question", "Led incidents?", "example", "I led them.", "gap", "No evidence."), "Keep either the example or the gap.")
	added := ask("", "question", "Have you led incident reviews?", "gap", "No Profile evidence for incident reviews.")
	says(t, added, "Question added.", "Have you led incident reviews?", "A gap.", "Built a release test harness.")
	says(t, desktop.undo(added), "Undone")
	silent(t, desktop.get(brief), ">Have you led incident reviews?</h3>")
	ask("", "question", "Have you led incident reviews?", "gap", "No Profile evidence for incident reviews.")

	// What to ask them is saved beside it, and a page a version behind changes nothing.
	asked := func(page string) url.Values { return hiddenValues(between(t, page, `id="ask-form"`, `</form>`)) }
	before := asked(desktop.get(brief))
	before.Set("question", "How does the team handle incident follow-up?")
	target := "/record/ask?app=SWE%2Ffern&event=" + id
	says(t, desktop.postFrom(brief, target, before), "Question to ask added.", "How does the team handle incident follow-up?")
	before.Set("question", "A stale question")
	says(t, desktop.postFrom(brief, target, before), "The briefing changed since you opened this.", `value="A stale question"`)

	// Another day keeps the briefing.
	when := "/record/event/when?app=SWE%2Ffern&event=" + id
	values := hiddenValues(desktop.get(when))
	values.Set("day", "2099-12-31")
	says(t, desktop.postFrom(brief, when, values), "Thursday 31 December 2099", "No Profile evidence for incident reviews.")

	result := call("list_interview_preparation", map[string]any{"id": restartID, "event_id": round.ID})
	if result.IsError {
		t.Fatalf("read preparation history: %+v", result.Content)
	}
	history := eventOutput[struct {
		Versions []store.InterviewPreparationVersion
	}](t, result.StructuredContent).Versions
	// Every save is kept: the AI client's, the one undone, its Undo, the one that stayed and the
	// question to ask.
	if len(history) != 5 || len(history[0].Practice) != 2 || history[0].Practice[1].Gap != "No Profile evidence for incident reviews." ||
		len(history[0].QuestionsForEmployer) != 1 || len(history[4].Practice) != 1 || history[4].Practice[0].Rationale != "Owner-only note: practise the trade-offs." {
		t.Fatalf("unexpected preparation history: %+v", history)
	}
	for _, route := range []string{"/profile", "/leads?app=SWE%2Ffern", "/today"} {
		if strings.Contains(desktop.get(route), "Owner-only note") {
			t.Fatalf("private preparation visible at %s", route)
		}
	}
}
