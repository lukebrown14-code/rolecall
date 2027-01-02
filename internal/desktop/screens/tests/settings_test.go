package screens_test

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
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
	testenv.PrepareImportedFixture(t, root, fixture)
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
	return s.do(s.request(target, values))
}

func (s *settings) request(target string, values url.Values) *http.Request {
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
	return req
}

func (s *settings) do(req *http.Request) string {
	s.t.Helper()
	return s.answer(req).Body.String()
}

func (s *settings) answer(req *http.Request) *httptest.ResponseRecorder {
	s.t.Helper()
	w := httptest.NewRecorder()
	s.handler.ServeHTTP(w, req)
	return w
}

// file is the settings the Workspace holds, read afresh and written out as workspace.json
// lays them out, so a test can say what a write left in them. A key shows only when the
// Workspace sets it itself.
func (s *settings) file() string {
	s.t.Helper()
	ws, err := another(s.t, s.root).Settings()
	if err != nil {
		s.t.Fatal(err)
	}
	area := map[string]any{"places": ws.Places, "remote": ws.Remote}
	if ws.PreferredPlace != "" {
		area["preferred_place"] = ws.PreferredPlace
	}
	out := map[string]any{"tracks": ws.Tracks, "search_area": area}
	rules := map[string]any{}
	for key, value := range map[string]any{
		store.RuleMaxPostingAge: ws.Rules.MaxPostingAgeDays, store.RuleExpiryWarning: ws.Rules.ExpiryWarningDays,
		store.RuleMaxContract: ws.Rules.MaxContractMonths, store.RuleAmbiguousLabels: ws.Rules.AmbiguousAgeLabels,
		store.RuleMaxApplicants: ws.Rules.MaxApplicants, store.RuleExcludeTitles: ws.Rules.ExcludeTitles,
	} {
		if ws.Rules.Set[key] {
			rules[key] = value
		}
	}
	out["search_rules"] = rules
	visa := map[string]any{}
	if ws.Visa.Set[store.VisaNeedsSponsorship] {
		visa[store.VisaNeedsSponsorship] = ws.Visa.NeedsSponsorship
	}
	if ws.Visa.Set[store.VisaMaxContract] {
		visa[store.VisaMaxContract] = ws.Visa.MaxContractMonths
	}
	out["visa"] = visa
	for key, value := range map[string]int{store.GateResumePages: ws.ResumePageTarget, store.GateLetterCap: ws.LetterWordCap,
		store.GateLetterMin: ws.LetterWordMin, store.GateSkillsMin: ws.KeySkillsMin, store.GateSkillsMax: ws.KeySkillsMax} {
		if ws.Set[key] {
			out[key] = value
		}
	}
	out["sources"] = ws.SourceList
	b, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		s.t.Fatal(err)
	}
	return string(b)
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

// settingRow is one setting's markup: from its row to the next one.
func settingRow(t *testing.T, page, id string) string {
	t.Helper()
	_, after, found := strings.Cut(page, `data-setting="`+id+`"`)
	if !found {
		t.Fatalf("the page has no %s setting", id)
	}
	row, _, _ := strings.Cut(after, `data-setting="`)
	return row
}

// pressed is the label of the button a setting shows as chosen, or "".
func pressed(row string) string {
	_, after, _ := strings.Cut(row, `aria-pressed="true">`)
	label, _, _ := strings.Cut(after, "<")
	return label
}

func TestSettingsDirectoryShowsEachPageAndItsValue(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	page := s.get("/settings")
	nav := between(t, page, `<nav class="directory desk-nav"`, "</nav>")
	// The names and values come in one order, under the three groups.
	at := 0
	for _, want := range []string{"Your job search", ">Tracks<small>SWE, Platform</small>", ">Reminders<small>",
		"This computer", ">Appearance<small>Match the system</small>", ">Folders and editor<small>", ">Backup and export<small>", ">Updates<small>",
		"What your AI uses", ">About your AI<small>", ">Connect your AI<small>Not connected</small>", ">What it may change<small>All ask each time</small>",
		">Job search<small>Australia</small>", ">Job boards<small>2 of 3 on</small>", ">Ads to skip<small>Older than 30 days</small>", ">Document limits<small>2-page resume</small>"} {
		i := strings.Index(nav[at:], want)
		if i < 0 {
			t.Fatalf("the directory lacks %q in its place:\n%s", want, nav)
		}
		at += i
	}
	for slug, wants := range map[string][]string{
		"job-boards":     {"<h2>Job boards</h2>", "greenhouse", "linkedin", "company-careers", "Add a board"},
		"job-search":     {"<h2>Job search</h2>", "Places", "Remote roles"},
		"listing-limits": {"<h2>Ads to skip</h2>", "Skip ads older than", "Longest contract", "Vague ad ages", "Kept in your Workspace", s.root},
		"tracks":         {"<h2>Tracks</h2>", "Open SWE", "Move up", "Add a Track"},
		"nope":           {"<h2>Tracks</h2>"}, // an address no page has opens the first
	} {
		says(t, s.get("/settings?page="+slug), wants...)
	}
}

// What was typed is not saved over a change someone else made meanwhile. The Owner is shown
// both and picks; choosing the typed one saves it.
func TestSettingsOvertakenValueAsksWhichToKeep(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	row := settingRow(t, s.get("/settings?page=listing-limits"), "rule-max_posting_age_days")
	typed := url.Values{"key": {"rule-max_posting_age_days"}, "value": {"20"}, "was": {hiddenValue(t, row, "was")}}
	if err := another(t, s.root).SetSearchRule("max_posting_age_days", "25"); err != nil {
		t.Fatal(err)
	}
	out := s.post("/settings/rule", typed)
	says(t, out, `innerHTML:#status-rule-max_posting_age_days`, "This changed while you were editing", "It is now: 25",
		`form="f-rule-max_posting_age_days"`, `data-take-theirs="f-rule-max_posting_age_days"`)
	if ws := s.file(); !strings.Contains(ws, `"max_posting_age_days": 25`) {
		t.Fatalf("the newer value was overwritten: %s", ws)
	}
	over := regexp.MustCompile(`name="over" value="([^"]+)"`).FindStringSubmatch(out)
	if over == nil {
		t.Fatalf("the note has no way to save what was typed: %s", out)
	}
	// It answers for the value shown, so a third change is noticed too.
	if err := another(t, s.root).SetSearchRule("max_posting_age_days", "26"); err != nil {
		t.Fatal(err)
	}
	typed.Set("over", over[1])
	out = s.post("/settings/rule", typed)
	says(t, out, "It is now: 26")
	typed.Set("over", regexp.MustCompile(`name="over" value="([^"]+)"`).FindStringSubmatch(out)[1])
	says(t, s.post("/settings/rule", typed), "Saved · Skip ads older than: 20 days")
	if ws := s.file(); !strings.Contains(ws, `"max_posting_age_days": 20`) {
		t.Errorf("the typed value was not saved: %s", ws)
	}
}

// A save says so, with its Undo, beside the setting it changed and nowhere else, and the
// message that would otherwise pop up is only read out.
func TestSettingsSavedShowsBesideItsSetting(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	out := s.post("/settings/rule", url.Values{"key": {"rule-max_posting_age_days"}, "value": {"45"}})
	const saved = `<p class="setting-saved">Saved. <button`
	if row := settingRow(t, out, "rule-max_posting_age_days"); !strings.Contains(row, saved) || strings.Count(out, saved) != 1 {
		t.Errorf("Saved is not beside the changed setting alone:\n%s", out)
	}
	says(t, out, `<div class="feedback-box visually-hidden"><span>Saved · Skip ads older than: 45 days</span></div>`, "Older than 45 days")
	// Opening Settings again starts clean.
	if page := s.get("/settings?page=listing-limits"); strings.Contains(page, saved) {
		t.Error("a fresh visit still says Saved")
	}
	// Changed from another screen, as the theme is, the message is shown there instead.
	req := s.request("/settings/rule", url.Values{"key": {"rule-max_posting_age_days"}, "value": {"46"}})
	req.Header.Set("HX-Current-URL", "http://"+s.host+s.base+"/today")
	out = s.do(req)
	if strings.Contains(out, "settings-desk") || strings.Contains(out, "visually-hidden") || !strings.Contains(out, "/undo?n=") {
		t.Errorf("another screen was not answered with a message alone: %s", out)
	}
}

func TestSettingsUndo(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	out := s.post("/settings/rule", url.Values{"key": {"rule-max_posting_age_days"}, "value": {"45"}})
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
	old := undoSeq(t, s.post("/settings/rule", url.Values{"key": {"rule-max_posting_age_days"}, "value": {"45"}}))
	s.post("/settings/rule", url.Values{"key": {"rule-max_posting_age_days"}, "value": {"50"}})
	if out := s.post("/undo?n="+old, nil); !strings.Contains(out, "no longer the last one") {
		t.Errorf("an older Undo said %q", out)
	}
	if ws := s.file(); !strings.Contains(ws, `"max_posting_age_days": 50`) {
		t.Errorf("the newer change was overwritten: %s", ws)
	}
}
