package screens_test

import (
	"maps"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"golang.org/x/net/html"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// formIn is what a browser would send from the form in page that posts to an address holding
// action, and that address.
func formIn(t *testing.T, page, action string) (fields url.Values, to string) {
	t.Helper()
	doc, err := html.Parse(strings.NewReader(page))
	if err != nil {
		t.Fatal(err)
	}
	attr := func(n *html.Node, key string) (string, bool) {
		for _, a := range n.Attr {
			if a.Key == key {
				return a.Val, true
			}
		}
		return "", false
	}
	var form *html.Node
	for n := range doc.Descendants() {
		if post, _ := attr(n, "hx-post"); n.Data == "form" && strings.Contains(post, action) {
			form, to = n, post
			break
		}
	}
	if form == nil {
		t.Fatalf("no form posts to %s in:\n%s", action, page)
	}
	fields = url.Values{}
	for n := range form.Descendants() {
		name, named := attr(n, "name")
		if !named {
			continue
		}
		switch n.Data {
		case "input":
			kind, _ := attr(n, "type")
			_, checked := attr(n, "checked")
			value, _ := attr(n, "value")
			if kind != "checkbox" && kind != "radio" || checked {
				fields.Add(name, value)
			}
		case "textarea":
			var text strings.Builder
			for c := range n.ChildNodes() {
				text.WriteString(c.Data)
			}
			fields.Add(name, text.String())
		case "select":
			chosen, first := "", true
			for c := range n.Descendants() {
				if c.Data != "option" {
					continue
				}
				value, _ := attr(c, "value")
				if _, ok := attr(c, "selected"); ok || first {
					chosen, first = value, false
				}
			}
			fields.Add(name, chosen)
		}
	}
	return fields, to
}

// comesBack checks that the form page draws again holds every field just as it was sent.
// except are the fields that say what the form was drawn from, which a refusal may bring up
// to date.
func comesBack(t *testing.T, page, action string, sent url.Values, except ...string) {
	t.Helper()
	got, _ := formIn(t, page, action)
	for _, name := range slices.Sorted(maps.Keys(sent)) {
		if !slices.Contains(except, name) && !slices.Equal(got[name], sent[name]) {
			t.Errorf("%s: %s came back as %q, want %q", action, name, got[name], sent[name])
		}
	}
}

// staysOnThePage checks a refusal that draws nothing, so that the page keeps the form.
func staysOnThePage(t *testing.T, m *mover, target string, sent url.Values, says string) {
	t.Helper()
	if w := m.request(target, "", m.token, sent); w.Code < 400 || !strings.Contains(w.Body.String(), says) {
		t.Errorf("POST %s: got %d %q, want an error that says %q", target, w.Code, w.Body, says)
	}
}

// What is typed starts with a blank line, which HTML drops from a textarea, and has spaces a
// save would trim.
const typedText = "\n  First line\n\nLast line  "

func TestRefusedRecordFormsKeepEveryField(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	importWorkspace(t, root)
	m := signedInMover(t, startWithStore(t, migratedStore(t, root)), root)
	const events, preparation = "/record/interviews", "/record/interviews/preparation"
	typed := func(extra ...string) url.Values {
		return form("fern", append([]string{"event_id", "0", "revision", "0", "kind", "assessment", "title", " Phone screen ",
			"date", "", "time", "10:30", "deadline_date", "", "deadline_time", "17:45", "place", "Room 4 ", "contacts", typedText,
			"notes", typedText, "outcome", "Pending ", "next_step", "Send the report "}, extra...)...)
	}
	for name, sent := range map[string]url.Values{
		"times without dates":   typed(),
		"a deadline time alone": typed("date", "2026-12-24"),
		"a time alone":          typed("deadline_date", "2026-12-23"),
		"no title":              typed("title", "", "date", "2026-12-24", "deadline_date", "2026-12-23"),
		"an event that is gone": typed("event_id", "99", "revision", "1", "date", "2026-12-24", "deadline_date", "2026-12-23"),
	} {
		t.Run(name, func(t *testing.T) {
			page := m.post(events, sent)
			if sent.Get("event_id") == "99" {
				page = page[strings.Index(page, "<h2>Not saved</h2>"):]
			}
			comesBack(t, page, events, sent)
			says(t, page, "data-draft")
		})
	}

	saved := typed("title", "Technical round", "date", "2099-12-24", "deadline_date", "2099-12-23", "kind", "interview")
	page := m.post(events, saved)
	says(t, page, "Event saved.", "2099-12-24T10:30", "2099-12-23T17:45")
	_, page, _ = strings.Cut(page, `<article class="application-event" id="application-event-`)
	drawn, _ := formIn(t, page, events)
	for name, want := range map[string]string{"date": "2099-12-24", "time": "10:30", "deadline_date": "2099-12-23", "deadline_time": "17:45"} {
		if drawn.Get(name) != want {
			t.Errorf("the saved event's %s is %q, want %q", name, drawn.Get(name), want)
		}
	}
	id, _, _ := strings.Cut(page, `"`)
	// One that is there already is refused with its own fields, not the saved ones.
	edited := typed("event_id", id, "revision", drawn.Get("revision"))
	_, page, _ = strings.Cut(m.post(events, edited), `<article class="application-event" id="application-event-`)
	comesBack(t, page, events, edited)

	prep := form("fern", "event_id", id, "revision", drawn.Get("revision"), "question", typedText, "example", typedText,
		"evidence", "", "gap", "", "rationale", typedText, "employer_questions", typedText)
	comesBack(t, m.post(preparation, prep), preparation, prep)

	interest := form("fern", "was", "High", "owner_interest", "Low")
	comesBack(t, m.post("/record/interest", interest), "/record/interest", interest, "was")

	note := url.Values{"was": {"another"}, "note": {typedText}}
	comesBack(t, m.post("/record/note?app=SWE%2Ffern", note), "/record/note", note, "was")
}

func TestRefusedMoveKeepsEveryField(t *testing.T) {
	t.Parallel()
	m := moveStart(t, moveRecord{slug: "draft", company: "Relay", status: "Draft"},
		moveRecord{slug: "closed", company: "Hooli", status: "Interviewing"})
	// Nothing is booked any more, and the new date cannot be read.
	sent := m.shown("draft", "to", "Applied", "force", "1", "application_id", " REQ-42 ", "plan", "reschedule", "new_at", "soonish", "new_what", " Decision ")
	comesBack(t, m.post("/move", sent), "/move", sent)
	sent = m.shown("closed", "to", "Rejected", "close_reason_seen", "", "close_reason", " In my own words ", "plan", "reschedule", "new_at", "soonish", "new_what", "Call")
	comesBack(t, m.post("/move", sent), "/move", sent)

	// A move with nothing left to do closes the dialog, but not over typed text.
	sent = m.shown("closed", "to", "Rejected", "close_reason_seen", "", "close_reason", "In my own words")
	says(t, m.move("closed", "Withdrawn"), "Moved to Withdrawn")
	staysOnThePage(t, m, "/move", sent, "Not moved · changed to Withdrawn elsewhere")
	sent.Set("to", "Withdrawn")
	staysOnThePage(t, m, "/move", sent, "Already Withdrawn")
	sent.Set("app", "SWE/never-there")
	staysOnThePage(t, m, "/move", sent, "not in this Workspace")
}

func TestRefusedEditKeepsEveryField(t *testing.T) {
	t.Parallel()
	closed := strings.Replace(editMeta, "  - {status: Applied, at: 2026-10-02T00:00:00Z}", "  - {status: Rejected, at: 2026-10-02T00:00:00Z}", 1)
	m := editStart(t, closed)
	e := m.edit("acme").set("title", " Staff Engineer ", "closes", "someday", "pay_min", "lots", "fit", "Good", "close_reason", "salary", "jd", typedText)
	e.person(0, "role", " Lead recruiter ")
	comesBack(t, m.post(e.action, e.form), "/edit?", e.form)

	// Reopened meanwhile, and its ad cannot be read now.
	says(t, m.move("acme", "Interviewing", "plan", "keep", "booked", "2026-12-03T10:30 Phone screen"), "Moved to Interviewing")
	e.set("jd", "A new ad")
	put(t, filepath.Join(m.folder("acme"), "jd.md"), strings.Repeat("A long ad.\n", 20_000))
	page := m.post(e.action, e.form)
	comesBack(t, page, "/edit?", e.form)
	says(t, page, "too large to edit here")

	staysOnThePage(t, m, strings.Replace(e.action, "acme", "never-there", 1), e.form, "not in this Workspace")
	e.set("title", strings.Repeat("x", 1<<21))
	staysOnThePage(t, m, e.action, e.form, "too much text")
}

func TestRefusedAddKeepsEveryField(t *testing.T) {
	t.Parallel()
	r, cookie, _ := addServerAfter(t, addWS, withLumen)
	token := addToken(t, r, cookie)
	nonce, _ := addDialog(t, r, cookie)
	sent := validAdd()
	for name, value := range map[string]string{"nonce": nonce, "title": " Cloud Engineer ", "location": " Hobart ", "jd": typedText} {
		sent.Set(name, value)
	}
	post := func() string { return body(t, addPost(r, cookie, token, "/leads/add", sent)) }
	page := post()
	says(t, page, "looks like this one")
	comesBack(t, page, "/leads/add", sent)
	sent.Set("override", "1")
	for name, value := range map[string]string{"closes": "someday", "track": "Gone", "url": "not a link"} {
		sent.Set(name, value)
	}
	comesBack(t, post(), "/leads/add", sent)
	comesBack(t, body(t, addPost(r, cookie, token, "/leads/add/fetch", sent)), "/leads/add", sent)

	sent.Set("jd", strings.Repeat("x", 1<<21))
	for _, target := range []string{"/leads/add", "/leads/add/fetch"} {
		if res := addPost(r, cookie, token, target, sent); res.StatusCode != http.StatusRequestEntityTooLarge {
			t.Errorf("POST %s: an ad that is too large got %d, which draws the form empty", target, res.StatusCode)
		}
	}
}

func TestRefusedSettingsFormsKeepEveryField(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	rev := hiddenValue(t, s.get("/settings/source/new"), "rev")
	for _, c := range []struct {
		target string
		sent   url.Values
	}{
		{"/settings/source/save", url.Values{"old": {""}, "rev": {rev}, "name": {" Board "}, "platform": {" nowhere "}, "targets": {"one,, two ;"},
			"url": {" https://example.test/jobs "}, "type": {"api"}, "kind": {""}, "access": {store.SourceAccess[len(store.SourceAccess)-1]}}},
		{"/settings/track/add", url.Values{"name": {" SWE "}}},
		{"/settings/track/rename", url.Values{"old": {"SWE"}, "name": {" a/b "}}},
		{"/settings/track/role", url.Values{"name": {"SWE"}, "role_id": {" my role "}, "category": {" Data "}, "titles": {"\nEngineer\n\n Analyst "},
			"terms": {typedText}, "evidence": {" None "}, "gaps": {" "}, "priority": {"stretch"}}},
		{"/settings/track/positioning", url.Values{"name": {"SWE"}, "rev": {"99"}, "emphasis": {typedText}, "tone": {" Plain "}, "restrictions": {typedText}}},
	} {
		comesBack(t, s.post(c.target, c.sent), c.target, c.sent)
		c.sent.Set("name", strings.Repeat("x", 1<<21))
		if w := s.answer(s.request(c.target, c.sent)); w.Code != http.StatusRequestEntityTooLarge {
			t.Errorf("POST %s: a form that is too large got %d, which draws it empty", c.target, w.Code)
		}
	}
	gone := s.answer(s.request("/settings/track/rename", url.Values{"old": {"Gone"}, "name": {"Typed"}}))
	if gone.Code != http.StatusConflict {
		t.Errorf("renaming a Track that is gone got %d, which closes the dialog", gone.Code)
	}
}
