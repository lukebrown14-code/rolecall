package web_test

import (
	"html"
	"net/url"
	"regexp"
	"strings"
	"testing"
)

// The task strip's primary action, one for the Status the record is in, as the design's
// primaryAction has it (design/approved/index.html), less what needs an AI client.

var railPrimaryButton = regexp.MustCompile(`<button type="button" class="button-primary button-wide" id="(record-[a-z-]+)"`)

// primariesIn are the ids of the filled task buttons the pane draws.
func primariesIn(t *testing.T, page string) []string {
	t.Helper()
	var ids []string
	for _, m := range railPrimaryButton.FindAllStringSubmatch(pane(t, page), -1) {
		ids = append(ids, m[1])
	}
	return ids
}

func railWorkspace(t *testing.T) (signed, string) {
	t.Helper()
	covered := map[string]string{"attached/resume/Sam.pdf": "x", "attached/cover-letter/Let.pdf": "y"}
	step := "next_step: {at: 2026-11-20T10:00, what: \"Phone screen\"}\nfollowed_up: 2026-10-30\n"
	root := workspaceWith(t,
		record{"SWE/lead", bulkMeta("Lead", "Lumen"), nil},
		record{"SWE/draft", bulkMeta("Draft", "Draftco"), covered},
		record{"SWE/due", bulkMeta("Applied", "Duecorp"), nil},
		record{"SWE/booked", step + bulkMeta("Applied", "Bookedco"), nil},
		record{"SWE/unbooked", "followed_up: 2026-10-30\n" + bulkMeta("Offer", "Offerco"), nil},
		record{"SWE/interview", "followed_up: 2026-10-30\n" + bulkMeta("Interviewing", "Interco"), nil},
		record{"SWE/rejected", bulkMeta("Rejected", "Nopeco"), nil},
		record{"SWE/dismissed", bulkMeta("Dismissed", "Gone"), nil})
	return startLists(t, root), root
}

func TestRailPrimaryForALeadReadsThenStartsTheDraft(t *testing.T) {
	t.Parallel()
	s, root := railWorkspace(t)

	// Overview: read the opportunity first. It goes to the JD tab and writes nothing.
	page := s.get("/leads?app=SWE%2Flead", "")
	if got := primariesIn(t, page); len(got) != 1 || got[0] != "record-review" {
		t.Fatalf("the Overview of a Lead has %v, want record-review", got)
	}
	says(t, pane(t, page), "Review opportunity →")
	jd := address(t, pane(t, page), "hx-get", "tab=jd")
	if res, tab := s.fetch(jd); res.StatusCode != 200 || !strings.Contains(tab, `id="tab-jd" aria-pressed="true"`) {
		t.Errorf("Review opportunity does not open the JD tab: %d", res.StatusCode)
	}

	// On the JD or Fit tab it is Start draft, which opens the Move dialog at Draft.
	for _, tab := range []string{"jd", "fit"} {
		page := s.get("/leads?app=SWE%2Flead&tab="+tab, "")
		if got := primariesIn(t, page); len(got) != 1 || got[0] != "record-start-draft" {
			t.Fatalf("the %s tab of a Lead has %v, want record-start-draft", tab, got)
		}
		says(t, pane(t, page), "Start draft →", `to=Draft`)
	}
	dialog := s.get("/move?app=SWE%2Flead&to=Draft", "")
	says(t, dialog, "Move Lumen", "Move to Draft", ">Draft</span>")
	silent(t, dialog, ">Preparing</span>")
	if got := lastStatus(t, root, "SWE/lead"); got != "Lead" {
		t.Fatalf("opening the dialog moved the Lead to %s", got)
	}

	// Confirming it is the ordinary move: one new Status line, the Lead's own history kept.
	seen := seenValue(t, dialog)
	s.form(address(t, dialog, "hx-post", "/move"), url.Values{"app": {"SWE/lead"}, "seen": {seen}, "to": {"Draft"}})
	if got := lastStatus(t, root, "SWE/lead"); got != "Draft" {
		t.Errorf("Start draft left the Lead at %s", got)
	}
}

func seenValue(t *testing.T, dialog string) string {
	t.Helper()
	m := regexp.MustCompile(`name="seen" value="([^"]*)"`).FindStringSubmatch(dialog)
	if m == nil {
		t.Fatal("the Move dialog carries no seen value")
	}
	return html.UnescapeString(m[1])
}

func TestRailPrimaryForASentApplicationIsTheNextStep(t *testing.T) {
	t.Parallel()
	s, _ := railWorkspace(t)
	for _, c := range []struct{ at, id, label string }{
		{"/pipeline?app=SWE%2Fbooked", "record-next-step", "Edit next step"},
		{"/pipeline?app=SWE%2Funbooked", "record-next-step", "Add next step"},
	} {
		page := s.get(c.at, "")
		if got := primariesIn(t, page); len(got) != 1 || got[0] != c.id {
			t.Errorf("%s has %v, want %s", c.at, got, c.id)
		}
		says(t, pane(t, page), ">"+c.label+"<", "edit?app=", "focus=next_step_at")
	}
	// The button opens Edit on the When field, which is the field that saves it.
	dialog := s.get("/edit?app=SWE%2Funbooked&focus=next_step_at", "")
	says(t, dialog, `id="edit-next_step_at"`, "autofocus")
}

func TestRailKeepsTheFollowUpAndIveAppliedWhereTheyWere(t *testing.T) {
	t.Parallel()
	s, _ := railWorkspace(t)

	// Due: the follow-up is the one primary; there is no second filled button beside it.
	page := s.get("/pipeline?app=SWE%2Fdue", "")
	if got := primariesIn(t, page); len(got) != 0 {
		t.Errorf("a due follow-up gains %v beside Record follow-up", got)
	}
	says(t, pane(t, page), `id="record-followed-up"`, "button-primary button-wide", "Record follow-up")

	// Not due: the next step is primary and the follow-up stays as the quieter button.
	page = s.get("/pipeline?app=SWE%2Fbooked", "")
	says(t, pane(t, page), `id="record-followed-up"`, "button-outline button-wide")

	// A covered Draft has a single I’ve applied action.
	page = s.get("/drafts?app=SWE%2Fdraft", "")
	says(t, pane(t, page), `id="record-applied"`, "I’ve applied", "to=Applied")
	if got := primariesIn(t, page); len(got) != 1 || got[0] != "record-applied" {
		t.Errorf("a Draft has %v, want only record-applied", got)
	}
}

func TestRailPrimaryForAClosedOrDismissedRecordChangesItsStatus(t *testing.T) {
	t.Parallel()
	s, _ := railWorkspace(t)
	for _, c := range []struct{ at, id, label string }{
		{"/pipeline?app=SWE%2Frejected&view=closed", "record-change-status", "Change status"},
		{"/leads?app=SWE%2Fdismissed&view=dismissed", "record-restore", "Restore lead"},
	} {
		page := s.get(c.at, "")
		if got := primariesIn(t, page); len(got) != 1 || got[0] != c.id {
			t.Errorf("%s has %v, want %s", c.at, got, c.id)
			continue
		}
		says(t, pane(t, page), ">"+c.label+"<", "/move?app=")
		if strings.Contains(pane(t, page), "to=") && c.id == "record-restore" {
			t.Errorf("Restore lead chooses a target for the Owner")
		}
	}
}

// What would need the AI client is not offered: an Interviewing record has no primary of its
// own, and no record offers Build or Prepare for interview.
func TestRailOmitsWhatNeedsAnAIClient(t *testing.T) {
	t.Parallel()
	s, _ := railWorkspace(t)
	page := s.get("/pipeline?app=SWE%2Finterview", "")
	if got := primariesIn(t, page); len(got) != 0 {
		t.Errorf("an Interviewing record has %v", got)
	}
	for _, at := range []string{"/pipeline?app=SWE%2Finterview", "/leads?app=SWE%2Flead", "/drafts?app=SWE%2Fdraft"} {
		for _, banned := range []string{"Prepare for interview", "Build"} {
			if strings.Contains(pane(t, s.get(at, "")), banned) {
				t.Errorf("%s offers %q", at, banned)
			}
		}
	}
}

func TestTaskStaysAboveReadingTabs(t *testing.T) {
	s, _ := railWorkspace(t)
	for _, tab := range []string{"overview", "activity"} {
		record := pane(t, s.get("/pipeline?app=SWE%2Fdue&tab="+tab, ""))
		task := between(t, record, `<section class="record-task"`, "</section>")
		says(t, task, "Follow up with the hiring team", "Record the follow-up after", `id="record-followed-up"`, "data-row-focus")
		if strings.Count(record, "Follow up with") != 1 || strings.Index(record, task) > strings.Index(record, `class="reading"`) {
			t.Error("expected a single follow-up instruction before the reading column")
		}
	}
	record := pane(t, s.get("/drafts?app=SWE%2Fdraft", ""))
	task := between(t, record, `<section class="record-task"`, "</section>")
	says(t, task, "Submit outside Rolecall", `id="record-applied"`)
	if strings.Contains(task, "Packet ready") || strings.Count(record, `id="record-applied"`) != 1 {
		t.Error("attachments allow recording a submission but do not confer built readiness")
	}
}

func TestDraftWithoutResumeShowsWhatIsMissing(t *testing.T) {
	root := workspaceWith(t, record{"SWE/pending", bulkMeta("Draft", "Fictional Employer"), map[string]string{"attached/cover-letter/Letter.pdf": "letter"}})
	s := startLists(t, root)
	record := pane(t, s.get("/drafts", ""))
	task := between(t, record, `<section class="record-task"`, "</section>")
	says(t, task, "Resume needed", `href="#attach-resume" data-attach-target data-row-focus>Go to resume`)
	says(t, record, `id="attach-resume"`, `aria-label="Attach Resume"`)
	silent(t, task, "Packet ready", `id="record-applied"`, "Go to cover letter")
}
