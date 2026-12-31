package screens_test

import (
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/sweep"
)

func TestSettingsSourceWrites(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	add := url.Values{"old": {""}, "name": {"Jora"}, "type": {"manual"}, "kind": {"job_board"}, "platform": {""}, "targets": {""}, "url": {""}, "access": {"unknown"}}
	if out := s.post("/settings/source/save", add); !strings.Contains(out, "Added Jora") {
		t.Errorf("adding a Source said %q", out)
	}
	if ws := s.file(); !strings.Contains(ws, `"Jora"`) || !strings.Contains(ws, `"kind": "job_board"`) {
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
	// Seed a key from another reader of the registry that Rolecall does not know.
	store := another(t, s.root)
	raw, err := store.SourcesRaw()
	if err != nil {
		t.Fatal(err)
	}
	raw = []byte(strings.Replace(string(raw), `"company-careers"`, `"company-careers","future_metadata":{"score":7}`, 1))
	if err := store.SetSourcesRaw(raw); err != nil {
		t.Fatal(err)
	}
	// Editing keeps enabled and every key Rolecall does not know.
	edit := url.Values{"old": {"company-careers"}, "name": {"company-careers"}, "type": {"manual"}, "platform": {""},
		"targets": {""}, "url": {"https://example.test/jobs"}, "access": {"unknown"}}
	if out := s.post("/settings/source/save", edit); !strings.Contains(out, "Saved company-careers") {
		t.Errorf("editing a Source said %q", out)
	}
	if ws := s.file(); !strings.Contains(ws, `"notes": "check by hand"`) || !strings.Contains(ws, `"enabled": false`) ||
		!strings.Contains(ws, "https://example.test/jobs") {
		t.Errorf("the edit lost an unknown key or toggled enabled: %s", ws)
	}
	raw, err = store.SourcesRaw()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `"future_metadata":{"score":7}`) {
		t.Error("editing removed future metadata")
	}
	// A toggle changes only the state.
	if out := s.post("/settings/source/toggle", url.Values{"name": {"company-careers"}, "value": {"on"}}); !strings.Contains(out, "Turned on company-careers") {
		t.Errorf("toggling a Source said %q", out)
	}
	if ws := s.file(); !strings.Contains(ws, `"enabled": true`) {
		t.Errorf("the toggle did not land: %s", ws)
	}
	// Remove takes the Source off the registry.
	if out := s.post("/settings/source/remove", url.Values{"name": {"linkedin"}}); !strings.Contains(out, "Removed linkedin") {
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
	says(t, s.get("/settings/source/new"), `<label for="source-kind">What it is</label>`,
		`<option value="company">Company board</option>`, `<option value="job_board">Job board</option>`)
	edit := url.Values{"kind": {"company"}, "old": {"company-careers"}, "name": {"careers"}, "type": {"manual"}, "platform": {""},
		"targets": {""}, "url": {"https://example.test/new"}, "access": {"unknown"}}
	out := s.post("/settings/source/save", edit)
	n := undoSeq(t, out)
	if ws := s.file(); !strings.Contains(ws, `"name": "careers"`) || !strings.Contains(ws, `"kind": "company"`) {
		t.Fatalf("the rename did not land: %s", ws)
	}
	if out := s.post("/undo?n="+n, nil); !strings.Contains(out, "Undone ·") {
		t.Errorf("the undo said %q", out)
	}
	ws := s.file()
	if !strings.Contains(ws, `"name": "company-careers"`) || !strings.Contains(ws, `"notes": "check by hand"`) ||
		!strings.Contains(ws, `"enabled": false`) || strings.Contains(ws, `"kind"`) {
		t.Errorf("the undo did not put the Source back: %s", ws)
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
	s := settingsStart(t, screens.WithFetcher(sweep.Fetcher{Wrap: func(*http.Transport) http.RoundTripper { return stubTransport{body: board} }}))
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
	if out := s.post("/settings/source/save", edit); !strings.Contains(out, "Saved company-careers") {
		t.Fatalf("editing a Source said %q", out)
	}
	ws := s.file()
	careers := ws[strings.Index(ws, `"company-careers"`):]
	if strings.Contains(careers, `"access"`) {
		t.Errorf("saving wrote an access key the Owner never set: %s", careers)
	}
}

// A board that is on has its own switches: whether searches use it, and how many applicants
// an ad may have. Each saves by itself and is undone by itself.
func TestSettingsBoardLimitAndInclude(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	board := func(page string) string {
		t.Helper()
		_, after, _ := strings.Cut(page, `<div class="setting-label">linkedin</div>`)
		row, _, _ := strings.Cut(after, `data-setting="`)
		return row
	}
	says(t, board(s.get("/settings?page=job-boards")), `aria-checked="true"`, "checked data-instant", `name="value" value="100"`)
	limit := func(text string) string {
		return s.post("/settings/source/limit", url.Values{"name": {"linkedin"}, "value": {text}})
	}
	out := limit("")
	says(t, out, "Saved the applicant limit for linkedin")
	if ws := s.file(); strings.Contains(ws, "max_applicants") {
		t.Errorf("clearing the limit left %s", ws)
	}
	s.post("/undo?n="+undoSeq(t, out), nil)
	before := s.file()
	says(t, before, `"linkedin": 100`)
	for _, text := range []string{"lots", "0", "-3"} {
		says(t, limit(text), "Enter a whole number above 0")
	}
	if s.file() != before {
		t.Error("a refused limit was written")
	}
	out = s.post("/settings/preference", url.Values{"key": {"sources"}, "remove": {"linkedin"}})
	if row := board(s.get("/settings?page=job-boards")); strings.Contains(row, "checked data-instant") {
		t.Errorf("linkedin is still in searches: %s", row)
	}
	s.post("/undo?n="+undoSeq(t, out), nil)
	says(t, board(s.get("/settings?page=job-boards")), "checked data-instant")
}

func TestSettingsSourceFilters(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	before := s.file()
	const page = "/settings?page=job-boards"
	for _, test := range []struct {
		query  string
		count  string
		match  string
		hidden string
	}{
		{"&how=api", "1 of 3 Sources match", "greenhouse", "linkedin"},
		{"&kind=company", "1 of 3 Sources match", "greenhouse", "company-careers"},
		{"&how=api&kind=company", "1 of 3 Sources match", "greenhouse", "linkedin"},
		{"&how=manual&kind=unset", "1 of 3 Sources match", "company-careers", "greenhouse"},
	} {
		out := s.get(page + test.query)
		says(t, out, test.count, `class="setting-label">`+test.match)
		if strings.Contains(out, `class="setting-label">`+test.hidden) {
			t.Errorf("filter %s showed %s", test.query, test.hidden)
		}
	}
	says(t, s.get(page+"&how=manual&kind=company"), "0 of 3 Sources match", "No Sources match", "Clear filters")
	says(t, s.get(page), "Automatic · Company board", "In Chrome · Not set", "By hand · Not set",
		`<label for="source-filter-how">How it is searched</label>`, `<label for="source-filter-kind">What it is</label>`)
	if s.file() != before {
		t.Fatal("viewing filters changed the Workspace")
	}
	req := s.request("/settings/source/toggle", url.Values{"name": {"greenhouse"}, "value": {"off"}})
	req.Header.Set("HX-Current-URL", s.base+page+"&how=api&kind=company")
	out := s.do(req)
	says(t, out, "Turned off greenhouse", "1 of 3 Sources match",
		`value="api" selected`, `value="company" selected`, `aria-checked="false"`)
	if strings.Contains(out, `class="setting-label">linkedin`) {
		t.Error("toggling cleared the filters")
	}
}

func TestSettingsSourcePreservesLegacyKind(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{`"recruiter"`, `{"a":1}`} {
		t.Run(kind, func(t *testing.T) {
			s := settingsStart(t)
			ws := another(t, s.root)
			raw, err := ws.SourcesRaw()
			if err != nil {
				t.Fatal(err)
			}
			field := `"kind":` + kind
			raw = []byte(strings.Replace(string(raw), `"company-careers"`, `"company-careers",`+field, 1))
			if err := ws.SetSourcesRaw(raw); err != nil {
				t.Fatal(err)
			}
			says(t, s.get("/settings?page=job-boards&kind=unset"), "company-careers")
			edit := url.Values{"old": {"company-careers"}, "name": {"company-careers"}, "type": {"manual"}}
			says(t, s.post("/settings/source/save", edit), "Saved company-careers")
			checkRaw := func(want string) {
				t.Helper()
				got, err := ws.SourcesRaw()
				if err != nil || !strings.Contains(string(got), want) {
					t.Fatalf("registry = %s, error = %v, want %s", got, err, want)
				}
			}
			checkRaw(field)
			edit.Set("kind", "company")
			out := s.post("/settings/source/save", edit)
			checkRaw(`"kind":"company"`)
			says(t, s.post("/undo?n="+undoSeq(t, out), nil), "Undone")
			checkRaw(field)
		})
	}
}
