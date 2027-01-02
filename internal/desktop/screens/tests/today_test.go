package screens_test

import (
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// todayStart opens Today on moveNow, Friday 20 November 2026 at 9:00.
func todayStart(t *testing.T, records ...moveRecord) (*mover, string) {
	t.Helper()
	m := moveStart(t, records...)
	return m, m.get("/today")
}

// sentenceIn is the day's sentence without its links.
func sentenceIn(t *testing.T, page string) string {
	t.Helper()
	out := between(t, page, `<p class="day-line">`, "</p>")
	for {
		before, rest, found := strings.Cut(out, "<")
		if !found {
			return out
		}
		_, after, _ := strings.Cut(rest, ">")
		out = before + after
	}
}

func TestTodaySaysTheDayInASentence(t *testing.T) {
	t.Parallel()
	closes := func(slug, company, on string) moveRecord {
		return moveRecord{slug: slug, company: company, status: "Lead", lines: []string{"closes: " + on}}
	}
	step := func(slug, company, status, at string) moveRecord {
		return moveRecord{slug: slug, company: company, status: status, lines: []string{"next_step: {at: " + at + `, what: "Call"}`, "followed_up: 2026-11-19"}}
	}
	for name, tc := range map[string]struct {
		records []moveRecord
		want    string
	}{
		"nothing": {[]moveRecord{{slug: "a", company: "Acme", status: "Lead"}}, "Nothing is booked today."},
		"next":    {[]moveRecord{closes("a", "Acme", "2026-11-23")}, "Nothing is booked today. Next is Acme, in 3 days."},
		"one":     {[]moveRecord{closes("a", "Acme", "2026-11-20")}, "Acme closes today."},
		"two":     {[]moveRecord{closes("a", "Acme", "2026-11-20"), closes("b", "Globex", "2026-11-20")}, "Acme and Globex close today."},
		"many": {[]moveRecord{closes("a", "Acme", "2026-11-20"), closes("b", "Globex", "2026-11-20"), closes("c", "Hooli", "2026-11-20")},
			"Three ads close today."},
		"an interview and many ads": {[]moveRecord{step("z", "Initech", "Interviewing", "2026-11-20T15:00"),
			closes("a", "Acme", "2026-11-20"), closes("b", "Globex", "2026-11-20"), closes("c", "Hooli", "2026-11-20")},
			"Initech at 15:00, and three ads close today."},
		"an offer":       {[]moveRecord{step("a", "Acme", "Offer", "2026-11-23")}, "Nothing is booked today. Next is Acme, in 3 days. Acme needs your reply by Monday."},
		"only an answer": {[]moveRecord{step("a", "Acme", "Offer", "2026-11-20")}, "Acme needs your reply today."},
		"a follow-up":    {[]moveRecord{{slug: "a", company: "Acme", status: "Applied"}}, "Nothing is booked today. One follow-up is due."},
		"all over":       {[]moveRecord{step("a", "Acme", "Interviewing", "2026-11-20T06:00")}, "Nothing else is booked today."},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, page := todayStart(t, tc.records...)
			if got := sentenceIn(t, page); got != tc.want {
				t.Errorf("the day reads %q, want %q", got, tc.want)
			}
		})
	}
}

// What is due today leads; the rest of the week is under it, and ads that closed are folded.
func TestTodayPutsEachDateInItsPlace(t *testing.T) {
	t.Parallel()
	lead := func(slug, on string) moveRecord {
		return moveRecord{slug: slug, company: slug + " Ltd", status: "Lead", lines: []string{"closes: " + on}}
	}
	_, page := todayStart(t, lead("due", "2026-11-20"), lead("soon", "2026-11-21"), lead("week", "2026-11-24"),
		lead("after", "2026-12-20"), lead("gone", "2026-11-10"),
		moveRecord{slug: "call", company: "Call Ltd", status: "Interviewing",
			lines: []string{`next_step: {at: 2026-11-20T15:00, what: "First call"}`, "contacts:\n  - {name: \"Ada Example\", role: \"Recruiter\"}"}},
		moveRecord{slug: "slipped", company: "Slipped Ltd", status: "Applied",
			lines: []string{`next_step: {at: 2026-11-18, what: "Send the task"}`}})
	says(t, page, "<h1>Friday 20 November</h1>", `One more date after Thu 26 Nov`)
	today := between(t, page, `id="due" tabindex`, "</section>")
	says(t, today, `<strong class="stroke">15:00</strong><span>in 6 h</span>`, "First call", "With Ada", ">Prepare</a>", "due Ltd", ">Shortlist</button>")
	if strings.Count(today, `class="stroke"`) != 1 {
		t.Error("only the next thing to happen takes the highlighter")
	}
	for id, company := range map[string]string{"tomorrow": "soon Ltd", "week": "week Ltd", "late": "Slipped Ltd"} {
		says(t, between(t, page, `<section class="day-group" id="`+id+`"`, "</section>"), company)
	}
	says(t, between(t, page, `id="missed"`, "</details>"), "gone Ltd", "One ad closed before you applied")
	says(t, between(t, page, `class="due-count"`, "</a>"), "<sup>3<") // the call, the ad and what slipped
}

// Today's rows change the Application where they stand.
func TestTodayRowsAreDoneInPlace(t *testing.T) {
	t.Parallel()
	m, page := todayStart(t,
		moveRecord{slug: "ad", company: "Globex", status: "Lead", lines: []string{"closes: 2026-11-20"}},
		moveRecord{slug: "gone", company: "Hooli", status: "Lead", lines: []string{"closes: 2026-11-10"}},
		moveRecord{slug: "sent", company: "Acme", status: "Applied"})
	press := func(page, button string) string {
		t.Helper()
		_, rest, found := strings.Cut(page, `<button id="`+button+`"`)
		if !found {
			t.Fatalf("no button %s", button)
		}
		before := page[:len(page)-len(rest)]
		fields := before[strings.LastIndex(before, "<form "):]
		target := strings.TrimPrefix(between(t, fields, `hx-post="`, `"`), m.base)
		return m.postFrom("/today", target, formOf(t, fields))
	}
	page = press(page, "do-dated-5-SWE/ad")
	m.wantHistory("ad", "Lead", "Shortlisted")
	says(t, between(t, page, `<li id="dated-5-SWE/ad"`, "</li>"), "Shortlisted.", "autofocus>Undo")

	page = press(page, "dismiss-dated-5-SWE/gone")
	m.wantHistory("gone", "Lead", "Dismissed")
	says(t, page, `id="missed" tabindex="-1" open`)
	says(t, between(t, page, `<li id="dated-5-SWE/gone"`, "</li>"), "Dismissed.", "autofocus>Undo")
	// Undo takes back the last change only, so the earlier row keeps its tick without one.
	silent(t, between(t, page, `<li id="dated-5-SWE/ad"`, "</li>"), "Undo")

	page = press(page, "quiet-follow-SWE/sent")
	m.wantHistory("sent", "Lead", "Applied", "Rejected")
	says(t, between(t, page, `<li id="follow-SWE/sent"`, "</li>"), "Closed. No reply.", "autofocus>Undo")
	m.postFrom("/today", "/undo?n="+undoSeq(t, page), nil)
	m.wantHistory("sent", "Lead", "Applied", "Rejected", "Applied")
}

// An interview saved on the record is on Today until it is written up.
func TestTodayFollowsSavedEvents(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	ready := filepath.Join(root, "jobs/SWE/ready")
	put(t, filepath.Join(ready, "meta.yml"), "schema: 1\nresume_only: true\n"+draftMeta)
	put(t, filepath.Join(ready, "resume.md"), "# Fictional resume")
	put(t, filepath.Join(ready, "out/Ada Resume Role.pdf"), "%PDF-1.4\n%%EOF\n")
	workspace := openProduction(t, root)
	now := func() time.Time { return time.Date(2026, 11, 1, 9, 0, 0, 0, time.FixedZone("Owner", 11*60*60)) }
	event, err := workspace.SaveApplicationEvent(restartID, 0, 0, store.EventDetails{
		Kind: "interview", Title: "Boundary interview", At: "2026-11-07T15:00",
	})
	if err != nil {
		t.Fatal(err)
	}
	m := signedInMover(t, startWithStore(t, workspace, screens.WithClock(now)), root)
	page := m.get("/today")
	says(t, between(t, page, `id="week"`, "</section>"), "Saturday 7", "15:00", "Boundary interview")
	says(t, between(t, page, `id="ready-heading"`, "</section>"), "The resume is ready. Closes Thu 5 Nov")
	save := func(revision, date, outcome string) string {
		t.Helper()
		says(t, m.post("/record/interviews", form("fern", "event_id", strconv.FormatInt(event.ID, 10),
			"revision", revision, "kind", "interview", "title", "Boundary interview", "date", date, "outcome", outcome)), "Event saved")
		return m.get("/today")
	}
	page = save("1", "2026-11-08", "")
	silent(t, page, "Boundary interview")
	says(t, page, "One more date after Sat 7 Nov")
	says(t, save("2", "2026-11-01", ""), "Boundary interview", "tab=interviews#application-event-")
	silent(t, save("3", "2026-11-01", "Completed"), "Boundary interview")
}
