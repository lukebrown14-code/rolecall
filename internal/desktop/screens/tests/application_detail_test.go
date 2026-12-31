package screens_test

import (
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// record is a fictional Workspace's Application: its meta.yml lines after the schema, and
// its other files by their path in the folder.
type record struct {
	id    string
	meta  string
	files map[string]string
}

const draftMeta = `title: Platform Engineer
company: Fern Systems
track: SWE
url: https://example.test/fern
closes: 2026-11-05
status_log:
  - {status: Lead, at: 2026-10-01T01:00:00Z}
  - {status: Draft, at: 2026-10-03T01:00:00Z}
`

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func workspaceWith(t *testing.T, records ...record) string {
	t.Helper()
	root := t.TempDir()
	for _, r := range records {
		folder := filepath.Join(root, "jobs", filepath.FromSlash(r.id))
		writeFile(t, filepath.Join(folder, "meta.yml"), "schema: 1\n"+r.meta)
		for name, content := range r.files {
			writeFile(t, filepath.Join(folder, filepath.FromSlash(name)), content)
		}
	}
	return root
}

// post sends a change as a rolecall page does. target is an address the page wrote, so it
// already starts with this run's path.
func (s signed) post(target, contentType string, content io.Reader) (*http.Response, string) {
	s.t.Helper()
	token := pageToken.FindStringSubmatch(s.get("/drafts", ""))
	if token == nil {
		s.t.Fatal("the page holds no token")
	}
	res := s.sendTo(http.MethodPost, target, func(q *http.Request) {
		q.AddCookie(s.cookie)
		q.Header.Set("Origin", "http://"+s.host)
		q.Header.Set(tokenHeader, token[1])
		q.Header.Set("HX-Request", "true")
		q.Header.Set("Content-Type", contentType)
		q.Body = io.NopCloser(content)
	})
	return res, body(s.t, res)
}

func (s signed) form(target string, values url.Values) string {
	s.t.Helper()
	res, page := s.post(target, "application/x-www-form-urlencoded", strings.NewReader(values.Encode()))
	if res.StatusCode != http.StatusOK {
		s.t.Fatalf("POST %s: status %d: %s", target, res.StatusCode, page)
	}
	return page
}

// fetch is a GET of an address a page wrote.
func (s signed) fetch(target string) (*http.Response, string) {
	s.t.Helper()
	res := s.sendTo(http.MethodGet, target, func(q *http.Request) { q.AddCookie(s.cookie) })
	return res, body(s.t, res)
}

// addresses is every address the page wrote in an attribute whose value matches.
func addresses(page, attribute, containing string) []string {
	var out []string
	for _, m := range regexp.MustCompile(` `+attribute+`="([^"]*)"`).FindAllStringSubmatch(page, -1) {
		if a := html.UnescapeString(m[1]); strings.Contains(a, containing) {
			out = append(out, a)
		}
	}
	return out
}

func address(t *testing.T, page, attribute, containing string) string {
	t.Helper()
	found := addresses(page, attribute, containing)
	if len(found) == 0 {
		t.Fatalf("no %s holding %q", attribute, containing)
	}
	return found[0]
}

var tabButton = regexp.MustCompile(`<button type="button" id="tab-([a-z]+)" aria-pressed="(true|false)"`)

// tabs is the reading tabs a page draws, and the open one.
func tabs(page string) (all []string, open string) {
	for _, m := range tabButton.FindAllStringSubmatch(page, -1) {
		all = append(all, m[1])
		if m[2] == "true" {
			open = m[1]
		}
	}
	return all, open
}

func pane(t *testing.T, page string) string {
	t.Helper()
	return between(t, page, `<article id="record"`, `</article>`)
}

func TestReadingTabsFollowTheFilesAndTheAddress(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t,
		record{"SWE/fern", draftMeta, map[string]string{"gaps.md": "No Rust yet.\n", "resume.md": "# Sam\n", "cover-letter.md": "  \n"}},
		record{"SWE/orbit", strings.Replace(draftMeta, "Fern Systems", "Orbit Labs", 1), map[string]string{"gaps.md": "\n"}},
	)
	s := startLists(t, root)

	page := s.get("/drafts?app=SWE%2Ffern", "")
	all, open := tabs(page)
	if want := []string{"overview", "jd", "fit", "gaps", "notes", "activity", "interviews"}; !slices.Equal(all, want) || open != "overview" {
		t.Errorf("tabs %v, open %q; want %v, open overview", all, open, want)
	}
	// Resume and letter are read from the side rail, and only when they have text.
	rail := between(t, page, `<details id="markdown-files">`, `</details>`)
	if !strings.Contains(rail, ">resume.md<") || strings.Contains(rail, ">cover-letter.md<") {
		t.Error("the Markdown files are not those with text")
	}

	// A blank gaps.md is no Gaps tab on its own, but an address that asks for it is
	// answered by name rather than falling back to Overview without a word (D21). The
	// choice is still kept for the next Application that has gaps.
	other := s.get("/drafts?app=SWE%2Forbit&tab=gaps", "")
	all, open = tabs(other)
	if !slices.Contains(all, "gaps") || open != "gaps" || !strings.Contains(pane(t, other), "gaps.md is gone") {
		t.Errorf("orbit: tabs %v, open %q", all, open)
	}
	// With no tab named, a blank gaps.md still leaves the Gaps tab out.
	if all, open = tabs(s.get("/drafts?app=SWE%2Forbit", "")); slices.Contains(all, "gaps") || open != "overview" {
		t.Errorf("orbit without a named tab: tabs %v, open %q", all, open)
	}
	row := address(t, other, "href", "app=SWE%2Ffern")
	if !strings.Contains(row, "tab=gaps") {
		t.Errorf("the other row drops the tab: %s", row)
	}
	_, there := s.fetch(row)
	if _, open = tabs(there); open != "gaps" || !strings.Contains(pane(t, there), "No Rust yet.") {
		t.Errorf("the tab is not kept on the next Application: %q", open)
	}
	if !strings.Contains(there, `<input type="hidden" name="tab" value="gaps">`) {
		t.Error("the filter form does not carry the tab")
	}
	// A tab's own address picks that Application and tab, and a made-up one is the first.
	tab := address(t, there, "hx-get", "tab=fit")
	if !strings.Contains(tab, "app=SWE%2Ffern") {
		t.Errorf("the Fit tab's address: %s", tab)
	}
	if _, open = tabs(s.get("/drafts?tab=%3Cscript%3E", "")); open != "overview" {
		t.Errorf("an unknown tab opens %q", open)
	}
}

const hostileMarkdown = `# Role

<script>alert("x")</script>

Inline <img src="https://evil.example/pixel.png" onerror="alert(1)"> tag.

<div hx-post="/settings/rule">
post
</div>

[click](javascript:alert(1)) [data](data:text/html,x) [entity](java&#115;cript:alert(2)) [upper](JavaScript:alert(3))
[relative](../../settings) <javascript:alert(4)> [reference][bad]

![logo](https://evil.example/logo.png)

[good](https://example.test/more) and <https://example.test/auto>

| a | b |
|---|---|
| 1 | 2 |

[bad]: vbscript:msgbox(1)
`

func TestWorkspaceMarkdownCannotActOrFetch(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t, record{"SWE/fern", draftMeta, map[string]string{"jd.md": hostileMarkdown}})
	s := startLists(t, root)
	for _, target := range []string{"/drafts?tab=jd", "/drafts"} {
		record := pane(t, s.get(target, ""))
		prose := regexp.MustCompile(`(?s)<div class="prose" hx-disable>.*`).FindString(record)
		if prose == "" {
			t.Fatalf("%s: the Markdown is not wrapped with htmx off", target)
		}
		for _, bad := range []string{"<script", "<img", `<div hx-post`, `href="javascript:`, `href="JavaScript:`, `href="data:`,
			`href="vbscript:`, `href="java&`, `href="..`, `src="https://`} {
			if strings.Contains(record, bad) {
				t.Errorf("%s: the page holds %q", target, bad)
			}
		}
	}
	jd := pane(t, s.get("/drafts?tab=jd", ""))
	for _, want := range []string{
		"&lt;script&gt;alert", "&lt;img src=", "&lt;div hx-post=", // raw HTML is text
		"click", "relative", "reference", "logo", // the words of a dropped link or image stay
		`<a href="https://example.test/more" target="_blank" rel="noopener noreferrer">good</a>`,
		`<a href="https://example.test/auto" target="_blank" rel="noopener noreferrer">`,
		`<div class="table-wrap"><table>`, "<h2>Role</h2>",
	} {
		if !strings.Contains(jd, want) {
			t.Errorf("the job description lacks %q", want)
		}
	}
}

func TestLinkedDocumentsAreNotRead(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t, record{"SWE/fern", draftMeta, nil})
	secret := filepath.Join(t.TempDir(), "secret.md")
	writeFile(t, secret, "TOP SECRET\n")
	s := startLists(t, root)
	// A Workspace opens only when its folders hold no links, so these come after.
	folder := filepath.Join(root, "jobs", "SWE", "fern")
	for _, name := range []string{"jd.md", "notes.md"} {
		if err := os.Symlink(secret, filepath.Join(folder, name)); err != nil {
			t.Fatal(err)
		}
	}
	for _, target := range []string{"/drafts", "/drafts?tab=jd", "/drafts?tab=notes"} {
		if page := s.get(target, ""); strings.Contains(page, "TOP SECRET") {
			t.Errorf("%s: a linked file is read", target)
		}
	}
	if res, page := s.fetch(s.base + "/files/read?app=SWE%2Ffern&name=jd.md"); res.StatusCode != http.StatusNotFound || strings.Contains(page, "TOP SECRET") {
		t.Errorf("the reader follows a link: %d", res.StatusCode)
	}
	if res, _ := s.fetch(s.base + "/record/note?app=SWE%2Ffern"); res.StatusCode == http.StatusOK {
		t.Error("a note can be added through a link")
	}
}

func TestHeaderTimelineAndRail(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t, record{"SWE/fern", `title: Platform Engineer
company: Fern Systems
track: SWE
url: https://example.test/fern
recruiter: Wattle Talent
employment_type: contract
term_months: 6
pay_min: 900
pay_unit: day
currency: AUD
contacts:
  - {name: Sam Lake, role: Recruiter, email: sam@example.test}
next_step: {at: 2026-11-04T10:30, what: Phone screen}
status_log:
  - {status: Lead, at: 2026-09-01T01:00:00Z}
  - {status: Applied, at: 2026-09-10T01:00:00Z}
  - {status: Rejected, at: 2026-10-20T01:00:00Z}
  - {status: Applied, at: 2026-10-20T01:05:00Z}
  - {status: Interviewing, at: 2026-10-28T01:00:00Z}
`, nil})
	s := startLists(t, root)
	record := pane(t, s.get("/pipeline", ""))
	says(t, record, "<h1>Fern Systems</h1>", ">Description</button>")
	utilities := between(t, record, `<div class="rail-block record-utilities">`, "</details>")
	says(t, utilities, `<details class="people">`, "<summary>People</summary>", `href="mailto:sam@example.test"`, `id="edit-people"`)
	says(t, record, `class="link record-handoff"`, "Harness handoff")
	if strings.Count(record, "via Wattle Talent") != 1 {
		t.Error("the record should name the recruiter once")
	}
	for _, want := range []string{
		"contract · 6 months", "$900/day AUD", "via Wattle Talent",
		"Sam Lake", "Recruiter", `href="mailto:sam@example.test"`,
		`<span class="task-label">Interview</span>`, `<span>4 Nov · 10:30</span>`, `<p class="task-summary">Phone screen</p>`, `aria-label="Open agenda for 4 Nov · 10:30`,
	} {
		if !strings.Contains(record, want) {
			t.Errorf("the record lacks %q", want)
		}
	}
	if strings.Count(record, "Phone screen") != 1 {
		t.Error("the appointment should appear once in the task strip")
	}
	// A move undone at once never happened.
	activity := pane(t, s.get("/pipeline?tab=activity", ""))
	history := between(t, activity, `<ol class="history">`, `</ol>`)
	var lines []string
	for _, m := range regexp.MustCompile(`<li class="option">([^<]*)</li>`).FindAllStringSubmatch(history, -1) {
		lines = append(lines, m[1])
	}
	if want := []string{"28 Oct · Interviewing", "10 Sep · Applied", "1 Sep · Lead"}; !slices.Equal(lines, want) {
		t.Errorf("history %v, want %v", lines, want)
	}

	// The main date opens its day, across every Track.
	_, agenda := s.fetch(address(t, record, "hx-get", "/record/agenda"))
	for _, want := range []string{"Wednesday, 4 November", "All Tracks · 2026", "Fern Systems", "10:30 · Phone screen", "Interviewing · SWE",
		`href="` + s.base + `/pipeline?app=SWE%2Ffern"`} {
		if !strings.Contains(html.UnescapeString(agenda), want) {
			t.Errorf("the day lacks %q", want)
		}
	}
	_, ad := s.fetch(address(t, record, "hx-get", "/record/ad"))
	for _, want := range []string{"Wattle Talent", "contract · 6 months", `href="https://example.test/fern" target="_blank" rel="noopener noreferrer"`, "No job description recorded."} {
		if !strings.Contains(ad, want) {
			t.Errorf("the ad's facts lack %q", want)
		}
	}
}

func TestAddNoteKeepsWhatWasThere(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t, record{"SWE/fern", draftMeta, map[string]string{"notes.md": "Old thought.\n"}})
	notes := filepath.Join(root, "jobs", "SWE", "fern", "notes.md")
	read := func() string {
		b, err := os.ReadFile(notes)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	s := startLists(t, root)
	_, dialog := s.fetch(address(t, s.get("/drafts?tab=notes", ""), "hx-get", "/record/note"))
	action := address(t, dialog, "hx-post", "/record/note")
	was := between(t, dialog, `name="was" value="`, `"`)

	// Someone else writes while the form is open: nothing is overwritten, the draft stays.
	writeFile(t, notes, "Changed elsewhere.\n")
	refused := s.form(action, url.Values{"was": {was}, "note": {"Ask about on-call."}})
	if read() != "Changed elsewhere.\n" || !strings.Contains(refused, "changed since you opened this") || !strings.Contains(refused, ">Ask about on-call.</textarea>") {
		t.Fatalf("a changed file: notes %q, form %s", read(), refused)
	}
	saved := s.form(action, url.Values{"was": {between(t, refused, `name="was" value="`, `"`)}, "note": {"Ask about on-call."}})
	if want := "Changed elsewhere.\n\n## 1 Nov 2026\n\nAsk about on-call.\n"; read() != want {
		t.Errorf("notes.md is %q, want %q", read(), want)
	}
	record := pane(t, s.get("/drafts", ""))
	latest := between(t, record, `<div class="latest">`, `</div></div>`)
	if !strings.Contains(record, "1 Nov 2026") || !strings.Contains(latest, "Ask about on-call.") ||
		strings.Contains(latest, "Changed elsewhere.") || !strings.Contains(record, "Notes<sup>2</sup>") {
		t.Error("the latest note and the count are not shown")
	}
	s.form(address(t, saved, "hx-post", "/undo"), nil)
	if read() != "Changed elsewhere.\n" {
		t.Errorf("after Undo notes.md is %q", read())
	}

	empty := s.form(action, url.Values{"was": {""}, "note": {"  "}})
	if !strings.Contains(empty, "Write a note before saving.") {
		t.Error("an empty note is not refused")
	}
	// Only the upload may send more than a form does.
	res, _ := s.post(action, "application/x-www-form-urlencoded", strings.NewReader("note="+strings.Repeat("a", 2<<20)))
	if res.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("a 2 MB note: status %d", res.StatusCode)
	}
}

func TestDetailDrawsOnEveryListScreen(t *testing.T) {
	t.Parallel()
	s := startLists(t, testenv.ImportedFixture(t, fixture))
	for _, path := range []string{"/today", "/leads", "/drafts", "/pipeline", "/search"} {
		if all, _ := tabs(s.get(path, "")); len(all) < 5 {
			t.Errorf("%s: tabs %v", path, all)
		}
	}
}

// The Applied date is a fact only while the Application is Applied or later: one moved
// back to Draft was not sent (D2).
func TestAppliedDateShowsOnlyOnceSent(t *testing.T) {
	t.Parallel()
	const back = `title: Platform Engineer
company: Fern Systems
track: SWE
status_log:
  - {status: Lead, at: 2025-12-01}
  - {status: Applied, at: 2025-01-01}
  - {status: Draft, at: 2026-01-01}
`
	draft := startLists(t, workspaceWith(t, record{"SWE/back", back, nil}))
	silent(t, pane(t, draft.get("/drafts", "")), `class="record-date applied-date"`, "<dt>Applied</dt>")
	sent := startLists(t, workspaceWith(t, record{"SWE/sent", strings.Replace(back, "status: Draft", "status: Applied", 1), nil}))
	says(t, pane(t, sent.get("/pipeline", "")), `class="record-date applied-date"`, ">Applied 1 Jan 2025</p>")
}

// The task strip keeps past and closed steps readable and names their state in words.
func TestPastAndClosedNextStepsStayInView(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t,
		record{"SWE/past", `title: Platform Engineer
company: Fern Systems
track: SWE
next_step: {at: 2026-10-01T10:30, what: Phone screen}
status_log:
  - {status: Lead, at: 2025-12-01}
  - {status: Applied, at: 2026-01-01}
  - {status: Interviewing, at: 2026-09-30}
`, nil},
		record{"SWE/closed", `title: Backend Engineer
company: Orbit Labs
track: SWE
next_step: {at: 2026-12-01}
status_log:
  - {status: Lead, at: 2025-12-01}
  - {status: Applied, at: 2026-01-01}
  - {status: Rejected, at: 2026-06-01}
close_reason: salary
`, nil},
	)
	s := startLists(t, root)
	past := between(t, pane(t, s.get("/pipeline?app=SWE%2Fpast", "")), `<dl class="record-facts">`, `</dl>`)
	says(t, past, `<dt>Past interview</dt><dd>1 Oct · 10:30 · Phone screen</dd>`)
	silent(t, past, `class="struck"`)
	closed := between(t, pane(t, s.get("/pipeline?view=closed&app=SWE%2Fclosed", "")), `<dl class="record-facts">`, `</dl>`)
	says(t, closed, `<dt>Appointment</dt><dd>1 Dec · closed</dd>`)
	silent(t, closed, `class="struck"`)
}

// A timeline that spans years gives every stop its year, so two stops on one day of
// different years never read alike (D3).
func TestActivitySpansYears(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t,
		record{"SWE/old", `title: Platform Engineer
company: Fern Systems
track: SWE
status_log:
  - {status: Lead, at: 2025-01-01}
  - {status: Applied, at: 2026-01-01}
`, nil},
		record{"SWE/one-year", strings.Replace(draftMeta, "Fern Systems", "Orbit Labs", 1), nil},
	)
	s := startLists(t, root)
	history := between(t, pane(t, s.get("/pipeline?tab=activity", "")), `<ol class="history">`, `</ol>`)
	for _, want := range []string{"1 Jan 2026 · Applied", "1 Jan 2025 · Lead"} {
		if !strings.Contains(history, want) {
			t.Errorf("a multi-year timeline lacks %q: %s", want, history)
		}
	}
	single := between(t, pane(t, s.get("/drafts?tab=activity", "")), `<ol class="history">`, `</ol>`)
	if !strings.Contains(single, "3 Oct · Draft") || strings.Contains(single, "2026 · Draft") {
		t.Errorf("a one-year timeline should keep the short date: %s", single)
	}
}

// The timeline's order goes by the day it shows, which is the Owner's and not UTC's: here a
// move early on 2 October is still 1 October in UTC, the day of the follow-up before it.
func TestActivityIsInTheOrderOfTheDaysItShows(t *testing.T) {
	t.Parallel()
	east := time.FixedZone("UTC+10", 10*60*60)
	root := workspaceWith(t, record{"SWE/fern", `title: Platform Engineer
company: Fern Systems
track: SWE
followed_up: 2026-10-01
status_log:
  - {status: Lead, at: 2026-09-01T01:00:00Z}
  - {status: Applied, at: 2026-09-10T01:00:00Z}
  - {status: Interviewing, at: 2026-10-01T22:00:00Z}
`, nil})
	r := startIn(t, root, screens.WithClock(func() time.Time { return time.Date(2026, time.October, 5, 9, 0, 0, 0, east) }))
	s := signed{r, r.signIn()}
	history := between(t, pane(t, s.get("/pipeline?tab=activity", "")), `<ol class="history">`, `</ol>`)
	last := -1
	for _, want := range []string{"2 Oct · Interviewing", "1 Oct · Followed up", "10 Sep · Applied", "1 Sep · Lead"} {
		at := strings.Index(history, want)
		if at <= last {
			t.Errorf("%q is missing or out of order: %s", want, history)
		}
		last = max(last, at)
	}
}

// An unreadable record names the rule the failing line broke, and never the file's text
// (D19).
func TestUnreadableRecordNamesTheRule(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t, record{"SWE/broken", "title: Broken\ncompany: Example\ntrack: SWE\nstatus_log:\n  - {status: Lead, at: 2026-10-01}\n", nil})
	s := startLists(t, root)
	damage(t, root, "SWE/broken")
	page := s.get("/leads?app=SWE%2Fbroken", "")
	if !strings.Contains(page, "invalid closes date") {
		t.Errorf("the error state does not name the rule: %s", page)
	}
	for _, secret := range []string{"title: Broken", "SECRET"} {
		if strings.Contains(page, secret) {
			t.Errorf("the error state shows the file's text: %q", secret)
		}
	}
}

// Each reading tab has its own empty state, even when opened through a saved address.
func TestReadingTabSaysWhenItsFileIsGone(t *testing.T) {
	t.Parallel()
	s := startLists(t, workspaceWith(t, record{"SWE/fern", draftMeta, nil}))
	for _, c := range []struct{ tab, gone string }{
		{"jd", "jd.md is gone"},
		{"fit", "fit.md is gone"},
	} {
		if page := pane(t, s.get("/drafts?tab="+c.tab, "")); !strings.Contains(page, c.gone) {
			t.Errorf("the %s tab does not say its file is gone: %s", c.tab, page)
		}
	}
}

func TestNotesDistinguishesEmptyFromUnreadable(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t, record{"SWE/fern", draftMeta, nil})
	s := startLists(t, root)
	const route = "/drafts?tab=notes"
	fresh := pane(t, s.get(route, ""))
	says(t, fresh, "No notes yet.", `id="add-note"`)
	silent(t, fresh, "notes.md is gone", "Open in editor notes.md")
	notes := filepath.Join(root, "jobs", "SWE", "fern", "notes.md")
	writeFile(t, notes, "Ask about on-call.\n")
	says(t, pane(t, s.get(route, "")), "Ask about on-call.", "Open in editor notes.md")
	writeFile(t, notes, strings.Repeat("x", (1<<20)+1))
	unreadable := pane(t, s.get(route, ""))
	says(t, unreadable, "notes.md is too large to show here.", "Open in editor notes.md")
	silent(t, unreadable, "No notes yet.")
}

// The Job ad shows its stored values in words, not their meta.yml spelling (D15).
func TestJobAdValuesAreWords(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t, record{"SWE/ad", `title: Platform Engineer
company: Fern Systems
track: SWE
sponsorship: not-offered
jd_completeness: full
added_by: sweep
listing: live
status_log:
  - {status: Lead, at: 2026-01-01}
`, map[string]string{"jd.md": "Job text.\n"}})
	s := startLists(t, root)
	page := s.get("/leads", "")
	_, ad := s.fetch(address(t, page, "hx-get", "/record/ad"))
	for _, want := range []string{"Not offered", "Full", "Sweep", "Live"} {
		if !strings.Contains(ad, want) {
			t.Errorf("the Job ad lacks the word %q: %s", want, ad)
		}
	}
	for _, raw := range []string{"not-offered", ">full<", ">sweep<", ">live<"} {
		if strings.Contains(ad, raw) {
			t.Errorf("the Job ad shows the stored value %q", raw)
		}
	}
}

// The record's actions keep Focus on their own row, and the Job ad labels are bold: both
// are laid out in CSS, so this guards the rules that carry them (fix-up 15).
func TestRecordActionsAndAdLabelsAreStyled(t *testing.T) {
	t.Parallel()
	lede := between(t, read(t, "../static/app.css"), "\n.lede {", "}")
	if !strings.Contains(lede, "grid-template-columns: minmax(0, 1fr) auto") {
		t.Errorf("the lede does not give the actions their own width: %s", lede)
	}
	labels := between(t, read(t, "../static/screens/application-detail.css"), "\n.ad-facts dt {", "}")
	if !strings.Contains(labels, "font-weight: 600") {
		t.Errorf("the Job ad labels are not bold: %s", labels)
	}
}
