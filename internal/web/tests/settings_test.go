package web_test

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

	"github.com/lukebrown14-code/rolecall/internal/sweep"
	"github.com/lukebrown14-code/rolecall/internal/web"
)

// settings is one Settings run over a private copy of the fixture Workspace, with the
// session cookie and page token a browser holds.
type settings struct {
	*run
	root   string
	cookie *http.Cookie
	token  string
}

func settingsStart(t *testing.T, options ...web.Option) *settings {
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

func TestSettingsSearchWrites(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	if out := s.post("/settings/search/places", url.Values{"places": {"Sydney, APAC"}}); !strings.Contains(out, "Saved Search area") {
		t.Errorf("saving Places said %q", out)
	}
	if ws := s.file(); !strings.Contains(ws, `"Sydney"`) || !strings.Contains(ws, `"APAC"`) {
		t.Errorf("Places did not land: %s", ws)
	}
	if out := s.post("/settings/search/remote", url.Values{"remote": {"anywhere"}}); !strings.Contains(out, "Saved Remote roles") {
		t.Errorf("saving Remote roles said %q", out)
	}
	if ws := s.file(); !strings.Contains(ws, `"remote": "anywhere"`) {
		t.Errorf("Remote roles did not land: %s", ws)
	}
	// A refused Remote rule keeps the typed value and the file.
	before := s.file()
	out := s.post("/settings/search/remote", url.Values{"remote": {"sideways"}})
	if s.file() != before {
		t.Error("a refused Remote rule wrote the file")
	}
	if !strings.Contains(out, "remote must be") {
		t.Errorf("the refusal does not say how to fix it: %s", out)
	}
}

func TestSettingsRuleWritesAndRefusals(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	if out := s.post("/settings/rule", url.Values{"key": {"max_posting_age_days"}, "value": {"45"}}); !strings.Contains(out, "Saved Max posting age: 45 days") {
		t.Errorf("saving a rule said %q", out)
	}
	if ws := s.file(); !strings.Contains(ws, `"max_posting_age_days": 45`) {
		t.Errorf("the rule did not land: %s", ws)
	}
	// A refused number keeps the typed value.
	before := s.file()
	out := s.post("/settings/rule", url.Values{"key": {"max_posting_age_days"}, "value": {"soon"}})
	if s.file() != before {
		t.Error("a refused rule wrote the file")
	}
	if !strings.Contains(out, "whole number above 0") || !strings.Contains(out, `value="soon"`) {
		t.Errorf("the refusal does not keep the typed value and say how to fix it: %s", out)
	}
	// Each map rule refuses a malformed value.
	for _, tc := range []struct{ key, value, want string }{
		{"max_applicants", "linkedin", "Source then a number"},
		{"ambiguous_age_labels", "1mo ago", "label = discard"},
	} {
		before := s.file()
		out := s.post("/settings/rule", url.Values{"key": {tc.key}, "value": {tc.value}})
		if s.file() != before || !strings.Contains(out, tc.want) {
			t.Errorf("%s = %q: refusal %q, file changed %v", tc.key, tc.value, out, s.file() != before)
		}
	}
	// Empty text clears a rule.
	if out := s.post("/settings/rule", url.Values{"key": {"max_posting_age_days"}, "value": {""}}); !strings.Contains(out, "Cleared Max posting age") {
		t.Errorf("clearing a rule said %q", out)
	}
	if ws := s.file(); strings.Contains(ws, "max_posting_age_days") {
		t.Errorf("the cleared rule is still in the file: %s", ws)
	}
	// A visa rule writes.
	if out := s.post("/settings/rule", url.Values{"key": {"needs_sponsorship"}, "value": {"false"}}); !strings.Contains(out, "Saved Needs sponsorship: No") {
		t.Errorf("saving a visa rule said %q", out)
	}
	if ws := s.file(); !strings.Contains(ws, `"needs_sponsorship": false`) {
		t.Errorf("the visa rule did not land: %s", ws)
	}
	// The form opens on the value in effect: No while it is unset or false.
	if form := s.get("/settings/rule?key=needs_sponsorship"); !strings.Contains(form, `value="false" selected`) {
		t.Errorf("the sponsorship form does not show the current value:\n%s", form)
	}
	// An unknown key writes nothing.
	if out := s.post("/settings/rule", url.Values{"key": {"nonsense"}, "value": {"1"}}); !strings.Contains(out, "no such Search rule") {
		t.Errorf("an unknown rule key said %q", out)
	}
}

func TestSettingsSourceWrites(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	add := url.Values{"old": {""}, "name": {"Jora"}, "type": {"manual"}, "platform": {""}, "targets": {""}, "url": {""}, "access": {"unknown"}}
	if out := s.post("/settings/source/save", add); !strings.Contains(out, "Added Source Jora") {
		t.Errorf("adding a Source said %q", out)
	}
	if ws := s.file(); !strings.Contains(ws, `"Jora"`) {
		t.Errorf("the Source did not land: %s", ws)
	}
	// A duplicate name is refused.
	before := s.file()
	dup := url.Values{"old": {""}, "name": {"greenhouse"}, "type": {"api"}, "platform": {"greenhouse"}, "targets": {"x"}, "url": {""}, "access": {"works"}}
	if out := s.post("/settings/source/save", dup); !strings.Contains(out, "already listed") {
		t.Errorf("a duplicate Source name said %q", out)
	}
	// An api Source needs a platform.
	noplatform := url.Values{"old": {""}, "name": {"New"}, "type": {"api"}, "platform": {""}, "targets": {""}, "url": {""}, "access": {"works"}}
	if out := s.post("/settings/source/save", noplatform); !strings.Contains(out, "needs a platform") {
		t.Errorf("an api Source without a platform said %q", out)
	}
	if s.file() != before {
		t.Error("a refused Source wrote the file")
	}
	// Editing keeps enabled and every key rolecall does not know.
	edit := url.Values{"old": {"company-careers"}, "name": {"company-careers"}, "type": {"manual"}, "platform": {""},
		"targets": {""}, "url": {"https://example.test/jobs"}, "access": {"unknown"}}
	if out := s.post("/settings/source/save", edit); !strings.Contains(out, "Saved Source company-careers") {
		t.Errorf("editing a Source said %q", out)
	}
	if ws := s.file(); !strings.Contains(ws, `"notes": "check by hand"`) || !strings.Contains(ws, `"enabled": false`) ||
		!strings.Contains(ws, "https://example.test/jobs") {
		t.Errorf("the edit lost an unknown key or toggled enabled: %s", ws)
	}
	// A toggle changes only the state.
	if out := s.post("/settings/source/toggle", url.Values{"name": {"company-careers"}}); !strings.Contains(out, "Turned on company-careers") {
		t.Errorf("toggling a Source said %q", out)
	}
	if ws := s.file(); !strings.Contains(ws, `"enabled": true`) {
		t.Errorf("the toggle did not land: %s", ws)
	}
	// Remove takes the Source off the registry.
	if out := s.post("/settings/source/remove", url.Values{"name": {"linkedin"}}); !strings.Contains(out, "Removed Source linkedin") {
		t.Errorf("removing a Source said %q", out)
	}
	if ws := s.file(); strings.Contains(ws, `"name": "linkedin"`) {
		t.Errorf("the removed Source is still in the file: %s", ws)
	}
}

// An edit is undone with the Source's own fields back, the name included.
func TestSettingsSourceEditUndo(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	edit := url.Values{"old": {"company-careers"}, "name": {"careers"}, "type": {"manual"}, "platform": {""},
		"targets": {""}, "url": {"https://example.test/new"}, "access": {"unknown"}}
	out := s.post("/settings/source/save", edit)
	n := undoSeq(t, out)
	if ws := s.file(); !strings.Contains(ws, `"name": "careers"`) {
		t.Fatalf("the rename did not land: %s", ws)
	}
	if out := s.post("/undo?n="+n, nil); !strings.Contains(out, "Undone ·") {
		t.Errorf("the undo said %q", out)
	}
	ws := s.file()
	if !strings.Contains(ws, `"name": "company-careers"`) || !strings.Contains(ws, `"notes": "check by hand"`) ||
		!strings.Contains(ws, `"enabled": false`) {
		t.Errorf("the undo did not put the Source back: %s", ws)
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

func TestSettingsSourceCheckRefusesLocalAddresses(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	add := url.Values{"old": {""}, "name": {"local"}, "type": {"browser"}, "platform": {""}, "targets": {""},
		"url": {"http://127.0.0.1:9/"}, "access": {"unknown"}}
	s.post("/settings/source/save", add)
	out := s.post("/settings/source/check", url.Values{"name": {"local"}})
	if !strings.Contains(out, "local network address") {
		t.Errorf("a local address was not refused: %s", out)
	}
}

// stubTransport answers every fetch with one body, standing in for a board.
type stubTransport struct{ body string }

func (s stubTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(s.body)),
		Request:    r,
	}, nil
}

func TestSettingsSourceCheckReportsAReadableSource(t *testing.T) {
	t.Parallel()
	const board = `{"jobs":[{"title":"Engineer","company_name":"Acme","absolute_url":"https://example.test/1","location":{"name":"Sydney"},"content":"<p>x</p>"},` +
		`{"title":"Designer","company_name":"Acme","absolute_url":"https://example.test/2","location":{"name":"Sydney"},"content":"<p>y</p>"}]}`
	s := settingsStart(t, web.WithFetcher(sweep.Fetcher{Wrap: func(*http.Transport) http.RoundTripper { return stubTransport{body: board} }}))
	out := s.post("/settings/source/check", url.Values{"name": {"greenhouse"}})
	if !strings.Contains(out, "greenhouse: works · 4 jobs") {
		t.Errorf("a readable Source said %q", out)
	}
}

// A Source with no access key is saved without one: the form's default is not a choice the
// Owner made.
func TestSettingsSourceSaveAddsNoAccessKeyTheOwnerNeverSet(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	form := s.get("/settings/source/edit?name=company-careers")
	if !strings.Contains(form, `<option value="" selected>not set</option>`) {
		t.Fatalf("the edit form does not offer an unset access: %s", form)
	}
	edit := url.Values{"old": {"company-careers"}, "name": {"company-careers"}, "type": {"manual"}, "platform": {""},
		"targets": {""}, "url": {"https://example.test/jobs"}, "access": {""}}
	if out := s.post("/settings/source/save", edit); !strings.Contains(out, "Saved Source company-careers") {
		t.Fatalf("editing a Source said %q", out)
	}
	ws := s.file()
	careers := ws[strings.Index(ws, `"company-careers"`):]
	if strings.Contains(careers, `"access"`) {
		t.Errorf("saving wrote an access key the Owner never set: %s", careers)
	}
}
