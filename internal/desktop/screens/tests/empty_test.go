package screens_test

import (
	"database/sql"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/doctor"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// The empty and first-run states (internal/desktop/screens/empty.go).

// missing is a PATH lookup that finds nothing, counting how often it is asked.
func missing(calls *int32) doctor.LookupPath {
	return func(string) (string, error) {
		atomic.AddInt32(calls, 1)
		return "", errors.New("not found")
	}
}

// emptyRun is a server on a Workspace with no Applications, with its setup checks faked.
func emptyRun(t *testing.T, root string, calls *int32) *run {
	t.Helper()
	return startIn(t, root,
		screens.WithClock(func() time.Time { return listNow }),
		screens.WithWatchWindow(10*time.Millisecond),
		screens.WithSetup(doctor.Setup{Workspace: root, ConfigPath: "/xdg/rolecall/config.toml"}, missing(calls)))
}

// A Workspace with no Applications is first run: the design's wording, the one Add action,
// and the read-only doctor summary, whose setup warnings are warnings and never errors.
func TestEmptyWorkspaceShowsTheFirstActionAndSetupSummary(t *testing.T) {
	// The MCP check looks for `rolecall` on the real PATH, so it is warned about only when
	// none is there; a machine that has installed rolecall must not change the answer.
	t.Setenv("PATH", t.TempDir())
	root := t.TempDir()
	var calls int32
	s := emptyRun(t, root, &calls)
	page := s.page("/today")

	for _, want := range []string{
		"This page is blank. One role is enough to start it.",
		"Write down a role you are looking at",
		`hx-post="` + s.base + `/leads/add" hx-target="#dialog-body"`,
		`<a class="button button-outline" href="` + s.base + `/profile">Add your details</a>`,
		"What this computer still needs",
		// Setup that is not done is a warning.
		`<ul class="warning">`,
		"Plugin path: Set plugin in /xdg/rolecall/config.toml or ROLECALL_PLUGIN",
		"MCP server",
		// The one action for documents or a Sweep is to connect an AI client
		// (docs/reference/mcp.md and the doctor's MCP check).
		`/settings?page=connect-ai-client">How to connect</a>`,
		doctor.MCPDocsURL,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the empty Workspace page lacks %q", want)
		}
	}
	// Never a Build or Open Harness button: the AI client does that work.
	for _, banned := range []string{"Open Harness", "Build PDFs", ">Build<", "Harness command", "claude mcp add"} {
		if strings.Contains(page, banned) {
			t.Errorf("the empty Workspace page offers %q", banned)
		}
	}
	if atomic.LoadInt32(&calls) == 0 {
		t.Error("the setup summary ran no check")
	}
}

// doctor runs only for the summary: once per run, and never on a page that shows none.
func TestSetupSummaryRunsDoctorOnceAndNotWithoutApplications(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	var calls int32
	s := emptyRun(t, root, &calls)
	s.page("/today")
	first := atomic.LoadInt32(&calls)
	s.page("/leads")
	if atomic.LoadInt32(&calls) != first {
		t.Errorf("doctor ran again on a second page: %d, then %d", first, atomic.LoadInt32(&calls))
	}

	// A Workspace with an Application shows no summary, and runs no check.
	busy := t.TempDir()
	write(t, filepath.Join(busy, "jobs", "SWE", "acme", "meta.yml"), meta("Acme Example", "Lead", "closes: 2026-11-03"))
	var busyCalls int32
	b := emptyRun(t, busy, &busyCalls)
	if page := b.page("/today"); strings.Contains(page, "What this computer still needs") {
		t.Error("a Workspace with Applications shows the first-run summary")
	}
	if atomic.LoadInt32(&busyCalls) != 0 {
		t.Errorf("doctor ran %d times without an empty Workspace", atomic.LoadInt32(&busyCalls))
	}
}

// The first page's form adds the role and Today is drawn with it. A role refused opens the Add
// dialog with what was typed.
func TestTheFirstRoleIsAddedFromTheFirstPage(t *testing.T) {
	t.Parallel()
	r, cookie, _ := addServerAfter(t, "", nil)
	s := signed{r, cookie}
	form := between(t, s.get("/today", ""), `<form class="first-add"`, "</form>")
	sent := url.Values{"company": {"Fern Systems"}, "closes": {"soonish"}}
	for _, name := range []string{"nonce", "from", "track"} {
		sent.Set(name, hiddenValue(t, form, name))
	}
	says(t, s.form(s.base+"/leads/add", sent), "Fern Systems", `id="add-title"`, `aria-invalid="true"`, "soonish")
	sent.Set("title", "Platform engineer")
	sent.Set("closes", "")
	added := s.form(s.base+"/leads/add", sent)
	says(t, added, `<div id="today"`, `hx-swap-oob="true"`, "Leads to decide", "Fern Systems")
	silent(t, added, "This page is blank")
	silent(t, s.get("/today", ""), "This page is blank")
}

// Each empty view says why and offers a next action.
func TestEachEmptyViewSaysWhy(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	write(t, filepath.Join(root, "jobs", "SWE", "sent", "meta.yml"), meta("Sent Example", "Applied"))
	s := emptyRun(t, root, new(int32))
	for _, tc := range []struct{ target, heading, next string }{
		{"/leads", "No Leads to decide", "Add an ad you are looking at."},
		{"/leads?view=dismissed", "Nothing dismissed", "can be restored."},
		{"/leads?view=filtered", "Nothing filtered", "listed here with the reason."},
		{"/preparing", "Nothing in preparation", "Go to Leads</a>"},
		{"/interviews", "No interviews or offers yet", "Go to Waiting to hear</a>"},
		{"/applications?view=closed", "Nothing closed", "All applications</a>"},
	} {
		says(t, s.page(tc.target), tc.heading, tc.next, `hx-get="`+s.base+`/leads/add"`)
	}
	other := t.TempDir()
	write(t, filepath.Join(other, "jobs", "SWE", "lead", "meta.yml"), meta("Lead Example", "Lead"))
	says(t, emptyRun(t, other, new(int32)).page("/waiting"), "Nothing waiting", "Go to Preparing</a>")
}

// A filter or search with no match is the design's wording, with Clear filters.
func TestFilterWithNoMatchOffersClearFilters(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	write(t, filepath.Join(root, "jobs", "SWE", "acme", "meta.yml"), meta("Acme Example", "Lead"))
	s := emptyRun(t, root, new(int32))
	says(t, s.page("/leads?q=zzz"), "No matches", "Clear filters", "/search?q=zzz")
	says(t, s.page("/search?q=zzz"), "Nothing matches “zzz”", "Try one word, a first name, or a place.")
}

// A Today with nothing booked says so, and points at the ads that closed.
func TestTodayEmptyStates(t *testing.T) {
	t.Parallel()
	quiet := t.TempDir()
	write(t, filepath.Join(quiet, "jobs", "SWE", "acme", "meta.yml"), meta("Acme Example", "Lead"))
	says(t, emptyRun(t, quiet, new(int32)).page("/today"), "Nothing is booked today.",
		"Nothing is dated. A closing date or an interview shows here.", "days after you apply.", "Leads to decide", "Acme Example")

	expired := t.TempDir()
	write(t, filepath.Join(expired, "jobs", "SWE", "old", "meta.yml"), meta("Old Example", "Lead", "closes: 2026-10-01"))
	page := emptyRun(t, expired, new(int32)).page("/today")
	says(t, page, `<a href="#missed">One ad</a> closed before you applied.`)
	says(t, between(t, page, `id="missed"`, "</details>"), "Old Example", ">Dismiss</button>", ">Change date</button>")
	silent(t, page, "Leads to decide") // it has closed, so there is nothing to decide
}

// An unreadable Application names its folder, and never the record's contents, and offers
// Rescan.
func TestUnreadableRecordShowsPathAndLineOnly(t *testing.T) {
	t.Parallel()
	root := testenv.ImportedFixture(t, fixture)
	s := emptyRun(t, root, new(int32))
	damage(t, root, "SWE/fern")
	page := s.page("/leads?app=SWE%2Ffern")
	for _, want := range []string{
		"Can’t read SWE/fern",
		"jobs/SWE/fern",
		`<button type="button" class="button-outline" hx-post="` + s.base + `/rescan" hx-swap="none">Rescan</button>`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the unreadable record lacks %q", want)
		}
	}
	// The record's own text is never shown.
	for _, secret := range []string{"SECRET", "closes: "} {
		if strings.Contains(page, secret) {
			t.Errorf("the unreadable record shows the file's contents: %q", secret)
		}
	}
}

// The setup summary is a disclosure the Owner can collapse: dismissing it needs no config
// key.
func TestSetupSummaryIsDismissibleWithoutAConfigKey(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	var calls int32
	s := emptyRun(t, root, &calls)
	page := s.page("/today")
	if !strings.Contains(page, `<details class="setup-summary fold-line" id="setup-summary">`) {
		t.Error("optional setup should start collapsed")
	}
	if strings.Contains(page, "first_run") || strings.Contains(page, "dismissed") {
		t.Error("dismissing the summary would need a stored flag")
	}
	// No config.toml is written for it.
	if _, err := os.Stat(filepath.Join(root, "config.toml")); err == nil {
		t.Error("a config.toml was written for the summary")
	}
}

// In a SQLite Workspace the record is a database row: the unreadable state names the
// Application folder, not a meta.yml, and offers no editor for a file nothing reads.
func TestUnreadableSQLiteRecordNamesNoFile(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	ws := openProduction(t, root)
	db, err := sql.Open("sqlite", filepath.Join(root, "rolecall.sqlite")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec("UPDATE applications SET closes='soon' WHERE folder='jobs/SWE/fern'"); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	page := signedInMover(t, startWithStore(t, ws), root).get("/leads?app=SWE%2Ffern")
	says(t, page, "Can’t read SWE/fern", "jobs/SWE/fern")
	for _, wrong := range []string{"meta.yml", "Open in editor", "Open this file"} {
		if strings.Contains(page, wrong) {
			t.Errorf("the unreadable SQLite record shows %q", wrong)
		}
	}
}
