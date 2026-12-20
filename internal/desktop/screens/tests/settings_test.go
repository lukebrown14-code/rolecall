package screens_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
)

// settings is one Settings run over a private copy of the fixture Workspace, with the
// session cookie and page token a browser holds.
type settings struct {
	*run
	root   string
	cookie *http.Cookie
	token  string
}

func settingsStart(t *testing.T, options ...screens.Option) *settings {
	t.Helper()
	root := filepath.Join(t.TempDir(), "workspace")
	if err := os.CopyFS(root, os.DirFS(fixture)); err != nil {
		t.Fatal(err)
	}
	r := startIn(t, root, options...)
	cookie := r.signIn()
	page := r.page("/today")
	m := pageToken.FindStringSubmatch(page)
	if m == nil {
		t.Fatal("no page token")
	}
	return &settings{run: r, root: root, cookie: cookie, token: m[1]}
}

func (s *settings) get(target string) string {
	s.t.Helper()
	return body(s.t, s.send(http.MethodGet, target, func(q *http.Request) { q.AddCookie(s.cookie) }))
}

// post sends a form POST as htmx would: this run's Origin and page token, the session
// cookie, and the values urlencoded.
func (s *settings) post(target string, values url.Values) string {
	s.t.Helper()
	var reader io.Reader
	if values != nil {
		reader = strings.NewReader(values.Encode())
	}
	req := httptest.NewRequest(http.MethodPost, s.base+target, reader)
	req.Host = s.host
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", "http://"+s.host)
	req.Header.Set(tokenHeader, s.token)
	req.AddCookie(s.cookie)
	w := httptest.NewRecorder()
	s.handler.ServeHTTP(w, req)
	return w.Body.String()
}

func (s *settings) file() string {
	s.t.Helper()
	b, err := os.ReadFile(filepath.Join(s.root, "workspace.json"))
	if err != nil {
		s.t.Fatal(err)
	}
	return string(b)
}

func (s *settings) write(text string) {
	s.t.Helper()
	if err := os.WriteFile(filepath.Join(s.root, "workspace.json"), []byte(text), 0o600); err != nil {
		s.t.Fatal(err)
	}
}

// hiddenValue is a form's hidden field value.
func hiddenValue(t *testing.T, page, name string) string {
	t.Helper()
	m := regexp.MustCompile(`<input type="hidden" name="` + name + `" value="([^"]*)"`).FindStringSubmatch(page)
	if m == nil {
		t.Fatalf("the form has no hidden %q field", name)
	}
	return m[1]
}

// undoSeq is the sequence number of the Undo button a feedback message carries.
func undoSeq(t *testing.T, page string) string {
	t.Helper()
	m := regexp.MustCompile(`hx-post="[^"]*?/undo\?n=(\d+)"`).FindStringSubmatch(page)
	if m == nil {
		t.Fatalf("the feedback has no Undo button:\n%s", page)
	}
	return m[1]
}

func TestSettingsDirectoryAndGroups(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	page := s.get("/settings")
	sheet := between(t, page, `<div class="desk-sheet">`, "</aside>")
	says(t, sheet, `id="settings-main"`, `aria-label="Workspace information"`, "<h2>Workspace</h2>")
	for _, name := range []string{"Appearance", "Search", "Rules", "Sources", "Documents", "Tracking", "This machine"} {
		if !strings.Contains(page, ">"+name+"</a>") {
			t.Errorf("the directory has no %s", name)
		}
	}
	if !strings.Contains(page, "Theme") || !strings.Contains(page, "Text size") {
		t.Error("Appearance has no Theme and Text size rows")
	}

	rules := s.get("/settings?group=Rules")
	for _, label := range []string{"Max posting age", "Expiry warning", "Applicant caps", "Ambiguous age labels",
		"Max contract length", "Needs sponsorship", "Contract cap (visa)"} {
		if !strings.Contains(rules, label) {
			t.Errorf("Rules has no %q row", label)
		}
	}
	if !strings.Contains(rules, "30 days") {
		t.Error("Rules does not show the fixture's max posting age")
	}
	if !strings.Contains(rules, "workspace.json") {
		t.Error("Rules does not show where a value comes from")
	}

	sources := s.get("/settings?group=Sources")
	for _, name := range []string{"greenhouse", "linkedin", "company-careers"} {
		if !strings.Contains(sources, name) {
			t.Errorf("Sources has no %q row", name)
		}
	}
	for _, action := range []string{"Edit", "Check", "Remove", "Turn off", "Turn on", "add a Source"} {
		if !strings.Contains(sources, action) {
			t.Errorf("Sources has no %q action", action)
		}
	}

	search := s.get("/settings?group=Search")
	for _, label := range []string{"Places", "Remote roles", "Blockers"} {
		if !strings.Contains(search, label) {
			t.Errorf("Search has no %q row", label)
		}
	}
	if !strings.Contains(search, "Australia") || !strings.Contains(search, "read-only") {
		t.Error("Search does not show the fixture's Places or a read-only Blockers row")
	}

	if !strings.Contains(s.get("/settings?group=Nope"), "Theme") {
		t.Error("an unknown group does not fall back to the first")
	}
}

func TestSettingsChangedFileRefused(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	form := s.get("/settings/search/places")
	rev := hiddenValue(t, form, "rev")
	if rev == "" {
		t.Fatal("the form carries no revision")
	}
	// Another writer gets there first.
	other := strings.Replace(s.file(), `"Australia"`, `"New Zealand"`, 1)
	s.write(other)
	out := s.post("/settings/search/places", url.Values{"places": {"Sydney"}, "rev": {rev}})
	if !strings.Contains(out, "changed since it was read") {
		t.Errorf("the write was not refused: %s", out)
	}
	if !strings.Contains(out, `value="Sydney"`) {
		t.Error("the refused form did not keep the typed value")
	}
	if !strings.Contains(out, "New Zealand") {
		t.Error("the refused form does not show the value now on disk")
	}
	if s.file() != other {
		t.Error("the refused write changed the file")
	}
}

func TestSettingsUndo(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	out := s.post("/settings/rule", url.Values{"key": {"max_posting_age_days"}, "value": {"45"}})
	n := undoSeq(t, out)
	// Undo is shared across tabs: any page shows the same button.
	if page := s.get("/today"); !strings.Contains(page, "/undo?n="+n) {
		t.Error("another page does not show the last change's Undo button")
	}
	if out := s.post("/undo?n="+n, nil); !strings.Contains(out, "Undone ·") {
		t.Errorf("Undo said %q", out)
	}
	if ws := s.file(); !strings.Contains(ws, `"max_posting_age_days": 30`) {
		t.Errorf("Undo did not put the old value back: %s", ws)
	}
	// The same button, pressed again, undoes nothing.
	if out := s.post("/undo?n="+n, nil); !strings.Contains(out, "no longer the last one") {
		t.Errorf("a stale Undo said %q", out)
	}
}

// Undo must not overwrite a newer change: an older page's button is refused.
func TestSettingsUndoRefusesToOverwriteANewerChange(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	old := undoSeq(t, s.post("/settings/rule", url.Values{"key": {"max_posting_age_days"}, "value": {"45"}}))
	s.post("/settings/rule", url.Values{"key": {"max_posting_age_days"}, "value": {"50"}})
	if out := s.post("/undo?n="+old, nil); !strings.Contains(out, "no longer the last one") {
		t.Errorf("an older Undo said %q", out)
	}
	if ws := s.file(); !strings.Contains(ws, `"max_posting_age_days": 50`) {
		t.Errorf("the newer change was overwritten: %s", ws)
	}
}

func TestSettingsParseErrorShowsFileAndLine(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	const bad = "{\n  \"tracks\": [\"SWE\",],\n  \"schema\": 1\n}\n"
	s.write(bad)
	page := s.get("/settings")
	if !strings.Contains(page, "Settings could not reload") || !strings.Contains(page, "workspace.json") ||
		!strings.Contains(page, "line 2") {
		t.Errorf("the parse error does not name the file and line:\n%s", page)
	}
	if strings.Contains(page, ">Edit</button>") {
		t.Error("a broken file still offers Edit actions")
	}
	if out := s.post("/settings/rule", url.Values{"key": {"max_posting_age_days"}, "value": {"45"}}); !strings.Contains(out, "not valid JSON") {
		t.Errorf("a write to a broken file said %q", out)
	}
	if s.file() != bad {
		t.Error("a write to a broken file changed it")
	}
}
