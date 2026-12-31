package screens_test

import (
	"fmt"
	"html"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/documents"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/sweep"
)

// addNow is the day the Add tests run on, so a created folder's name is fixed.
var addNow = time.Date(2026, 12, 14, 9, 0, 0, 0, time.Local)

// addWS is the fixture workspace.json the Add tests start from: two Tracks, so Track is a
// choice rather than a typed first one.
const addWS = `{"tracks":["SWE","Platform"]}`

// addServer is one run over a temp Workspace with its own workspace.json and jobs/.
func addServer(t *testing.T, wsJSON string, options ...screens.Option) (*run, *http.Cookie, string) {
	t.Helper()
	return addServerAfter(t, wsJSON, nil, options...)
}

// withLumen is an Application already in the Workspace, for the Add tests that meet a
// duplicate of it.
func withLumen(t *testing.T, root string) {
	t.Helper()
	write(t, filepath.Join(root, "jobs", "SWE", "lumen", "meta.yml"),
		meta("Lumen Ferry", "Lead", `url: "https://example.test/jobs/1"`))
}

// addServerAfter is addServer on a Workspace that prepare has filled first, since opening
// one imports what it holds.
func addServerAfter(t *testing.T, wsJSON string, prepare func(t *testing.T, root string), options ...screens.Option) (*run, *http.Cookie, string) {
	t.Helper()
	root := t.TempDir()
	if wsJSON != "" {
		write(t, filepath.Join(root, "workspace.json"), wsJSON)
	}
	if err := os.MkdirAll(filepath.Join(root, "jobs"), 0o700); err != nil {
		t.Fatal(err)
	}
	if prepare != nil {
		prepare(t, root)
	}
	options = append([]screens.Option{screens.WithClock(func() time.Time { return addNow }), screens.WithWatchWindow(10 * time.Millisecond)}, options...)
	r := startIn(t, root, options...)
	return r, r.signIn(), root
}

// addToken reads the page's POST token, as htmx sends it.
func addToken(t *testing.T, r *run, cookie *http.Cookie) string {
	t.Helper()
	page := body(t, r.send(http.MethodGet, "/leads", func(q *http.Request) { q.AddCookie(cookie) }))
	m := pageToken.FindStringSubmatch(page)
	if m == nil {
		t.Fatal("the page gives htmx no token to send")
	}
	return m[1]
}

// addPost sends a form as the Owner's browser does: same Origin, the page's token, and the
// cookie. The form rides the query string, which ParseForm reads for a POST too.
func addPost(r *run, cookie *http.Cookie, token, target string, form url.Values) *http.Response {
	req := httptest.NewRequest(http.MethodPost, r.base+target+"?"+form.Encode(), strings.NewReader(""))
	req.Host = r.host
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("HX-Request", "true")
	if token != "" {
		req.Header.Set(tokenHeader, token)
	}
	req.Header.Set("Origin", "http://"+r.host)
	if cookie != nil {
		req.AddCookie(cookie)
	}
	w := httptest.NewRecorder()
	r.handler.ServeHTTP(w, req)
	return w.Result()
}

// addDialog opens the Add dialog and returns its nonce and body.
func addDialog(t *testing.T, r *run, cookie *http.Cookie) (string, string) {
	t.Helper()
	res := r.send(http.MethodGet, "/leads/add", func(q *http.Request) {
		q.AddCookie(cookie)
		q.Header.Set("HX-Request", "true")
	})
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET /leads/add: status %d, want 200", res.StatusCode)
	}
	page := body(t, res)
	m := regexp.MustCompile(`name="nonce" value="([^"]*)"`).FindStringSubmatch(page)
	if m == nil {
		t.Fatal("the Add dialog carries no one-shot token")
	}
	return m[1], page
}

// validAdd is every Add field filled, before a test changes one of them.
func validAdd() url.Values {
	return url.Values{
		"url": {"https://example.test/jobs/1"}, "title": {"Cloud Engineer"}, "company": {"Lumen Ferry"},
		"track": {"SWE"}, "closes": {"2026-12-15"}, "fit": {"Strong"}, "jd": {"A fictional ad for testing."},
	}
}

func createdApps(t *testing.T, root string) []store.Application {
	t.Helper()
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	apps, err := s.Scan()
	if err != nil {
		t.Fatal(err)
	}
	return apps
}

// fieldError is the message under the field with that id, unescaped.
func fieldError(page, key string) string {
	m := regexp.MustCompile(`id="add-` + key + `-error">([^<]*)</span>`).FindStringSubmatch(page)
	if m == nil {
		return ""
	}
	return html.UnescapeString(m[1])
}

func TestAddDialogRendersInternalAppsFields(t *testing.T) {
	t.Parallel()
	r, cookie, _ := addServer(t, addWS)
	_, page := addDialog(t, r, cookie)
	for _, want := range []string{
		`name="url"`, `name="title"`, `name="company"`, `name="track"`, `name="closes"`, `name="fit"`,
		`<label for="add-url">URL</label>`, `<label for="add-title">Title</label>`, `<label for="add-company">Company</label>`,
		"<legend>Role</legend>", "Fetch the ad", "Add Lead", `name="jd"`,
	} {
		if !strings.Contains(page, want) {
			t.Errorf("the dialog lacks %q", want)
		}
	}
}

func TestQueueAddButtonOpensTheDialog(t *testing.T) {
	t.Parallel()
	r, cookie, _ := addServer(t, addWS)
	for _, screen := range []string{"/today", "/leads", "/drafts", "/pipeline", "/search"} {
		page := body(t, r.send(http.MethodGet, screen, func(q *http.Request) { q.AddCookie(cookie) }))
		if !strings.Contains(page, `hx-get="`+r.base+`/leads/add"`) || !strings.Contains(page, "queue-add") {
			t.Errorf("%s has no Add button beside the filter", screen)
		}
		// The list form carries hx-select and hx-swap; the button must not inherit them,
		// or the dialog's form is selected away and the swap target disappears.
		if !strings.Contains(page, `hx-disinherit="*"`) {
			t.Errorf("%s: the Add button inherits the filter form's htmx attributes", screen)
		}
	}
}

func TestAddCreatesTheLeadThroughTheStore(t *testing.T) {
	t.Parallel()
	r, cookie, root := addServer(t, addWS)
	token := addToken(t, r, cookie)
	nonce, _ := addDialog(t, r, cookie)
	form := validAdd()
	form.Set("nonce", nonce)
	res := addPost(r, cookie, token, "/leads/add", form)
	if res.StatusCode != http.StatusOK {
		t.Fatalf("status %d, want 200", res.StatusCode)
	}
	answer := body(t, res)
	if !strings.Contains(answer, "Added Lead · Cloud Engineer") {
		t.Errorf("no feedback: %q", answer)
	}
	apps := createdApps(t, root)
	if len(apps) != 1 {
		t.Fatalf("created %d Applications, want 1", len(apps))
	}
	meta, err := another(t, root).ReadText(apps[0].Folder, "meta.yml")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{`added_by: "owner"`, `title: "Cloud Engineer"`, `company: "Lumen Ferry"`, `track: "SWE"`, `closes: "2026-12-15"`, `fit: "Strong"`, "status: Lead"} {
		if !strings.Contains(string(meta), want) {
			t.Errorf("meta.yml lacks %q:\n%s", want, meta)
		}
	}
	jd, err := os.ReadFile(filepath.Join(apps[0].Folder, "jd.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(jd), "A fictional ad for testing.") {
		t.Errorf("jd.md = %q, want the pasted ad", jd)
	}
}

func TestOwnerAddsLeadDespiteTitleRule(t *testing.T) {
	t.Parallel()
	r, cookie, root := addServer(t, `{"tracks":["SWE"],"search_rules":{"exclude_titles":["Cloud"]}}`)
	token := addToken(t, r, cookie)
	nonce, _ := addDialog(t, r, cookie)
	form := validAdd()
	form.Set("nonce", nonce)
	form.Del("closes")
	says(t, body(t, addPost(r, cookie, token, "/leads/add", form)), "Added Lead · Cloud Engineer")

	s := another(t, root)
	verdicts, err := s.CheckRules(sweep.CompileBlockers, addNow)
	if err != nil || len(verdicts) != 0 {
		t.Fatalf("title rule would dismiss the Owner's Lead: %v, %v", verdicts, err)
	}
	apps := createdApps(t, root)
	if len(apps) != 1 || apps[0].Title != "Cloud Engineer" || apps[0].FilterOverruled {
		t.Fatalf("saved Applications = %+v", apps)
	}
	wrote, err := s.DismissByRule(apps[0].Folder, store.FilterTitle, "title contains Cloud", addNow)
	if err != nil || wrote {
		t.Fatalf("direct title dismissal wrote %t, error %v", wrote, err)
	}
}

func TestAddRefusesEachInvalidField(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, field, want string
		change            func(url.Values)
	}{
		{"title", "add-title-error", "Title is required", func(f url.Values) { f.Set("title", "") }},
		{"company", "add-company-error", "Company is required", func(f url.Values) { f.Set("company", "") }},
		{"url", "add-url-error", "URL must start with https://", func(f url.Values) { f.Set("url", "not-a-url") }},
		{"closes", "add-closes-error", "tomorrow · fri · +7d", func(f url.Values) { f.Set("closes", "whenever") }},
		{"track", "add-track-error", "Track is not one of the choices", func(f url.Values) { f.Set("track", "Nope") }},
		{"fit", "add-fit-error", "Fit is not one of the choices", func(f url.Values) { f.Set("fit", "Amazing") }},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r, cookie, root := addServer(t, addWS)
			token := addToken(t, r, cookie)
			nonce, _ := addDialog(t, r, cookie)
			form := validAdd()
			form.Set("nonce", nonce)
			tc.change(form)
			page := body(t, addPost(r, cookie, token, "/leads/add", form))
			if !strings.Contains(page, `id="`+tc.field+`"`) || !strings.Contains(page, `aria-invalid="true"`) {
				t.Errorf("%s is not marked: %q", tc.name, page)
			}
			if got := fieldError(page, strings.TrimSuffix(strings.TrimPrefix(tc.field, "add-"), "-error")); !strings.Contains(got, tc.want) {
				t.Errorf("error = %q, want %q", got, tc.want)
			}
			if tc.name == "closes" && strings.Count(page, "tomorrow · fri") != 1 {
				t.Error("show the date formats just once when a date is rejected")
			}
			// Every other typed value is kept.
			if !strings.Contains(page, "A fictional ad for testing.") {
				t.Errorf("the typed ad was lost")
			}
			if tc.name != "title" && !strings.Contains(page, `value="Cloud Engineer"`) {
				t.Errorf("the typed title was lost")
			}
			if tc.name != "company" && !strings.Contains(page, `value="Lumen Ferry"`) {
				t.Errorf("the typed company was lost")
			}
			if apps := createdApps(t, root); len(apps) != 0 {
				t.Errorf("a refused form created %d Applications", len(apps))
			}
		})
	}
}

func TestAddWarnsOnALikelyDuplicateAndAddsAnyway(t *testing.T) {
	t.Parallel()
	r, cookie, root := addServerAfter(t, addWS, withLumen)
	token := addToken(t, r, cookie)
	nonce, _ := addDialog(t, r, cookie)
	form := validAdd()
	form.Set("nonce", nonce)
	page := body(t, addPost(r, cookie, token, "/leads/add", form))
	if !strings.Contains(page, "looks like this one") || !strings.Contains(page, `href="`+r.base+`/leads?app=SWE%2Flumen"`) {
		t.Fatalf("no duplicate warning with a link: %q", page)
	}
	if apps := createdApps(t, root); len(apps) != 1 {
		t.Fatalf("the warning created a Lead: %d Applications", len(apps))
	}
	// Adding anyway, as internal/tracker lets the Owner.
	form.Set("override", "1")
	page = body(t, addPost(r, cookie, token, "/leads/add", form))
	if !strings.Contains(page, "Added Lead") {
		t.Errorf("adding anyway failed: %q", page)
	}
	if apps := createdApps(t, root); len(apps) != 2 {
		t.Errorf("adding anyway left %d Applications, want 2", len(apps))
	}
}

// addTransport stands in for the guarded transport, so a test never uses the network.
type addTransport func(*http.Request) (*http.Response, error)

func (f addTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// addStubFetch has the server's fetches answered by fn.
func addStubFetch(fn addTransport) screens.Option {
	return screens.WithFetcher(sweep.Fetcher{Wrap: func(*http.Transport) http.RoundTripper { return fn }})
}

func stubPage(req *http.Request, status int, contentType, text string) *http.Response {
	return &http.Response{
		StatusCode: status,
		Status:     fmt.Sprintf("%d %s", status, http.StatusText(status)),
		Header:     http.Header{"Content-Type": {contentType}},
		Body:       io.NopCloser(strings.NewReader(text)),
		Request:    req,
	}
}

// adPage is a page with a schema.org JobPosting, as the fetcher reads one.
func adPage(role, company, description, closes string) string {
	ld := fmt.Sprintf(`{"@type":"JobPosting","title":%q,"hiringOrganization":{"name":%q},"description":%q,"validThrough":%q}`,
		role, company, description, closes)
	return `<!doctype html><html><head><title>` + role + `</title>` +
		`<script type="application/ld+json">` + ld + `</script></head><body><main><p>` + description + `</p></main></body></html>`
}

const longAd = "We are looking for an engineer to join a fictional team building a fictional product. " +
	"The role covers design, delivery and review across a small, friendly group. " +
	"You will work with product and design, write clear code, and help others do the same. " +
	"The team works in the open, reviews each other's work, and keeps a calm, steady pace. " +
	"Applicants should have experience with at least one general purpose language and a web stack. " +
	"This paragraph is long enough that the page is read as an ad rather than a blurb."

func TestAddFetchFillsOnlyEmptyFields(t *testing.T) {
	t.Parallel()
	fetch := addStubFetch(func(req *http.Request) (*http.Response, error) {
		return stubPage(req, http.StatusOK, "text/html", adPage("Fetched Role", "Fetched Co", longAd, "2026-12-20T00:00:00Z")), nil
	})
	r, cookie, _ := addServer(t, addWS, fetch)
	token := addToken(t, r, cookie)
	nonce, _ := addDialog(t, r, cookie)
	// The Owner typed a title and an ad; the rest are empty.
	form := url.Values{"url": {"https://example.test/jobs/9"}, "title": {"Typed Title"}, "company": {""},
		"track": {"SWE"}, "closes": {""}, "fit": {""}, "jd": {"Typed ad text."}, "nonce": {nonce}}
	page := body(t, addPost(r, cookie, token, "/leads/add/fetch", form))
	if !strings.Contains(page, `value="Typed Title"`) {
		t.Errorf("the fetch overwrote the typed title: %q", page)
	}
	if !strings.Contains(page, `value="Fetched Co"`) {
		t.Errorf("the fetch did not fill the empty company: %q", page)
	}
	if !strings.Contains(page, `value="2026-12-20"`) {
		t.Errorf("the fetch did not fill the empty closing date: %q", page)
	}
	if !strings.Contains(page, "Typed ad text.") || strings.Contains(page, longAd) {
		t.Errorf("the fetch overwrote the typed ad")
	}
	if !strings.Contains(page, `value="https://example.test/jobs/9"`) {
		t.Errorf("the URL changed")
	}
}

func TestAddFetchFailuresSayWhy(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, url, want string
	}{
		{"login needed", "https://www.seek.com.au/job/1", "needs a login"},
		{"not found", "https://example.test/gone", "was not found"},
		{"private address refused", "http://127.0.0.1:9/ad", "on this machine or a local network"},
		{"timeout", "https://slow.test/ad", "took too long"},
		{"thin page", "https://thin.test/ad", "built in the browser"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			fetch := addStubFetch(func(req *http.Request) (*http.Response, error) {
				switch req.URL.Host {
				case "example.test":
					return stubPage(req, http.StatusNotFound, "text/html", "gone"), nil
				case "127.0.0.1:9":
					return nil, fmt.Errorf("dial tcp %s: %w", req.URL.Host, documents.ErrNotPublic)
				case "slow.test":
					return nil, &net.DNSError{Err: "i/o timeout", Name: req.URL.Host, IsTimeout: true}
				case "thin.test":
					return stubPage(req, http.StatusOK, "text/html", "<html><body>Too short to be an ad.</body></html>"), nil
				}
				return nil, fmt.Errorf("unexpected fetch of %s", req.URL)
			})
			r, cookie, _ := addServer(t, addWS, fetch)
			token := addToken(t, r, cookie)
			nonce, _ := addDialog(t, r, cookie)
			form := url.Values{"url": {tc.url}, "title": {"A title"}, "company": {"A company"}, "track": {"SWE"},
				"closes": {""}, "fit": {""}, "jd": {""}, "nonce": {nonce}}
			page := html.UnescapeString(body(t, addPost(r, cookie, token, "/leads/add/fetch", form)))
			if !strings.Contains(page, tc.want) {
				t.Errorf("no plain reason %q in:\n%s", tc.want, page)
			}
			// The form goes on by hand.
			if !strings.Contains(page, `name="jd"`) || !strings.Contains(page, "Add Lead") {
				t.Errorf("the form did not come back for a failed fetch")
			}
		})
	}
}

func TestAddEscapesAHostileAd(t *testing.T) {
	t.Parallel()
	hostile := "&lt;script&gt;alert(1)&lt;/script&gt; " + longAd
	fetch := addStubFetch(func(req *http.Request) (*http.Response, error) {
		return stubPage(req, http.StatusOK, "text/html", adPage("Role", "Co", hostile, "")), nil
	})
	r, cookie, _ := addServer(t, addWS, fetch)
	token := addToken(t, r, cookie)
	nonce, _ := addDialog(t, r, cookie)
	form := url.Values{"url": {"https://example.test/ad"}, "title": {"R"}, "company": {"C"}, "track": {"SWE"},
		"closes": {""}, "fit": {""}, "nonce": {nonce}}
	page := body(t, addPost(r, cookie, token, "/leads/add/fetch", form))
	if strings.Contains(page, "<script>alert(1)</script>") || strings.Contains(page, "<img") {
		t.Errorf("the fetched ad is drawn as markup")
	}
	if !strings.Contains(page, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Errorf("the fetched ad is missing or mishandled")
	}
}

func TestAddDoubleSubmitCreatesOneLead(t *testing.T) {
	t.Parallel()
	r, cookie, root := addServer(t, addWS)
	token := addToken(t, r, cookie)
	nonce, _ := addDialog(t, r, cookie)
	form := validAdd()
	form.Set("nonce", nonce)
	form.Set("override", "1") // skip the duplicate warning, so the token is what refuses
	for i := 0; i < 2; i++ {
		if res := addPost(r, cookie, token, "/leads/add", form); res.StatusCode != http.StatusOK {
			t.Fatalf("submit %d: status %d", i+1, res.StatusCode)
		}
	}
	if apps := createdApps(t, root); len(apps) != 1 {
		t.Errorf("a double submit created %d Applications, want 1", len(apps))
	}
}

func TestAddPostNeedsThePagesToken(t *testing.T) {
	t.Parallel()
	r, cookie, _ := addServer(t, addWS)
	nonce, _ := addDialog(t, r, cookie)
	form := validAdd()
	form.Set("nonce", nonce)
	for _, target := range []string{"/leads/add", "/leads/add/fetch"} {
		res := addPost(r, cookie, "", target, form)
		if res.StatusCode != http.StatusForbidden {
			t.Errorf("POST %s without the page's token: status %d, want 403", target, res.StatusCode)
		}
	}
}

func TestAddSelectsTheNewLeadOnLeads(t *testing.T) {
	t.Parallel()
	r, cookie, root := addServer(t, addWS)
	token := addToken(t, r, cookie)
	nonce, _ := addDialog(t, r, cookie)
	form := validAdd()
	form.Set("nonce", nonce)
	form.Set("from", "/leads")
	page := body(t, addPost(r, cookie, token, "/leads/add", form))
	if apps := createdApps(t, root); len(apps) != 1 {
		t.Fatalf("no Lead was created")
	}
	id := "SWE/lumen-ferry-cloud-engineer-2026-12-14"
	if !strings.Contains(page, `data-rolecall-app="`+id+`"`) || !strings.Contains(page, "hx-swap-oob") {
		t.Errorf("the Leads screen was not told to select %s: %q", id, page)
	}
}

func TestAddWithNoTracksAddsTheFirst(t *testing.T) {
	t.Parallel()
	r, cookie, root := addServer(t, "") // a fresh Workspace: no workspace.json
	_, page := addDialog(t, r, cookie)
	if !strings.Contains(page, `name="track" type="text"`) || !strings.Contains(page, "your first Track") {
		t.Fatalf("Track is not a typed field with no Tracks: %q", page)
	}
	token := addToken(t, r, cookie)
	nonce, _ := addDialog(t, r, cookie)
	form := validAdd()
	form.Set("track", "Nursing")
	form.Set("nonce", nonce)
	body(t, addPost(r, cookie, token, "/leads/add", form))
	settings, err := another(t, root).Settings()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(settings.Tracks, []string{"Nursing"}) {
		t.Errorf("the Workspace's Tracks are %q, want the first Track", settings.Tracks)
	}
}

// inputTag is the <input …> or <select …> opening tag with that id, or "".
func inputTag(page, id string) string {
	m := regexp.MustCompile(`<(?:input|select|textarea) id="` + id + `"[^>]*>`).FindString(page)
	return m
}

func TestAddDialogIsTitledAndOpensOnTheURL(t *testing.T) {
	t.Parallel()
	r, cookie, _ := addServer(t, addWS)
	_, page := addDialog(t, r, cookie)
	if !strings.Contains(page, `<h2 id="dialog-title">Add a Lead</h2>`) {
		t.Errorf("the dialog is not titled \"Add a Lead\"")
	}
	if !strings.Contains(inputTag(page, "add-url"), "autofocus") {
		t.Errorf("the dialog does not open on the URL: %s", inputTag(page, "add-url"))
	}
	for _, id := range []string{"add-title", "add-company", "add-track", "add-closes", "add-jd"} {
		if strings.Contains(inputTag(page, id), "autofocus") {
			t.Errorf("%s also asks for the focus", id)
		}
	}
}

func TestAddFocusGoesToTheRefusalOrTheDuplicateBox(t *testing.T) {
	t.Parallel()
	r, cookie, _ := addServerAfter(t, addWS, withLumen)
	token := addToken(t, r, cookie)
	nonce, _ := addDialog(t, r, cookie)

	form := validAdd()
	form.Set("nonce", nonce)
	form.Set("title", "")
	page := body(t, addPost(r, cookie, token, "/leads/add", form))
	if strings.Contains(inputTag(page, "add-url"), "autofocus") || !strings.Contains(inputTag(page, "add-title"), "autofocus") {
		t.Errorf("a refused Title does not take the focus from the URL")
	}

	form = validAdd()
	form.Set("nonce", nonce)
	page = body(t, addPost(r, cookie, token, "/leads/add", form))
	if strings.Contains(inputTag(page, "add-url"), "autofocus") || !strings.Contains(page, `name="override" value="1" autofocus`) {
		t.Errorf("the duplicate warning does not take the focus to its box: %q", page)
	}
}

// Escape and Cancel ask "Discard changes?" when the dialog holds a draft (shell.js). A
// redraw returns the typed values as the form's defaults, so the page marks them.
func TestAddRedrawMarksTheTypedValuesAsADraft(t *testing.T) {
	t.Parallel()
	fetch := addStubFetch(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host == "bad.test" {
			return stubPage(req, http.StatusNotFound, "text/html", "gone"), nil
		}
		return stubPage(req, http.StatusOK, "text/html", adPage("Fetched Role", "Fetched Co", longAd, "")), nil
	})
	r, cookie, _ := addServerAfter(t, addWS, withLumen, fetch)
	token := addToken(t, r, cookie)
	nonce, fresh := addDialog(t, r, cookie)
	if strings.Contains(fresh, "data-draft") {
		t.Errorf("a fresh dialog is marked as a draft")
	}

	typed := func(change func(url.Values)) url.Values {
		f := url.Values{"url": {"https://example.test/jobs/9"}, "title": {"Typed Title"}, "company": {""},
			"track": {"SWE"}, "closes": {""}, "fit": {""}, "jd": {""}, "nonce": {nonce}}
		change(f)
		return f
	}
	cases := []struct {
		name, target string
		form         url.Values
	}{
		{"duplicate warning", "/leads/add", validAdd()},
		{"fetch", "/leads/add/fetch", typed(func(url.Values) {})},
		{"failed fetch", "/leads/add/fetch", typed(func(f url.Values) { f.Set("url", "https://bad.test/ad") })},
		{"saved URL", "/leads/add/fetch", typed(func(f url.Values) { f.Set("url", "https://example.test/jobs/1") })},
		{"refused URL", "/leads/add/fetch", typed(func(f url.Values) { f.Set("url", "not-a-url") })},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			tc.form.Set("nonce", nonce)
			page := body(t, addPost(r, cookie, token, tc.target, tc.form))
			if !strings.Contains(page, "data-draft") {
				t.Errorf("typed values come back unmarked, so Escape would drop them: %q", page)
			}
			if !strings.Contains(page, "<strong>Discard changes?</strong>") {
				t.Errorf("the redrawn dialog has no discard question")
			}
		})
	}

	// Nothing typed, nothing to discard: a refused empty fetch is not a draft.
	page := body(t, addPost(r, cookie, token, "/leads/add/fetch", url.Values{"url": {""}, "title": {""}, "company": {""},
		"track": {"SWE"}, "closes": {""}, "fit": {""}, "jd": {""}, "nonce": {nonce}}))
	if strings.Contains(page, "data-draft") {
		t.Errorf("an empty redrawn form is marked as a draft: %q", page)
	}
}

func TestAddFetchShowsProgressAndDisablesBothButtons(t *testing.T) {
	t.Parallel()
	r, cookie, _ := addServer(t, addWS)
	_, page := addDialog(t, r, cookie)
	fetch := regexp.MustCompile(`<button[^>]*>Fetch the ad</button>`).FindString(page)
	for _, want := range []string{`hx-disabled-elt="#add-fetch, #dialog-body .button-primary"`, `hx-indicator="#add-fetching"`} {
		if !strings.Contains(fetch, want) {
			t.Errorf("the Fetch button lacks %s: %s", want, fetch)
		}
	}
	if !strings.Contains(page, `id="add-fetching" role="status">Fetching the ad…</span>`) {
		t.Errorf("nothing says the ad is being fetched")
	}
	// Add Lead is disabled while it saves, too, so a double click cannot add twice.
	// (Not inherited by the Closes echo, which would find no button to disable.)
	if !strings.Contains(page, `hx-disabled-elt="find .button-primary" hx-disinherit="hx-disabled-elt"`) {
		t.Errorf("the form does not disable Add Lead while it saves")
	}
	if !regexp.MustCompile(`<button type="submit" class="button-primary">Add Lead</button>`).MatchString(page) {
		t.Errorf("the dialog has no Add Lead button for the Fetch button to disable")
	}
}

func TestAddWarnsOfASavedURLBeforeAnyRequest(t *testing.T) {
	t.Parallel()
	var requests int
	fetch := addStubFetch(func(req *http.Request) (*http.Response, error) {
		requests++
		return stubPage(req, http.StatusOK, "text/html", adPage("Fetched Role", "Fetched Co", longAd, "")), nil
	})
	r, cookie, _ := addServerAfter(t, addWS, withLumen, fetch)
	token := addToken(t, r, cookie)
	nonce, _ := addDialog(t, r, cookie)
	form := url.Values{"url": {"https://example.test/jobs/1"}, "title": {""}, "company": {""}, "track": {"SWE"},
		"closes": {""}, "fit": {""}, "jd": {""}, "nonce": {nonce}}

	page := body(t, addPost(r, cookie, token, "/leads/add/fetch", form))
	if requests != 0 {
		t.Fatalf("a saved URL was fetched: %d requests", requests)
	}
	if !strings.Contains(page, "looks like this one") || !strings.Contains(page, `href="`+r.base+`/leads?app=SWE%2Flumen"`) {
		t.Errorf("no warning naming the saved Application: %q", page)
	}
	if strings.Contains(page, `value="Fetched Co"`) {
		t.Errorf("the form was filled from a fetch that should not have run")
	}

	// "This is a different role" lets the Owner fetch it anyway.
	form.Set("override", "1")
	page = body(t, addPost(r, cookie, token, "/leads/add/fetch", form))
	if requests != 1 || !strings.Contains(page, `value="Fetched Co"`) {
		t.Errorf("ticking different role did not fetch: %d requests", requests)
	}
}

func TestAddEchoesTheClosesDate(t *testing.T) {
	t.Parallel()
	r, cookie, _ := addServer(t, addWS)
	_, page := addDialog(t, r, cookie)
	closes := inputTag(page, "add-closes")
	for _, want := range []string{`hx-get="` + r.base + `/leads/add/closes"`, `hx-trigger="input changed delay:200ms"`, `hx-target="#add-closes-echo"`} {
		if !strings.Contains(closes, want) {
			t.Errorf("the Closes field lacks %s: %s", want, closes)
		}
	}
	if !strings.Contains(page, `id="add-closes-echo" role="status"></small>`) {
		t.Errorf("no place under Closes for the date it reads")
	}

	cases := []struct{ typed, want string }{
		{"fri", "→ Fri 18 Dec 2026"},
		{"2026-12-15", "→ Tue 15 Dec 2026"},
		{"whenever", ""},
		{"", ""},
	}
	for _, tc := range cases {
		res := r.send(http.MethodGet, "/leads/add/closes?closes="+url.QueryEscape(tc.typed), func(q *http.Request) {
			q.AddCookie(cookie)
			q.Header.Set("HX-Request", "true")
		})
		if got := body(t, res); got != tc.want {
			t.Errorf("Closes %q reads back %q, want %q", tc.typed, got, tc.want)
		}
	}

	// A redraw shows the date for the value it kept.
	token := addToken(t, r, cookie)
	nonce, _ := addDialog(t, r, cookie)
	form := validAdd()
	form.Set("nonce", nonce)
	form.Set("title", "")
	page = body(t, addPost(r, cookie, token, "/leads/add", form))
	if !strings.Contains(page, `id="add-closes-echo" role="status">→ Tue 15 Dec 2026</small>`) {
		t.Errorf("the redrawn form lost the date under Closes: %q", page)
	}
}

func TestAddClosesFitsItsPlaceholder(t *testing.T) {
	t.Parallel()
	r, cookie, _ := addServer(t, addWS)
	_, page := addDialog(t, r, cookie)
	// Examples can wrap below the input even when a narrow window clips placeholders.
	if !strings.Contains(page, `id="add-closes-hint">tomorrow · fri · &#43;7d · 30 Nov · 2026-12-01</small>`) || !strings.Contains(inputTag(page, "add-closes"), `aria-describedby="add-closes-hint"`) {
		t.Errorf("Closes lacks linked date examples: %s", inputTag(page, "add-closes"))
	}
}

func TestAddFromAnyScreenLinksToTheNewLead(t *testing.T) {
	t.Parallel()
	cases := []struct {
		from     string
		wantLink bool
	}{
		{"/today", true}, {"/drafts", true}, {"/pipeline?view=applied", true}, {"/search?q=x", true}, {"/stats", true}, {"", true},
		{"/leads", false}, {"/leads?track=SWE", false},
	}
	for _, tc := range cases {
		t.Run(tc.from, func(t *testing.T) {
			r, cookie, root := addServer(t, addWS)
			token := addToken(t, r, cookie)
			nonce, _ := addDialog(t, r, cookie)
			form := validAdd()
			form.Set("nonce", nonce)
			form.Set("from", tc.from)
			page := body(t, addPost(r, cookie, token, "/leads/add", form))
			if len(createdApps(t, root)) != 1 {
				t.Fatalf("no Lead was created")
			}
			// The Leads list, when it is redrawn, links to the Lead itself; the message is what
			// is asked about.
			message := regexp.MustCompile(`<div class="feedback-box"(?: data-saved-lead)?>.*</div></div>`).FindString(page)
			href := `href="` + r.base + `/leads?app=SWE%2Flumen-ferry-cloud-engineer-2026-12-14"`
			if tc.wantLink {
				says(t, message, "data-saved-lead", "data-dismiss-lead")
			}
			if got := strings.Contains(message, href); got != tc.wantLink {
				t.Errorf("message links to the Lead on Leads = %v, want %v: %q", got, tc.wantLink, message)
			}
			if !strings.Contains(message, "Added Lead · Cloud Engineer") {
				t.Errorf("the link replaced the message: %q", page)
			}
		})
	}
}

func TestAddFromAnotherScreenLinkOpensTheLeadOnLeads(t *testing.T) {
	t.Parallel()
	r, cookie, _ := addServer(t, addWS)
	token := addToken(t, r, cookie)
	nonce, _ := addDialog(t, r, cookie)
	form := validAdd()
	form.Set("nonce", nonce)
	form.Set("from", "/drafts")
	page := body(t, addPost(r, cookie, token, "/leads/add", form))
	m := regexp.MustCompile(`href="([^"]*/leads\?app=[^"]*)"`).FindStringSubmatch(page)
	if m == nil {
		t.Fatalf("no link: %q", page)
	}
	leads := body(t, r.send(http.MethodGet, strings.TrimPrefix(html.UnescapeString(m[1]), r.base), func(q *http.Request) { q.AddCookie(cookie) }))
	if !strings.Contains(leads, "Cloud Engineer") || !strings.Contains(leads, `data-rolecall-app="SWE/lumen-ferry-cloud-engineer-2026-12-14"`) {
		t.Errorf("the link does not open the new Lead on Leads")
	}
}
