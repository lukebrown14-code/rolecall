package ui_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/exp/teatest/v2"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/sweep"
	"github.com/lukebrown14-code/rolecall/internal/ui"
)

// fakeWeb stands in for the web on the URL fetch path: it records the addresses asked for
// and answers each with the configured page.
type fakeWeb struct {
	mu     sync.Mutex
	calls  []string
	status int // 0 is 200
	page   string
	block  chan struct{} // when set, the reply waits for a close
}

func (f *fakeWeb) RoundTrip(r *http.Request) (*http.Response, error) {
	f.mu.Lock()
	f.calls = append(f.calls, r.URL.String())
	status, page, block := f.status, f.page, f.block
	f.mu.Unlock()
	if block != nil {
		<-block
	}
	if status == 0 {
		status = http.StatusOK
	}
	return &http.Response{StatusCode: status, Request: r, Header: http.Header{"Content-Type": {"text/html"}},
		Body: io.NopCloser(strings.NewReader(page))}, nil
}

// serveWeb sends every fetch of the test to a fakeWeb, so nothing reaches the network.
func serveWeb(t *testing.T) *fakeWeb {
	t.Helper()
	f := &fakeWeb{}
	t.Cleanup(sweep.WrapTransportForTests(func(*http.Transport) http.RoundTripper { return f }))
	return f
}

// longEnough pads an ad past the length a page needs to be read as one.
var longEnough = strings.Repeat("Run the fictional services of the team. ", 16)

// adPage is a page whose JSON-LD names a role, with body as the ad's text.
func adPage(t *testing.T, body, role, company, closes string) string {
	t.Helper()
	posting, err := json.Marshal(map[string]any{"@type": "JobPosting", "title": role,
		"hiringOrganization": map[string]string{"name": company}, "validThrough": closes})
	if err != nil {
		t.Fatal(err)
	}
	return `<script type="application/ld+json">` + string(posting) + `</script><body><p>` + body + `</p></body>`
}

// fetchHarness drives the TUI on a temp copy of the fixture Workspace with a fake web
// and a recording editor.
type fetchHarness struct {
	t      *testing.T
	root   string
	store  *store.Store
	tm     *driver
	web    *fakeWeb
	mu     sync.Mutex
	edited []string
}

func newFetchHarness(t *testing.T, opts ...ui.Option) *fetchHarness {
	t.Helper()
	h := &fetchHarness{t: t, root: t.TempDir(), web: serveWeb(t)}
	if err := os.CopyFS(h.root, os.DirFS("../../../fixtures/workspace")); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(h.root)
	if err != nil {
		t.Fatal(err)
	}
	h.store = s
	editor := func(c *exec.Cmd, done tea.ExecCallback) tea.Cmd {
		return func() tea.Msg {
			path := c.Args[len(c.Args)-1]
			h.mu.Lock()
			h.edited = append(h.edited, path)
			h.mu.Unlock()
			return done(os.WriteFile(path, []byte("Pasted JD"), 0600))
		}
	}
	base := []ui.Option{ui.WithEditor("myeditor"), ui.WithExternalRunner(editor)}
	h.tm = newDriver(t, h.root, fixtureClock, 120, 40, append(base, opts...)...)
	h.wait("Leads 7")
	return h
}

func (h *fetchHarness) wait(texts ...string) {
	h.t.Helper()
	view := h.tm.plain()
	for _, text := range texts {
		if !strings.Contains(view, text) {
			h.t.Fatalf("screen lacks %q:\n%s", text, view)
		}
	}
}

func (h *fetchHarness) enter() { h.tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter}) }
func (h *fetchHarness) tab()   { h.tm.Send(tea.KeyPressMsg{Code: tea.KeyTab}) }
func (h *fetchHarness) shiftTab() {
	h.tm.Send(tea.KeyPressMsg{Code: tea.KeyTab, Mod: tea.ModShift})
}
func (h *fetchHarness) editedNow() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return append([]string(nil), h.edited...)
}

func (h *fetchHarness) calls() []string {
	h.web.mu.Lock()
	defer h.web.mu.Unlock()
	return append([]string(nil), h.web.calls...)
}

// addURLLeads types a URL and starts the fetch in the Add form.
func (h *fetchHarness) openAddWithURL(url string) {
	h.tm.Type("a")
	h.wait("Add a Lead")
	h.tm.Type(url)
	h.enter()
}

// Add and Edit share one field order, URL first, so the fields sit in the same place.
func TestAddAndEditPutURLFirst(t *testing.T) {
	h := newFetchHarness(t)
	h.tm.Type("a")
	h.wait("Add a Lead")
	view := h.tm.plain()
	if u, ti := strings.Index(view, "URL"), strings.Index(view, "Title"); u < 0 || ti < 0 || u > ti {
		t.Fatalf("Add order: URL at %d, Title at %d:\n%s", u, ti, view)
	}
	h.tm.Send(tea.KeyPressMsg{Code: tea.KeyEscape}) // close Add

	h.tm.Type("e") // Edit the first Lead
	h.wait("Resume only")
	view = h.tm.plain()
	if u, ti := strings.Index(view, "URL"), strings.Index(view, "Title"); u < 0 || ti < 0 || u > ti {
		t.Fatalf("Edit order: URL at %d, Title at %d:\n%s", u, ti, view)
	}
}

func TestAddURLFetchFillsSignalsWritesJDAndSelectsRow(t *testing.T) {
	h := newFetchHarness(t)
	ad := longEnough + "You need a security clearance. We do not offer sponsorship."
	h.web.page = adPage(t, ad, "Site Reliability Engineer", "Acme", "2028-02-02")
	h.openAddWithURL("https://example.test/sre")
	h.wait("Site Reliability Engineer", "Acme", "2028-02-02", "requires an AU security clearance",
		"states sponsorship is not available", "⚠")

	for range 5 {
		h.tab() // URL → Title → Company → Track → Closes → Fit
	}
	h.enter() // save on the last field

	folder := filepath.Join(h.root, "jobs", "SWE", "acme-site-reliability-engineer-"+fixtureDay)
	if got := readFile(t, filepath.Join(folder, "jd.md")); got != ad {
		t.Fatalf("jd.md = %q", got)
	}
	if edited := h.editedNow(); len(edited) != 0 {
		t.Fatalf("editor opened after a successful fetch: %v", edited)
	}
	if calls := h.calls(); len(calls) != 1 || calls[0] != "https://example.test/sre" {
		t.Fatalf("fetched %v", calls)
	}
	if row := selectedRow(t, h.tm.plain()); !strings.HasPrefix(row, "Site Reliability Engineer") {
		t.Fatalf("selected row = %q", row)
	}
	// Signals are never written to the Application.
	if b := readFile(t, filepath.Join(folder, "meta.yml")); strings.Contains(b, "clearance") || strings.Contains(b, "sponsorship") {
		t.Fatalf("signals written to meta.yml:\n%s", b)
	}
}

func TestAddURLFetchFillsOnlyEmptyFields(t *testing.T) {
	h := newFetchHarness(t)
	h.web.page = adPage(t, longEnough, "Fetched Title", "Fetched Co", "2028-02-02")
	h.tm.Type("a")
	h.wait("Add a Lead")
	h.tm.Type("https://example.test/x")
	h.tab() // → Title
	h.tm.Type("My Title")
	h.tab() // → Company
	h.tm.Type("My Co")
	h.tab() // → Track
	h.tab() // → Closes
	h.tm.Type("2027-01-01")
	h.shiftTab() // → Track
	h.shiftTab() // → Company
	h.shiftTab() // → Title
	h.shiftTab() // → URL
	h.enter()    // fetch

	h.wait("My Title", "My Co", "2027-01-01")
	view := h.tm.plain()
	if strings.Contains(view, "Fetched Title") || strings.Contains(view, "Fetched Co") || strings.Contains(view, "2028-02-02") {
		t.Fatalf("fetch overwrote typed values:\n%s", chipped(view))
	}
}

func TestAddURLFetchReFetchesOnEdit(t *testing.T) {
	h := newFetchHarness(t)
	h.web.page = adPage(t, longEnough+"You must be an Australian citizen.", "Role A", "Co A", "")
	h.openAddWithURL("https://example.test/a")
	h.wait("requires Australian citizenship")

	h.web.page = adPage(t, longEnough+"You need a security clearance.", "Role A", "Co A", "")
	h.tm.Type("b") // edit the URL (focus is still on it)
	h.enter()      // fetch again
	h.wait("requires an AU security clearance")
	if calls := h.calls(); len(calls) != 2 {
		t.Fatalf("fetch calls = %d, want 2", len(calls))
	}
	if strings.Contains(h.tm.plain(), "requires Australian citizenship") {
		t.Fatal("stale signals survived the re-fetch")
	}
}

func TestAddURLFetchFailureShowsReasonAndOpensEditor(t *testing.T) {
	h := newFetchHarness(t)
	h.web.status = http.StatusForbidden
	h.openAddWithURL("https://example.test/walled")
	h.wait("The site refused the request")

	// The form goes on by hand; save opens $EDITOR as in v0.1.
	h.tab()
	h.tm.Type("Backend Engineer")
	h.tab()
	h.tm.Type("Acme")
	for range 3 {
		h.tab() // Track → Closes → Fit
	}
	h.enter()
	folder := filepath.Join(h.root, "jobs", "SWE", "acme-backend-engineer-"+fixtureDay)
	if got := readFile(t, filepath.Join(folder, "jd.md")); got != "Pasted JD" {
		t.Fatalf("jd.md = %q", got)
	}
	if edited := h.editedNow(); len(edited) != 1 || edited[0] != filepath.Join(folder, "jd.md") {
		t.Fatalf("editor opened %v, want [%s]", edited, filepath.Join(folder, "jd.md"))
	}
}

func TestAddURLFetchThinPageShowsItsReason(t *testing.T) {
	h := newFetchHarness(t)
	h.web.page = "<p>Loading...</p>"
	h.openAddWithURL("https://example.test/thin")
	h.wait("its ad is built in the")
	if edited := h.editedNow(); len(edited) != 0 {
		t.Fatalf("editor opened during fetch: %v", edited)
	}
}

func TestAddURLFetchSkippedWhenDuplicate(t *testing.T) {
	h := newFetchHarness(t)
	h.web.page = adPage(t, longEnough, "Fetched", "Fetched", "")
	h.openAddWithURL("https://example.com/status-dismissed")
	h.wait("Duplicate URL")
	if calls := h.calls(); len(calls) != 0 {
		t.Fatalf("duplicate URL still fetched: %v", calls)
	}
	h.tm.Type("o") // open the existing Application
	h.wait("‹ esc  Engineer #1")
	h.tm.Send(tea.KeyPressMsg{Code: tea.KeyEscape})
	h.wait("Leads › Dismissed")
	if row := selectedRow(t, h.tm.plain()); !strings.HasPrefix(row, "Engineer #1") {
		t.Fatalf("selected row = %q", row)
	}
}

// The fetch is rolecall's own: it needs no Plugin, so the form always opens on the URL.
func TestAddURLFetchNeedsNoPlugin(t *testing.T) {
	h := newFetchHarness(t, ui.WithPlugin(""))
	h.web.page = adPage(t, longEnough, "Harbour Planner", "Example Ferries", "")
	h.openAddWithURL("https://example.test/x")
	h.wait("Harbour Planner", "Example Ferries")
}

// TestAddURLFetchSpinnerKeepsFormResponsive checks the spinner on the URL field and
// that the form still takes keys while the fetch is in flight.
func TestAddURLFetchSpinnerKeepsFormResponsive(t *testing.T) {
	t.Setenv("ROLECALL_ASCII", "1")
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS("../../../fixtures/workspace")); err != nil {
		t.Fatal(err)
	}
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	web := serveWeb(t)
	web.block = make(chan struct{})
	web.page = adPage(t, longEnough, "Harbour Planner", "Example Ferries", "")
	m, err := ui.New(s, fixtureClock)
	if err != nil {
		t.Fatal(err)
	}
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(120, 40))
	tm.Type("a")
	tm.Type("https://example.test/x")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	var seen []byte
	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		seen = append(seen, b...)
		return bytes.Contains(seen, []byte("Fetching"))
	}, teatest.WithDuration(3*time.Second))
	tm.Send(tea.KeyPressMsg{Code: tea.KeyTab}) // the form keeps taking keys while fetching
	close(web.block)
	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		seen = append(seen, b...)
		return bytes.Contains(seen, []byte("Harbour Planner"))
	}, teatest.WithDuration(3*time.Second))
	if err := tm.Quit(); err != nil {
		t.Fatal(err)
	}
}

// A file address is refused before anything is read, in the words the form shows.
func TestAddURLFetchRefusesAFileAddress(t *testing.T) {
	h := newFetchHarness(t)
	h.openAddWithURL("file:///etc/os-release")
	h.wait("not a web address")
	if calls := h.calls(); len(calls) != 0 {
		t.Fatalf("fetched %v", calls)
	}
}
