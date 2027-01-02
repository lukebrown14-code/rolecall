package screens

import (
	"html/template"
	"io/fs"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// The showcase draws every shared part, through the shell, in the two frames. It exists
// only here: no route serves it. To look at it in a browser, set ROLECALL_SHOWCASE to an
// empty folder, run this test and serve the folder:
//
//	ROLECALL_SHOWCASE=/tmp/showcase go test ./internal/desktop/screens -run Showcase
//	python3 -m http.server -d /tmp/showcase   # then queue.html and desk.html
const showcaseEnv = "ROLECALL_SHOWCASE"

type showcaseQueue struct {
	splitFrame
	Search  searchField
	Selects []selectBox
	Rows    []queueRow
	Tabs    tabStrip
}

type showcaseDesk struct {
	Nav     deskNav
	Choice  *choiceControl
	Fields  []field
	Selects []selectBox
	Meters  []meter
	Report  []reportRow
	Empty   emptyState
	Error   errorState
	Undo    *undoAction
}

type showcaseDialog struct {
	Fields  []field
	Actions dialogActions
}

func showcase(t *testing.T) map[string]string {
	t.Helper()
	a := &app{workspace: &store.Store{}, postToken: strings.Repeat("0", 64)}
	parse := func(files ...string) *template.Template {
		tpl := a.parse(files...)
		for _, name := range []string{"testdata/showcase_queue.html", "testdata/showcase_desk.html"} {
			if len(files) > 0 && strings.HasSuffix(files[0], "split.html") != strings.HasSuffix(name, "queue.html") {
				continue
			}
			content, err := os.ReadFile(name)
			if err != nil {
				t.Fatal(err)
			}
			template.Must(tpl.New(filepath.Base(name)).Parse(string(content)))
		}
		return tpl
	}
	undo := &undoAction{Label: "Fern & Fig · Follow-up recorded", Href: a.path("/undo")}
	pages := map[string]string{}
	page := func(name string, tpl *template.Template, s screen, data any) {
		w := httptest.NewRecorder()
		a.render(w, tpl, s, data)
		if w.Code != 200 {
			t.Fatalf("%s: status %d: %s", name, w.Code, w.Body)
		}
		pages[name] = w.Body.String()
	}

	two := meter{Done: 1, Total: 2, Label: "1 of 2 files available"}
	four := meter{Done: 3, Total: 4, Label: "3 of 4 steps done"}
	page("queue.html", parse("templates/split.html"), todayScreen, showcaseQueue{
		splitFrame: splitFrame{Record: "Platform/fern-fig"},
		Search:     searchField{Label: "Filter", Name: "Filter Today by company or title", Placeholder: "Company or title"},
		Selects: []selectBox{
			{ID: "view", Name: "view", Label: "View", Bare: true, Options: []choice{{"today", "Today"}, {"soon", "Closing soon"}}, Selected: "today"},
			{ID: "track", Name: "track", Label: "Track", Bare: true, Options: []choice{{"", "All Tracks"}, {"SWE", "SWE"}}},
			{ID: "sort", Name: "sort", Label: "Sort", Bare: true, Options: []choice{{"soonest", "Soonest"}, {"company", "Company"}}, Selected: "soonest"},
		},
		Rows: []queueRow{
			{App: "Platform/fern-fig", Href: a.path("/today?app=Platform%2Ffern-fig"), Company: "Fern & Fig", Title: "Infrastructure Engineer", Tag: "Applied", Task: "Follow-up · 26 Nov", Current: true},
			{App: "SWE/orbit-loom", Href: a.path("/today?app=SWE%2Forbit-loom"), Company: "Orbit Loom", Title: "Staff Software Engineer, Data Infrastructure and Developer Experience", Meter: &two, Note: "Melbourne · Hybrid", Detail: "16 Dec"},
			{App: "SWE/paper-kite", Href: a.path("/today?app=SWE%2Fpaper-kite"), Company: "Paper Kite", Title: "API Engineer", Tag: "Good fit", Task: "Closes 19 Dec", Detail: "19 Dec"},
		},
		Tabs: tabStrip{Label: "Application sections", Target: "#reading", Current: "overview", Tabs: []readingTab{
			{ID: "overview", Label: "Overview", Href: a.path("/today?tab=overview")},
			{ID: "jd", Label: "JD", Href: a.path("/today?tab=jd")},
			{ID: "notes", Label: "Notes", Href: a.path("/today?tab=notes"), Count: 2},
		}},
	})

	statuses := []choice{{"", "Choose status"}, {"Draft", "Draft"}, {"Applied", "Applied"}}
	desk := showcaseDesk{
		Nav: deskNav{Label: "Profile sections", Current: "Contact", Groups: []deskGroup{{Name: "About you", Links: []deskLink{
			{Name: "Contact", Value: "Ada Quill", Href: "#main", Current: true}, {Name: "Headlines", Href: "#main"}}}}},
		Choice: choices(post{ID: "theme", Action: a.path("/settings/config")}, "Theme", "value", []choice{{"light", "Light"}, {"dark", "Dark"}}, "dark").Choice,
		Fields: []field{
			{ID: "company", Name: "company", Label: "Company", Value: "Fern & Fig", Required: true},
			{ID: "closes", Name: "closes", Label: "Closing date", Value: "31 Feb", Error: "Enter a valid date, for example 15 Dec."},
			{ID: "url", Name: "url", Label: "Job ad URL", Kind: kindURL, Placeholder: "https://", Hint: "Optional"},
			{ID: "note", Name: "note", Label: "Note", Kind: kindTextarea, Placeholder: "Research, questions or next conversation"},
		},
		Selects: []selectBox{
			{ID: "status", Name: "status", Label: "New status", Options: statuses, Selected: "Draft"},
			{ID: "fit", Name: "fit", Label: "Fit", Options: []choice{{"", "Not assessed"}}, Error: "Choose a Fit."},
		},
		Meters: []meter{two, four},
		Report: []reportRow{{Label: "Lead", Count: 18, Total: 18}, {Label: "Applied", Count: 5, Total: 18}, {Label: "Offer", Count: 1, Total: 180}},
		Empty:  emptyState{Heading: "No matching applications", Text: "Try another company, title or Track.", Primary: &emptyAction{Label: "Add a lead", Get: a.path("/leads/add")}, Actions: []link{{"Clear filters", a.path("/leads")}}, Setup: &setupSummary{Missing: []string{"Plugin — set plugin in config.toml"}, Connect: a.settingsHref(settingsView{Page: pageConnectAI})}},
		Error:  errorState{Heading: "Can’t read SWE / Cedar Lake", Problem: "An indented field belongs inside the status log.", File: "jobs/SWE/cedar-lake/meta.yml", Line: 4, Rescan: true, Actions: []link{{"Try again", a.path("/leads")}}},
		Undo:   undo,
	}
	page("desk.html", parse("templates/desk.html", "templates/empty.html"), profileScreen, desk)

	part := func(name, template string, data any) {
		w := httptest.NewRecorder()
		draw(w, parse("templates/desk.html", "templates/empty.html"), template, data)
		if w.Code != 200 {
			t.Fatalf("%s: status %d: %s", name, w.Code, w.Body)
		}
		pages[name] = w.Body.String()
	}
	// A dialog's ids differ from the page's behind it.
	part("dialog", "dialog", showcaseDialog{Fields: []field{{ID: "reason", Name: "reason", Label: "Close reason · optional", Value: "Budget"}}, Actions: dialogActions{Commit: "Move to Withdrawn"}})
	part("dialog-refused", "dialog", showcaseDialog{Fields: []field{{ID: "when", Name: "when", Label: "New date", Value: "31 Feb", Error: "Enter a valid date."}}, Actions: dialogActions{Commit: "Save", Error: "Nothing was saved."}})
	part("feedback", "feedback", feedback{Message: "Fern & Fig · Follow-up recorded", Undo: undo})
	part("feedback-plain", "feedback", feedback{Message: "Note saved"})
	return pages
}

func TestShowcaseDrawsEveryPart(t *testing.T) {
	pages := showcase(t)
	for page, wants := range map[string][]string{
		"queue.html": {
			`<div class="split" data-screen="today" data-pane="record">`, `data-pane-switch`, `class="search-field"`,
			`<input type="search" id="q" name="q" value="" placeholder="Company or title" aria-label="Filter Today by company or title"`,
			`<select id="view" name="view" aria-label="View">`, `<option value="today" selected>Today</option>`,
			`id="row-Platform/fern-fig" href="/today?app=Platform%2Ffern-fig" aria-current="true"`,
			`<span class="queue-task">Follow-up · 26 Nov</span>`, `<span class="meter" role="img" aria-label="1 of 2 files available"><i class="filled"></i><i></i><b>1/2</b></span>`,
			`<button type="button" id="tab-overview" aria-pressed="true" hx-get="/today?tab=overview" hx-target="#reading"`,
			`id="tab-jd" aria-pressed="false"`, `>Notes<sup>2</sup></button>`,
			`hx-select-oob="#row-list,#pane-name,#queue-foot"`, `data-rolecall-app="Platform/fern-fig"`, `data-rolecall-apps`,
			// A button in the record must not take the live refresh's target and swap.
			`hx-swap="outerHTML" hx-disinherit="hx-target hx-select hx-swap">`,
			// The counts under the queue follow a live refresh as the rows do.
			`hx-select-oob="#queue-foot" hx-swap="innerHTML"`, `<div id="queue-foot" class="queue-foot"><span>3 applications</span>`,
			`<strong id="pane-name">Fern &amp; Fig</strong>`,
		},
		"desk.html": {
			`<nav class="directory desk-nav" aria-label="Profile sections">`, `<a href="#main" aria-current="page">Contact<small>Ada Quill</small></a>`, `<a href="#main">Headlines</a>`,
			`<button type="submit" class="choice" id="theme-1" name="value" value="dark" aria-pressed="true">Dark</button>`,
			`<input id="closes" name="closes" type="text" value="31 Feb" placeholder="" aria-invalid="true" aria-describedby="closes-error" autofocus>`,
			`<span class="error-text" id="closes-error">Enter a valid date, for example 15 Dec.</span>`,
			`aria-describedby="url-hint">`, `<textarea id="note" name="note"`,
			`<select id="fit" name="fit" aria-invalid="true" aria-describedby="fit-error" autofocus>`,
			`<div class="report-row">`, `<div class="state">`, `jobs/SWE/cedar-lake/meta.yml · line 4`,
			`<button type="button" class="button-primary" hx-get="/leads/add" hx-target="#dialog-body"`,
			`<details class="setup-summary">`, `<summary>Set up Rolecall for document tools and AI</summary>`, `/settings?page=connect-ai-client">Connect your AI client</a>`,
			`<button type="button" class="button-outline" data-leaves hx-post="/rescan" hx-swap="none">Rescan</button>`,
			`Undo last change<small>Fern &amp; Fig · Follow-up recorded</small>`,
		},
		"dialog": {
			`<h2 id="dialog-title">Move Fern &amp; Fig</h2>`, `form="dialog-close" aria-label="Close"`,
			`data-discard hidden`, `<button type="submit" class="button-primary">Move to Withdrawn</button>`,
		},
		"dialog-refused": {`data-discard data-draft hidden`, `role="alert" data-dialog-error>Nothing was saved.</p>`},
		"feedback": {
			`<div hx-swap-oob="innerHTML:#feedback"><div class="feedback-box"><span>Fern &amp; Fig · Follow-up recorded</span><button type="button" hx-post="/undo"`,
			`<div hx-swap-oob="outerHTML:#more-undo"><div id="more-undo" class="more-undo"><button`,
		},
	} {
		for _, want := range wants {
			if !strings.Contains(pages[page], want) {
				t.Errorf("%s lacks %s", page, want)
			}
		}
	}
	// A message with nothing to undo leaves the last undoable change under More.
	if strings.Contains(pages["feedback-plain"], "more-undo") {
		t.Error("a message with no Undo replaces the slot under More")
	}
	// The policy in security.go allows no inline script or style.
	inline := regexp.MustCompile(`(?i)<[^>]*\s(style|on[a-z]+)\s*=|<style|<script>|javascript:`)
	for name, page := range pages {
		if found := inline.FindString(page); found != "" {
			t.Errorf("%s has inline script or style: %s", name, found)
		}
	}
	if dir := os.Getenv(showcaseEnv); dir != "" {
		writeShowcase(t, dir, pages)
	}
}

// writeShowcase puts the pages beside the static files, as a browser would get them.
func writeShowcase(t *testing.T, dir string, pages map[string]string) {
	t.Helper()
	static, err := fs.Sub(staticFiles, "static")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.CopyFS(filepath.Join(dir, "static"), static); err != nil {
		t.Fatal(err)
	}
	for name, page := range pages {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(page), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

// A report of more records than a strip can show keeps its proportions, and neither hides
// a small count nor shows a short one as whole.
func TestReportStripSegments(t *testing.T) {
	filled := func(r reportRow) (on, all int) {
		for _, s := range r.Segments() {
			if s {
				on++
			}
		}
		return on, len(r.Segments())
	}
	for _, tc := range []struct{ count, total, on, all int }{
		{0, 0, 0, 0},
		{2, 5, 2, 5},
		{40, 40, 40, 40},
		{0, 500, 0, 40},
		{1, 500, 1, 40},
		{250, 500, 20, 40},
		{499, 500, 39, 40},
		{500, 500, 40, 40},
	} {
		if on, all := filled(reportRow{Count: tc.count, Total: tc.total}); on != tc.on || all != tc.all {
			t.Errorf("%d of %d draws %d of %d segments, want %d of %d", tc.count, tc.total, on, all, tc.on, tc.all)
		}
	}
}
