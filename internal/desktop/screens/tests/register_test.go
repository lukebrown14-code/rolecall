package screens_test

import (
	"fmt"
	"html"
	"net/http"
	"net/url"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The lists of work (register.go): Preparing, Waiting to hear, Interviews & offers, and All
// applications with its Closed tab. These tests run on moveNow, Fri 20 Nov 2026.

// since is a whole meta.yml that reached each Status on its day, "Applied 2026-11-01".
func since(company string, statuses ...string) string {
	out := "schema: 1\ntitle: Engineer\ncompany: " + company + "\ntrack: SWE\nstatus_log:\n"
	for _, s := range statuses {
		status, at, _ := strings.Cut(s, " ")
		out += "  - {status: " + status + ", at: " + at + "T02:00:00Z}\n"
	}
	return out
}

func rowsOf(t *testing.T, page string) []string {
	t.Helper()
	rows, _ := listed(t, page)
	return rows
}

func wantRows(t *testing.T, page string, slugs ...string) {
	t.Helper()
	var want []string
	for _, slug := range slugs {
		want = append(want, "SWE/"+slug)
	}
	if got := rowsOf(t, page); !slices.Equal(got, want) {
		t.Errorf("rows %v, want %v", got, want)
	}
}

var listLine = regexp.MustCompile(`(?s)<p class="list-line">(.*?)</p>`)

// lineOf is the sentence at the top of a list.
func lineOf(t *testing.T, page string) string {
	t.Helper()
	m := listLine.FindStringSubmatch(page)
	if m == nil {
		return ""
	}
	return strings.Join(strings.Fields(html.UnescapeString(regexp.MustCompile(`<[^>]*>`).ReplaceAllString(m[1], ""))), " ")
}

// as is a page asked for by htmx.
func (m *mover) as(target, part string) string {
	m.t.Helper()
	res := m.send(http.MethodGet, target, func(q *http.Request) {
		q.AddCookie(m.cookie)
		q.Header.Set("HX-Request", "true")
		q.Header.Set("HX-Target", part)
	})
	return body(m.t, res)
}

func TestEachStatusIsOnItsList(t *testing.T) {
	t.Parallel()
	var records []moveRecord
	for _, s := range []string{"Lead", "Shortlisted", "Draft", "Applied", "Interviewing", "Offer", "Rejected", "Withdrawn", "Dismissed"} {
		records = append(records, moveRecord{slug: strings.ToLower(s), company: s + " Example", meta: since(s+" Example", "Lead 2026-11-01", s+" 2026-11-18")})
	}
	m := moveStart(t, records...)
	wantRows(t, m.get("/preparing?sort=role"), "draft", "shortlisted")
	wantRows(t, m.get("/waiting"), "applied")
	wantRows(t, m.get("/interviews?sort=role"), "interviewing", "offer")
	closed := m.get("/applications?view=closed&sort=role")
	wantRows(t, closed, "rejected", "withdrawn")
	says(t, closed, `aria-current="page">Closed <span class="count">2</span>`, `>Everything <span class="count">9</span>`)
	all := m.get("/applications?sort=role")
	wantRows(t, all, "applied", "dismissed", "draft", "interviewing", "lead", "offer", "rejected", "shortlisted", "withdrawn")
	says(t, all, `<p id="list-count" class="count-line" role="status">9 applications</p>`)
	grouped := m.get("/applications?group=1")
	wantRows(t, grouped, "lead", "shortlisted", "draft", "applied", "interviewing", "offer", "rejected", "withdrawn", "dismissed")
	says(t, grouped, `<tr class="part-row"><th scope="rowgroup" colspan="3">Interviewing <span class="count">1</span>`)
}

func TestListsSayWhereThingsStand(t *testing.T) {
	t.Parallel()
	m := moveStart(t)
	for _, path := range []string{"/preparing", "/waiting", "/interviews", "/applications", "/applications?view=closed"} {
		if got := lineOf(t, m.get(path)); got != "" {
			t.Errorf("%s with nothing on it says %q", path, got)
		}
	}
	m = moveStart(t,
		moveRecord{slug: "soon", company: "Aster", status: "Draft", lines: []string{"closes: 2026-11-21"}, files: readyFiles},
		moveRecord{slug: "gone", company: "Briar", status: "Draft", lines: []string{"closes: 2026-11-10"}},
		moveRecord{slug: "old", company: "Clover", meta: since("Clover", "Applied 2026-10-20")},
		moveRecord{slug: "new", company: "Dahlia", meta: since("Dahlia", "Applied 2026-11-19")},
		moveRecord{slug: "panel", company: "Elder", status: "Interviewing", lines: []string{"next_step: {at: 2026-11-20T14:30, what: Panel}"}},
		moveRecord{slug: "offer", company: "Fern", status: "Offer", lines: []string{"next_step: {at: 2026-11-25, what: Reply}"}},
		moveRecord{slug: "no", company: "Gorse", meta: since("Gorse", "Applied 2026-10-01", "Interviewing 2026-10-20", "Rejected 2026-11-12")},
	)
	for path, want := range map[string]string{
		"/preparing":                "Aster closes first, tomorrow. One is ready to send.",
		"/waiting":                  "One follow-up is due. Clover has been silent longest, 31 days.",
		"/interviews":               "Elder is next, today at 14:30. Fern needs your reply by Wed 25 Nov.",
		"/applications":             "You have saved seven and sent five. Of those saved, six are still open.",
		"/applications?view=closed": "Gorse was the last to close, on 12 Nov. Of all of them, one reached an interview.",
	} {
		if got := lineOf(t, m.get(path)); got != want {
			t.Errorf("%s says %q, want %q", path, got, want)
		}
	}
	// A filter does not change what is true of the place.
	if got := lineOf(t, m.get("/waiting?q=dahlia")); !strings.HasPrefix(got, "One follow-up is due.") {
		t.Errorf("narrowed, Waiting says %q", got)
	}
}

// many is n Applications sent on one day, company-01 on.
func many(n int) (out []moveRecord) {
	for i := 1; i <= n; i++ {
		name := fmt.Sprintf("company-%02d", i)
		out = append(out, moveRecord{slug: name, company: name, meta: since(name, "Applied 2026-10-20")})
	}
	return out
}

var everyID = regexp.MustCompile(`data-every="([^"]*)"`)

func TestAListHasTwentyRowsAPageAndTicksReachThemAll(t *testing.T) {
	t.Parallel()
	m := moveStart(t, many(45)...)
	first := m.get("/waiting")
	if got := rowsOf(t, first); len(got) != 20 || got[0] != "SWE/company-01" {
		t.Errorf("page 1 holds %d rows from %v", len(got), got[:1])
	}
	says(t, first, "1 to 20 of 45", `aria-label="Page 1" aria-current="page"`, `id="page-3"`, `aria-label="Tick the 20 on this page"`)
	every := everyID.FindStringSubmatch(first)
	if every == nil || len(strings.Split(every[1], "\n")) != 45 {
		t.Errorf("the ids to tick are %v, want all 45", every)
	}
	last := m.get("/waiting?page=3")
	if got := rowsOf(t, last); len(got) != 5 || got[4] != "SWE/company-45" {
		t.Errorf("page 3 holds %v", got)
	}
	says(t, last, "41 to 45 of 45", `<span class="button quiet off" aria-hidden="true">Next</span>`)
	// One past the end is the last page, and another order starts from the first.
	if got := rowsOf(t, m.get("/waiting?page=99")); len(got) != 5 {
		t.Errorf("page 99 holds %d rows, want the last page", len(got))
	}
	if href := address(t, last, "href", "sort=role"); strings.Contains(href, "page=") {
		t.Errorf("sorting keeps the page: %s", href)
	}
	silent(t, m.get("/waiting?q=company-1"), `aria-label="Pages"`)
}

func TestSortingAColumnTurnsRoundAndIsSaid(t *testing.T) {
	t.Parallel()
	m := moveStart(t, moveRecord{slug: "a", company: "Aster", status: "Draft", lines: []string{"closes: 2026-12-20"}},
		moveRecord{slug: "b", company: "Briar", status: "Draft", lines: []string{"closes: 2026-12-01"}}, moveRecord{slug: "c", company: "Clover", status: "Draft"})
	page := m.get("/preparing")
	wantRows(t, page, "b", "a", "c")
	says(t, page, `class="when c-when" aria-sort="ascending"`, `aria-sort="none"><a id="sort-role"`)
	turned := address(t, page, "href", "sort=-closes")
	wantRows(t, m.get(strings.TrimPrefix(turned, m.base)), "a", "b", "c")
	// A column this list does not have sorts nothing.
	wantRows(t, m.get("/preparing?sort=pay"), "b", "a", "c")
}

func TestFiltersReadNotesAndPeopleAndShowWhere(t *testing.T) {
	t.Parallel()
	m := moveStart(t,
		moveRecord{slug: "a", company: "Aster", status: "Applied", lines: []string{"contacts:", "  - {name: Zoë Marsh, role: Recruiter, email: sam@example.test}"}},
		moveRecord{slug: "b", company: "Briar", status: "Applied", files: []string{"notes.md"}},
	)
	put(t, m.folder("b")+"/notes.md", "# Notes\n\n- Asked about Kafka <b>on call</b>\n")
	page := m.get("/waiting?q=zoe")
	wantRows(t, page, "a")
	says(t, page, "1 of 2 applications", "<mark>Zoë</mark> Marsh, Recruiter")
	page = m.get("/waiting?q=kafka+asked")
	wantRows(t, page, "b")
	says(t, page, `<span class="hit"><mark>Asked</mark> about <mark>Kafka</mark> &lt;b&gt;on call`)
	none := m.get("/waiting?q=quartz")
	wantRows(t, none)
	says(t, none, "No matches", "Clear filters", `/search?q=quartz"`)
}

func TestTheFiltersMenuNarrowsAndKeepsOnlyWhatItOffers(t *testing.T) {
	t.Parallel()
	m := moveStart(t,
		moveRecord{slug: "a", company: "Aster", status: "Lead", lines: []string{"fit: Strong", "pay_min: 160000", "pay_unit: year", "currency: AUD", "source: seek"}},
		moveRecord{slug: "b", company: "Briar", status: "Applied", lines: []string{"fit: Strong"}},
		moveRecord{slug: "c", company: "Clover", status: "Rejected"},
	)
	page := m.get("/applications?fit=High&column=source&column=bogus&column=source&sort=role")
	wantRows(t, page, "a", "b")
	says(t, page, "Filters (1)", "2 of 3 applications", `<option value="High" selected>`, `id="column-source" name="column" value="source" checked`)
	if n := strings.Count(page, `id="sort-source"`); n != 1 {
		t.Errorf("the Source column is there %d times", n)
	}
	silent(t, page, "bogus")
	wantRows(t, m.get("/applications?pay=150"), "a")
	wantRows(t, m.get("/applications?status=active&sort=role"), "a", "b")
	wantRows(t, m.get("/applications?source=seek"), "a")
	// An answer this list does not offer asks nothing, and nor does a question it does not have.
	if got := rowsOf(t, m.get("/applications?fit=Huge&silent=due")); len(got) != 3 {
		t.Errorf("unknown answers left %v", got)
	}
}

// The answer to a filter is only the parts of the page that change, the toolbar's among them.
func TestAFilterAnswersWithParts(t *testing.T) {
	t.Parallel()
	m := moveStart(t, moveRecord{slug: "a", company: "Aster", status: "Applied"})
	parts := m.as("/waiting?q=ast", "row-list")
	says(t, parts, `<div id="row-list" data-url="`, `hx-swap-oob="innerHTML:#list-head"`, `hx-swap-oob="innerHTML:#list-count"`, `id="selects"`, `id="queue-foot"`)
	silent(t, parts, "<html", `id="q"`)
}

func TestWaitingOffersToFollowUpAndKeepsTheRowItFinished(t *testing.T) {
	t.Parallel()
	m := moveStart(t,
		moveRecord{slug: "a", company: "Aster", meta: since("Aster", "Applied 2026-10-10")},
		moveRecord{slug: "b", company: "Briar", meta: since("Briar", "Applied 2026-10-20")},
		moveRecord{slug: "quiet", company: "Clover", meta: since("Clover", "Applied 2026-10-01", "Interviewing 2026-10-25")},
	)
	page := m.get("/waiting")
	wantRows(t, page, "quiet", "a", "b")
	says(t, page, "Talked, then silent", "Applied, no answer yet", "Go through the 3 due", "Due since Sat 24 Oct", "since 10 Oct")

	done := m.postFrom("/waiting", "/move/followed-up", form("a"))
	row := between(t, done, `<tr id="row-SWE/a" class="done fresh">`, "</tr>")
	says(t, row, "Followed up. Next due Fri 4 Dec.", "Undo")
	wantRows(t, done, "quiet", "a", "b")
	says(t, done, "Go through the 2 due")
	if ids := everyID.FindStringSubmatch(done); strings.Contains(ids[1], "SWE/a") {
		t.Error("a finished row can still be ticked")
	}
	// A live refresh keeps it there, and does not take focus to it again.
	again := m.as("/waiting", "rows")
	says(t, again, `<tr id="row-SWE/a" class="done">`)
	back := m.postFrom("/waiting", strings.TrimPrefix(address(t, row, "hx-post", "/undo"), m.base), url.Values{})
	says(t, back, `id="name-row-SWE/a"`, `autofocus>Aster</a>`, "Go through the 3 due")
	// Opening the page afresh lets go of what was finished.
	m.postFrom("/waiting", "/move/followed-up", form("a"))
	silent(t, m.get("/waiting"), `class="done`)
}

func TestARowThatLeftIsNotCounted(t *testing.T) {
	t.Parallel()
	m := moveStart(t, many(3)...)
	m.get("/waiting")
	done := m.postFrom("/waiting", "/move", m.shown("company-02", "to", "Rejected"))
	wantRows(t, done, "company-01", "company-02", "company-03")
	says(t, done, `hx-swap-oob="innerHTML:#list-count">2 applications</p>`, `<tr id="row-SWE/company-02" class="done fresh">`)
}

func TestTickedRowsAreFollowedUpOrClosedAsOneChange(t *testing.T) {
	t.Parallel()
	m := moveStart(t, append(many(25), moveRecord{slug: "lead", company: "Zinnia", status: "Lead"})...)
	page := m.get("/waiting")
	says(t, page, `hx-post="`+m.base+`/bulk/followed-up"`, `hx-post="`+m.base+`/bulk/no-reply"`, `data-tick-bar`)
	picks := url.Values{"pick": {"SWE/company-01", "SWE/company-25"}} // the second is on page 2

	done := m.postFrom("/waiting", "/bulk/followed-up", picks)
	says(t, done, "Recorded 2 follow-ups.", "Go through the 23 due")
	for _, slug := range []string{"company-01", "company-25"} {
		says(t, m.meta(slug), "followed_up")
	}
	says(t, m.postFrom("/waiting", "/bulk/followed-up", picks), "None of these is waiting on a follow-up.")
	m.postFrom("/waiting", strings.TrimPrefix(address(t, done, "hx-post", "/undo"), m.base), url.Values{})
	silent(t, m.meta("company-01")+m.meta("company-25"), "followed_up")

	closed := m.postFrom("/waiting", "/bulk/no-reply", picks)
	says(t, closed, "Closed 2 applications: no response.", "23 applications")
	m.wantHistory("company-25", "Applied", "Rejected")
	says(t, m.meta("company-01"), "no-response")
	m.postFrom("/waiting", strings.TrimPrefix(address(t, closed, "hx-post", "/undo"), m.base), url.Values{})
	m.wantHistory("company-25", "Applied", "Rejected", "Applied")
	silent(t, m.meta("company-01"), "no-response")
}

func TestATickedRowThatLeftTheListStopsTheWholeBatch(t *testing.T) {
	t.Parallel()
	m := moveStart(t, many(3)...)
	m.get("/waiting")
	moveOn(t, m.root, "SWE/company-02", "Rejected")
	m.get("/applications") // reads the Workspace again, as the watcher would have
	for _, path := range []string{"/bulk/followed-up", "/bulk/no-reply"} {
		for name, picks := range map[string][]string{"one that moved": {"SWE/company-01", "SWE/company-02"}, "none": nil, "outside": {"../../etc"}} {
			says(t, m.postFrom("/waiting", path, url.Values{"pick": picks}), "Nothing was changed.")
			if name == "one that moved" {
				m.wantHistory("company-01", "Applied")
				silent(t, m.meta("company-01"), "followed_up")
			}
		}
	}
}

// The way back from a record is the page of the list that holds its row.
func TestBackGoesToThePageTheRecordIsOn(t *testing.T) {
	t.Parallel()
	m := moveStart(t, many(25)...)
	rows := rowsOf(t, m.get("/applications?sort=role&page=2"))
	if len(rows) != 5 {
		t.Fatalf("page 2 holds %v", rows)
	}
	says(t, m.get("/applications?sort=role&app="+url.QueryEscape(rows[0])), `/applications?page=2&amp;sort=role"`)
	says(t, m.get("/applications?app=SWE%2Fcompany-01&sort=role"), `/applications?sort=role"`)
}

// A narrow window has no room for the long names.
func TestTheSpineHasShortNamesForANarrowWindow(t *testing.T) {
	t.Parallel()
	page := moveStart(t).get("/today")
	for long, short := range map[string]string{"Waiting to hear": "Waiting", "Interviews &amp; offers": "Interviews", "All applications": "All", "How it’s going": "Going"} {
		says(t, page, `<span class="long">`+long+`</span><span class="short">`+short+`</span>`)
	}
}

func TestBulkRoutesNeedThePageToken(t *testing.T) {
	t.Parallel()
	m := moveStart(t, many(1)...)
	for _, path := range []string{"/bulk/followed-up", "/bulk/no-reply", "/round", "/close-search"} {
		if w := m.request(path, "/waiting", "", url.Values{"pick": {"SWE/company-01"}, "ids": {"SWE/company-01"}, "do": {"f"}}); w.Code != http.StatusForbidden {
			t.Errorf("POST %s with no token: %d", path, w.Code)
		}
	}
	m.wantHistory("company-01", "Applied")
	silent(t, m.meta("company-01"), "followed_up")
}

func TestPreparingOffersTheNextThingToDo(t *testing.T) {
	t.Parallel()
	m := moveStart(t,
		moveRecord{slug: "ready", company: "Aster", status: "Draft", lines: []string{"closes: 2026-11-25"}, files: readyFiles},
		moveRecord{slug: "empty", company: "Briar", status: "Shortlisted", lines: []string{"closes: 2026-11-28"}},
	)
	page := m.get("/preparing")
	wantRows(t, page, "ready", "empty")
	says(t, between(t, page, `<tr id="row-SWE/ready"`, "</tr>"), "PDF ready", "Record as applied")
	empty := between(t, page, `<tr id="row-SWE/empty"`, "</tr>")
	says(t, empty, "Not written", ">Attach resume</a>")
	silent(t, empty, "Copy resume prompt") // no AI client to paste it into
	connectAI(t, m.root)
	says(t, between(t, m.get("/preparing"), `<tr id="row-SWE/empty"`, "</tr>"), "Copy resume prompt")
	silent(t, empty, "Record as applied</button>\n<details")
}

func TestOldAddressesGoToTheNewLists(t *testing.T) {
	t.Parallel()
	m := moveStart(t, moveRecord{slug: "a", company: "Aster", status: "Interviewing"})
	for old, want := range map[string]string{
		"/pipeline":                             "/applications",
		"/pipeline?view=follow-ups":             "/waiting?silent=due",
		"/pipeline?view=interviewing&q=ast":     "/interviews?q=ast",
		"/pipeline?view=closed&track=t%3ASWE":   "/applications?track=t%3ASWE&view=closed",
		"/drafts":                               "/preparing",
		"/drafts?view=deadlines":                "/preparing",
		"/submitted":                            "/applications",
		"/submitted?view=rejected":              "/applications?view=closed",
		"/pipeline?app=SWE%2Fa":                 "/interviews?app=SWE%2Fa",
		"/pipeline?app=SWE%2Fa&from=today":      "/interviews?app=SWE%2Fa&from=today",
		"/submitted?app=SWE%2Fnothing":          "/applications?app=SWE%2Fnothing",
		"/pipeline?view=//evil.test&q=%0d%0aX:": "/applications?q=%0D%0AX%3A",
	} {
		res := m.send(http.MethodGet, old, func(q *http.Request) { q.AddCookie(m.cookie) })
		_ = res.Body.Close()
		if got := strings.TrimPrefix(res.Header.Get("Location"), m.base); res.StatusCode != http.StatusSeeOther || got != want {
			t.Errorf("%s goes to %d %q, want %q", old, res.StatusCode, got, want)
		}
	}
}

func TestRecordsThatCannotBeReadAreNamedOnTheirOwnPage(t *testing.T) {
	t.Parallel()
	m := moveStart(t, many(2)...)
	silent(t, m.get("/applications"), `id="unread"`)
	m.breakRecord("company-02")
	page := m.get("/applications")
	wantRows(t, page, "company-01")
	says(t, page, "One record can’t be read, so it is not in this list.", `id="unread" href="`+m.base+`/unreadable"`)
	says(t, m.get("/unreadable"), "1 of 2 records can’t be read.", "SWE/company-02", "All applications")
}

func TestInterestIsSetFromTheList(t *testing.T) {
	t.Parallel()
	m := moveStart(t, moveRecord{slug: "a", company: "Aster", status: "Interviewing"})
	says(t, m.get("/interviews"), `<select id="interest-SWE/a" name="owner_interest" aria-label="Interest in Aster"`)
}

// ---- going through the follow-ups

// roundForm is the dialog's form as it stands, with the button pressed.
func roundForm(t *testing.T, page, do string) url.Values {
	t.Helper()
	field := func(name string) string {
		m := regexp.MustCompile(`name="` + name + `" value="([^"]*)"`).FindStringSubmatch(page)
		if m == nil {
			t.Fatalf("the dialog carries no %s:\n%s", name, page)
		}
		return html.UnescapeString(m[1])
	}
	ids := regexp.MustCompile(`(?s)<textarea name="ids" hidden>\n(.*?)</textarea>`).FindStringSubmatch(page)
	if ids == nil {
		t.Fatalf("the dialog carries no ids:\n%s", page)
	}
	v := url.Values{"ids": {html.UnescapeString(ids[1])}, "tally": {field("tally")}, "last": {field("last")}, "do": {do}}
	if seen := seenField.FindStringSubmatch(page); seen != nil {
		v.Set("seen", html.UnescapeString(seen[1]))
	}
	return v
}

func TestTheRoundGoesThroughEachFollowUp(t *testing.T) {
	t.Parallel()
	m := moveStart(t, append(many(5), moveRecord{slug: "new", company: "Dahlia", meta: since("Dahlia", "Applied 2026-11-19")})...)
	page := m.get("/round")
	says(t, page, "1 of 5", ">company-01</a>", "31 days", "No one recorded.")
	silent(t, page, "Dahlia", `id="round-undo"`)
	press := func(do string) { t.Helper(); page = m.postFrom("/waiting", "/round", roundForm(t, page, do)) }

	press("f")
	says(t, page, "2 of 5", ">company-02</a>", "Undo company-01", "Go through the 4 due")
	says(t, m.meta("company-01"), "followed_up")
	press("l")
	says(t, page, "3 of 5", "Reminder set for Mon 23 Nov.")
	says(t, m.meta("company-02"), "2026-11-23")
	press("n")
	says(t, page, "4 of 5", `Before this: company-03</h3>`, "Why did they say no?")
	m.wantHistory("company-03", "Applied", "Rejected")

	why := roundForm(t, page, "why")
	why.Set("close_reason", "after-interview")
	page = m.postFrom("/waiting", "/round", why)
	says(t, page, "4 of 5", ">company-04</a>")
	says(t, m.meta("company-03"), "after-interview")
	press("undo")
	says(t, page, "3 of 5", ">company-03</a>")
	m.wantHistory("company-03", "Applied", "Rejected", "Applied")
	silent(t, m.meta("company-03"), "after-interview")

	press("-")
	press("q")
	says(t, page, "5 of 5")
	says(t, m.meta("company-04"), "no-response")
	press("-")
	says(t, page, "That is all 5.", "1 followed up, 1 put off, 1 closed, 2 left as they were.")
}

func TestTheRoundPassesOverWhatWasDealtWithElsewhere(t *testing.T) {
	t.Parallel()
	m := moveStart(t, many(3)...)
	page := m.get("/round")
	moveOn(t, m.root, "SWE/company-01", "Interviewing")
	moveOn(t, m.root, "SWE/company-02", "Rejected")
	// What is on show changed under the Owner: nothing is written for it.
	page = m.postFrom("/waiting", "/round", roundForm(t, page, "q"))
	m.wantHistory("company-01", "Applied", "Interviewing")
	says(t, page, "1 of 3", "changed to Interviewing elsewhere")
	page = m.postFrom("/waiting", "/round", roundForm(t, page, "f"))
	says(t, page, "3 of 3", ">company-03</a>")
}

func TestTheRoundRefusesAForgedTally(t *testing.T) {
	t.Parallel()
	m := moveStart(t, many(2)...)
	for name, v := range map[string]url.Values{
		"longer than the list": {"ids": {"SWE/company-01"}, "tally": {"ff"}, "last": {"0"}, "do": {"f"}},
		"unknown letters":      {"ids": {"SWE/company-01"}, "tally": {"x"}, "last": {"0"}, "do": {"f"}},
	} {
		says(t, m.postFrom("/waiting", "/round", v), "Nothing was changed.")
		silent(t, m.meta("company-01"), "followed_up")
		_ = name
	}
	// An Undo that is not the dialog's own does nothing.
	m.postFrom("/waiting", "/move/followed-up", form("company-02"))
	m.postFrom("/waiting", "/round", url.Values{"ids": {"SWE/company-01"}, "tally": {"f"}, "last": {"999"}, "do": {"undo"}})
	says(t, m.meta("company-02"), "followed_up")
	m.postFrom("/waiting", "/round", url.Values{"ids": {"../../outside"}, "tally": {""}, "last": {"0"}, "do": {"n"}})
}

// ---- the end of a search

func wonSearch(t *testing.T) *mover {
	t.Helper()
	return moveStart(t,
		moveRecord{slug: "won", company: "Aster", meta: since("Aster", "Applied 2026-10-01", "Accepted 2026-11-20")},
		moveRecord{slug: "sent", company: "Briar", meta: since("Briar", "Applied 2026-10-20")},
		moveRecord{slug: "talk", company: "Clover", status: "Interviewing", lines: []string{"next_step: {at: 2026-11-24T10:00, what: Panel}", "contacts:", "  - {name: Zoe Marsh, email: sam@example.test}"}},
		moveRecord{slug: "lead", company: "Dahlia", status: "Lead", lines: []string{"closes: 2026-11-22"}},
	)
}

func TestAfterAcceptingAJobRolecallOffersToCloseTheSearch(t *testing.T) {
	t.Parallel()
	m := wonSearch(t)
	today := m.get("/today")
	says(t, today, "You accepted", "Two other applications", "Close the search", "round.css")
	silent(t, today, `id="follow-ups"`)
	if got := lineOf(t, m.get("/waiting")); !strings.HasPrefix(got, "You accepted a job, so nothing here asks for a follow-up.") {
		t.Errorf("Waiting says %q", got)
	}
	record := pane(t, m.get("/interviews?app=SWE%2Fwon"))
	says(t, record, "Still open", "Briar", "Clover", "silent for 31 days", "Copy the email address of Zoe Marsh", "Withdraw from Briar")
	silent(t, record, "Dahlia")

	dialog := m.get("/close-search")
	says(t, dialog, "You accepted Aster. This will withdraw from the 2 you sent and dismiss the 1 you never sent.", "Panel, Tue 24 Nov. Zoe Marsh")
	picks := url.Values{"pick": bulkPicks(dialog)}
	if len(picks["pick"]) != 3 {
		t.Fatalf("the dialog holds %v", picks)
	}
	done := m.postFrom("/today", "/close-search", picks)
	says(t, done, "Search closed. Withdrew from 2, dismissed 1.")
	m.wantHistory("sent", "Applied", "Withdrawn")
	m.wantHistory("lead", "Lead", "Dismissed")
	m.wantHistory("won", "Applied", "Accepted")
	says(t, m.meta("talk"), "took-offer")
	says(t, m.get("/close-search"), "Nothing else is open.")
	m.postFrom("/today", strings.TrimPrefix(address(t, done, "hx-post", "/undo"), m.base), url.Values{})
	m.wantHistory("sent", "Applied", "Withdrawn", "Applied")
	m.wantHistory("lead", "Lead", "Dismissed", "Lead")
}

// Only what the dialog counted is closed.
func TestClosingTheSearchLeavesWhatTheDialogDidNotShow(t *testing.T) {
	t.Parallel()
	m := wonSearch(t)
	m.postFrom("/today", "/close-search", url.Values{"pick": {"SWE/sent", "SWE/won", "../../outside"}})
	m.wantHistory("sent", "Applied", "Withdrawn")
	m.wantHistory("lead", "Lead")
	m.wantHistory("won", "Applied", "Accepted")
	// With no job accepted there is no search to close.
	n := moveStart(t, many(1)...)
	n.postFrom("/today", "/close-search", url.Values{"pick": {"SWE/company-01"}})
	n.wantHistory("company-01", "Applied")
}

// How the rows refresh is theirs alone: a dialog asked for from a row would otherwise be cut down
// to the list, which it does not hold, and never open.
func TestARowsButtonsDoNotTakeHowTheListRefreshes(t *testing.T) {
	t.Parallel()
	m := moveStart(t, moveRecord{slug: "a", company: "Aster", status: "Applied"})
	for _, list := range []string{"/preparing", "/waiting", "/interviews", "/applications"} {
		rows := regexp.MustCompile(`<div id="rows"[^>]*>`).FindString(m.get(list))
		says(t, rows, `hx-select="#row-list"`, `hx-disinherit="*"`)
	}
}
