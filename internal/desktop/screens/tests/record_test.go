package screens_test

import (
	"html"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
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
	token := pageToken.FindStringSubmatch(s.get("/preparing", ""))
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

// formOn is form, sent from the page at on, as a button on it is.
func (s signed) formOn(on, target string, values url.Values) string {
	s.t.Helper()
	token := pageToken.FindStringSubmatch(s.get("/preparing", ""))
	if token == nil {
		s.t.Fatal("the page holds no token")
	}
	w := s.raw(token[1], on, strings.TrimPrefix(target, s.base), "application/x-www-form-urlencoded", strings.NewReader(values.Encode()))
	if w.Code != http.StatusOK {
		s.t.Fatalf("POST %s: status %d: %s", target, w.Code, w.Body)
	}
	return w.Body.String()
}

var hiddenField = regexp.MustCompile(`<input type="hidden" name="([^"]*)" value="([^"]*)"`)

// hiddenValues are the fields a form sends that its page does not show.
func hiddenValues(form string) url.Values {
	out := url.Values{}
	for _, m := range hiddenField.FindAllStringSubmatch(form, -1) {
		out.Add(m[1], html.UnescapeString(m[2]))
	}
	return out
}

// pane is the record of an Application on its own page.
func pane(t *testing.T, page string) string {
	t.Helper()
	return between(t, page, `<article id="record"`, `</article>`)
}

// recordPart is one part of a record, by the id its section has.
func recordPart(t *testing.T, page, id string) string {
	t.Helper()
	return between(t, pane(t, page), `<section class="block" id="`+id+`"`, `</section>`)
}

// A record is one page: what it holds is in order, and a part with nothing to say is not drawn.
func TestARecordIsOnePage(t *testing.T) {
	t.Parallel()
	s := startLists(t, workspaceWith(t,
		record{"SWE/fern", draftMeta, map[string]string{"fit.md": "# Fit\n\nGood. Strong on Go.\n", "gaps.md": "No Rust yet.\n", "resume.md": "# Sam\n", "cover-letter.md": "  \n", "jd.md": "# Platform Engineer\n\nRun the platform.\n", "notes.md": "Ask about on-call.\n"}},
		record{"SWE/orbit", strings.Replace(draftMeta, "Fern Systems", "Orbit Labs", 1), map[string]string{"gaps.md": "\n"}},
	))
	page := pane(t, s.get("/preparing?app=SWE%2Ffern", ""))
	says(t, page, "<h1>Fern Systems</h1>", `<p class="role">Platform Engineer</p>`, "Strong on Go.", "No Rust yet.", "Run the platform.", "Ask about on-call.", ">Resume, working copy</button>")
	// The page has its own heading for a file, so the file's title is not repeated.
	silent(t, page, "<h2>Fit</h2>", "<h2>Platform Engineer</h2>", ">Cover letter, working copy</button>", "aria-pressed")
	bare := pane(t, s.get("/preparing?app=SWE%2Forbit", ""))
	says(t, bare, "Ask your AI client", "Ads get taken down.")
	silent(t, bare, "Gaps your Profile does not cover", "The text as saved")
}

// Previous and Next read the list the record was opened from, in its order and its filters.
func TestPreviousAndNextFollowTheList(t *testing.T) {
	t.Parallel()
	s := startLists(t, workspaceWith(t,
		record{"SWE/a", "closes: 2026-11-20\n" + bulkMeta("Draft", "Acme"), nil},
		record{"SWE/b", "closes: 2026-11-21\n" + bulkMeta("Draft", "Birch"), nil},
		record{"SWE/c", "closes: 2026-11-22\n" + bulkMeta("Draft", "Acorn"), nil}))
	middle := pane(t, s.get("/preparing?app=SWE%2Fb", ""))
	says(t, middle, "2 of 3", `aria-label="Previous: Acme"`, `aria-label="Next: Acorn"`)
	_, last := s.fetch(address(t, middle, "href", "app=SWE%2Fc"))
	says(t, last, "3 of 3", `<span class="button quiet off" aria-hidden="true">Next`)
	filtered := pane(t, s.get("/preparing?q=ac&app=SWE%2Fa", ""))
	says(t, filtered, "1 of 2", `aria-label="Next: Acorn"`)
	if next := address(t, filtered, "href", "app=SWE%2Fc"); !strings.Contains(next, "q=ac") {
		t.Errorf("Next drops the filter: %s", next)
	}
	if back := address(t, filtered, "href", "/preparing"); strings.Contains(back, "app=") || !strings.Contains(back, "q=ac") {
		t.Errorf("the way back is %s, want the list as it was left", back)
	}
}

// Two records of one role are easy to make when two sites carry the ad.
func TestARecordSaysWhenAnotherIsTheSameRole(t *testing.T) {
	t.Parallel()
	s := startLists(t, workspaceWith(t,
		record{"SWE/a", bulkMeta("Lead", "Acme"), nil},
		record{"SWE/b", bulkMeta("Applied", "ACME"), nil},
		record{"SWE/c", bulkMeta("Lead", "Birch"), nil}))
	says(t, pane(t, s.get("/leads?app=SWE%2Fa", "")), "This may be the same role as", "app=SWE%2Fb", "at Applied.")
	silent(t, pane(t, s.get("/leads?app=SWE%2Fc", "")), "This may be the same role as")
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
	for _, target := range []string{"/preparing?app=SWE%2Ffern", "/leads?app=SWE%2Ffern"} {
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
	jd := pane(t, s.get("/preparing?app=SWE%2Ffern", ""))
	for _, want := range []string{
		"&lt;script&gt;alert", "&lt;img src=", "&lt;div hx-post=", // raw HTML is text
		"click", "relative", "reference", "logo", // the words of a dropped link or image stay
		`<a href="https://example.test/more" target="_blank" rel="noopener noreferrer">good</a>`,
		`<a href="https://example.test/auto" target="_blank" rel="noopener noreferrer">`,
		`<div class="table-wrap"><table>`,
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
	for _, target := range []string{"/preparing", "/preparing?app=SWE%2Ffern"} {
		if page := s.get(target, ""); strings.Contains(page, "TOP SECRET") {
			t.Errorf("%s: a linked file is read", target)
		}
	}
	if res, page := s.fetch(s.base + "/files/read?app=SWE%2Ffern&name=jd.md"); res.StatusCode != http.StatusNotFound || strings.Contains(page, "TOP SECRET") {
		t.Errorf("the reader follows a link: %d", res.StatusCode)
	}
	if res, _ := s.post(s.base+"/record/note?app=SWE%2Ffern", "application/x-www-form-urlencoded", strings.NewReader("note=Hello&was=")); res.StatusCode != http.StatusOK {
		t.Errorf("a refused note: %d", res.StatusCode)
	}
	if text, err := os.ReadFile(secret); err != nil || string(text) != "TOP SECRET\n" {
		t.Errorf("a note was added through a link: %q, %v", text, err)
	}
}

func TestHeaderFactsAndTimeline(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t, record{"SWE/fern", `title: Platform Engineer
company: Fern Systems
track: SWE
url: https://example.test/fern
source: seek
recruiter: Wattle Talent
location: Melbourne
work_arrangement: hybrid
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
  - {status: Interviewing, at: 2026-10-28T01:00:00Z}
`, nil})
	s := startLists(t, root)
	record := pane(t, s.get("/applications?app=SWE%2Ffern", ""))
	facts := between(t, record, `<dl class="facts">`, `</dl>`)
	says(t, facts, "Interviewing", "<dt>Where</dt>", "Melbourne, hybrid, contract, 6 months", "$900/day AUD")
	says(t, record, "<h1>Fern Systems</h1>", "Through Wattle Talent, found on SEEK.")
	says(t, between(t, record, `<div class="moment">`, `<div class="actions">`), "4 Nov", "interview", "Phone screen. This is the first time you talk, and nothing is written to rehearse.")
	says(t, between(t, record, `<ul class="people">`, `</ul>`), "Sam Lake", "Recruiter", `href="mailto:sam@example.test"`)
	// What happened, today and what is booked, in the order of the days.
	run := between(t, record, `<ol class="run">`, `</ol>`)
	last := -1
	for _, stop := range []string{"<strong>Lead</strong>", "<strong>Applied</strong>", "<strong>Interviewing</strong>", "<strong>Today</strong>", "<strong>Interview</strong>"} {
		at := strings.Index(run, stop)
		if at <= last {
			t.Errorf("%s is missing or out of order in %s", stop, run)
		}
		last = max(last, at)
	}
	says(t, run, "48 days")
	says(t, between(t, record, `id="ad"`, `</section>`), `href="https://example.test/fern" target="_blank" rel="noopener noreferrer"`)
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
	const at = "/preparing?app=SWE%2Ffern"
	form := recordPart(t, s.get(at, ""), "notes")
	action, was := address(t, form, "hx-post", "/record/note?"), between(t, form, `name="was" value="`, `"`)

	// Someone else writes while the page is open: nothing is overwritten, what was typed stays.
	writeFile(t, notes, "Changed elsewhere.\n")
	refused := s.formOn(at, action, url.Values{"was": {was}, "note": {"Ask about on-call."}})
	if read() != "Changed elsewhere.\n" || !strings.Contains(refused, `id="note-error" role="alert"`) || !strings.Contains(refused, ">Ask about on-call.</textarea>") {
		t.Fatalf("a changed file: notes %q, form %s", read(), refused)
	}
	saved := s.formOn(at, action, url.Values{"was": {between(t, refused, `name="was" value="`, `"`)}, "note": {"Ask about on-call."}})
	if want := "Changed elsewhere.\n\n## 1 Nov 2026\n\nAsk about on-call.\n"; read() != want {
		t.Errorf("notes.md is %q, want %q", read(), want)
	}
	// The answer redraws the record it was written on.
	says(t, between(t, saved, `id="record-body"`, `class="record-side"`), "1 Nov 2026", "Ask about on-call.", "Changed elsewhere.")
	s.form(address(t, saved, "hx-post", "/undo"), nil)
	if read() != "Changed elsewhere.\n" {
		t.Errorf("after Undo notes.md is %q", read())
	}

	says(t, s.formOn(at, action, url.Values{"was": {""}, "note": {"  "}}), `id="note-error" role="alert"`)
	// Only the upload may send more than a form does.
	res, _ := s.post(action, "application/x-www-form-urlencoded", strings.NewReader("note="+strings.Repeat("a", 2<<20)))
	if res.StatusCode != http.StatusRequestEntityTooLarge {
		t.Errorf("a 2 MB note: status %d", res.StatusCode)
	}
}

// Edit all opens the whole file, and refuses one another program changed since.
func TestEditAllNotes(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t, record{"SWE/fern", draftMeta, map[string]string{"notes.md": "Old thought.\n"}})
	notes := filepath.Join(root, "jobs", "SWE", "fern", "notes.md")
	s := startLists(t, root)
	const at = "/preparing?app=SWE%2Ffern"
	_, dialog := s.fetch(address(t, s.get(at, ""), "hx-get", "/record/notes"))
	says(t, dialog, "Old thought.")
	action, sent := address(t, dialog, "hx-post", "/record/notes"), hiddenValues(dialog)
	field := regexp.MustCompile(`<textarea[^>]* name="([^"]+)"`).FindStringSubmatch(dialog)
	if field == nil {
		t.Fatal("no box for the notes")
	}
	sent.Set(field[1], "New thought.")
	saved := s.formOn(at, action, sent)
	if text, _ := os.ReadFile(notes); string(text) != "New thought.\n" {
		t.Errorf("notes.md is %q", text)
	}
	says(t, s.formOn(at, action, sent), `role="alert"`, "New thought.") // the form is a version behind
	s.form(address(t, saved, "hx-post", "/undo"), nil)
	if text, _ := os.ReadFile(notes); string(text) != "Old thought.\n" {
		t.Errorf("after Undo notes.md is %q", text)
	}
}

func TestRecordOpensFromEveryList(t *testing.T) {
	s := startLists(t, testenv.ImportedFixture(t, fixture))
	for _, path := range []string{"/leads", "/preparing", "/applications", "/search?q=a"} {
		list := s.get(path, "")
		if path == "/leads" { // a Lead opens in its row first, and its page from there
			_, list = s.fetch(address(t, list, "hx-get", "open="))
		}
		row := address(t, list, "href", "app=")
		_, page := s.fetch(row)
		says(t, pane(t, page), `id="record-body"`, `id="record-back"`, `<dl class="facts">`)
	}
}

// What was sent is a fact only while the Application is Applied or later: one moved back to
// Draft was not sent (D2).
func TestSentFilesShowOnlyOnceSent(t *testing.T) {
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
	silent(t, pane(t, draft.get("/preparing?app=SWE%2Fback", "")), "What you sent")
	sent := startLists(t, workspaceWith(t, record{"SWE/sent", strings.Replace(back, "status: Draft", "status: Applied", 1), nil}))
	says(t, pane(t, sent.get("/applications?app=SWE%2Fsent", "")), "What you sent", "No files were recorded for this one.")
}

// A date that has passed asks how it went, and one of a closed record is not happening.
func TestPastAndClosedDatesStayInView(t *testing.T) {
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
next_step: {at: 2026-12-01, what: Panel}
status_log:
  - {status: Lead, at: 2025-12-01}
  - {status: Applied, at: 2026-01-01}
  - {status: Rejected, at: 2026-06-01}
close_reason: salary
`, nil},
	)
	s := startLists(t, root)
	past := s.get("/applications?app=SWE%2Fpast", "")
	says(t, pane(t, past), "The interview has passed. How did it go?")
	says(t, recordPart(t, past, "dates"), "1 Oct", "10:30", "Phone screen", "Nothing recorded yet.")
	closed := s.get("/applications?view=closed&app=SWE%2Fclosed", "")
	says(t, pane(t, closed), "They said no over salary, 151 days after you applied.", `<ol class="run ended">`)
	silent(t, pane(t, closed), "Reschedule", "Add a date")
}

// The history's order goes by the day it shows, which is the Owner's and not UTC's: here a
// move early on 2 October is still 1 October in UTC, the day of the follow-up before it.
func TestHistoryIsInTheOrderOfTheDaysItShows(t *testing.T) {
	t.Parallel()
	east := time.FixedZone("UTC+10", 10*60*60)
	root := workspaceWith(t, record{"SWE/fern", `title: Platform Engineer
company: Fern Systems
track: SWE
followed_up: 2026-10-01
status_log:
  - {status: Lead, at: 2025-09-01T01:00:00Z}
  - {status: Applied, at: 2026-09-10T01:00:00Z}
  - {status: Interviewing, at: 2026-10-01T22:00:00Z}
`, nil})
	r := startIn(t, root, screens.WithClock(func() time.Time { return time.Date(2026, time.October, 5, 9, 0, 0, 0, east) }))
	s := signed{r, r.signIn()}
	history := between(t, pane(t, s.get("/applications?app=SWE%2Ffern", "")), `<ol class="log">`, `</ol>`)
	last := -1
	// Two days of different years never read alike (D3).
	for _, want := range []string{"2 Oct</span><span>Interviewing", "1 Oct</span><span>Followed up", "10 Sep</span><span>Applied", "1 Sep 2025</span><span>Saved as a Lead"} {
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

func TestNotesDistinguishEmptyFromUnreadable(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t, record{"SWE/fern", draftMeta, nil})
	s := startLists(t, root)
	const route = "/preparing?app=SWE%2Ffern"
	silent(t, recordPart(t, s.get(route, ""), "notes"), "notes.md", "Edit all")
	notes := filepath.Join(root, "jobs", "SWE", "fern", "notes.md")
	writeFile(t, notes, "Ask about on-call.\n")
	says(t, recordPart(t, s.get(route, ""), "notes"), "Ask about on-call.", "Edit all")
	writeFile(t, notes, strings.Repeat("x", (1<<20)+1))
	says(t, recordPart(t, s.get(route, ""), "notes"), "notes.md is too large to show here.")
}

// The ad shows its stored values in words, not their meta.yml spelling (D15).
func TestJobAdValuesAreWords(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t, record{"SWE/ad", `title: Platform Engineer
company: Fern Systems
track: SWE
sponsorship: not-offered
jd_completeness: summary
listing: live
aggregator_url: https://jobs.example.test/a/b
status_log:
  - {status: Lead, at: 2026-01-01}
`, map[string]string{"jd.md": "Job text.\n"}})
	s := startLists(t, root)
	ad := recordPart(t, s.get("/leads?app=SWE%2Fad", ""), "ad")
	says(t, ad, "Not offered", "Live, not checked", "Only part of this ad was saved.", `target="_blank" rel="noopener noreferrer">jobs.example.test</a>`, "Job text.")
	silent(t, ad, "not-offered", ">live<")
}

// An ad that was not kept can be pasted in, and only while there is none.
func TestPasteTheAd(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t, record{"SWE/fern", draftMeta, nil})
	s := startLists(t, root)
	const at = "/preparing?app=SWE%2Ffern"
	action := address(t, recordPart(t, s.get(at, ""), "ad"), "hx-post", "/record/ad")
	saved := s.formOn(at, action, url.Values{"ad": {"Run the platform."}})
	says(t, saved, "Run the platform.")
	jd := filepath.Join(root, "jobs", "SWE", "fern", "jd.md")
	if text, _ := os.ReadFile(jd); string(text) != "Run the platform.\n" {
		t.Errorf("jd.md is %q", text)
	}
	s.formOn(at, action, url.Values{"ad": {"Something else."}})
	if text, _ := os.ReadFile(jd); string(text) != "Run the platform.\n" {
		t.Errorf("a second paste wrote over the ad: %q", text)
	}
}
