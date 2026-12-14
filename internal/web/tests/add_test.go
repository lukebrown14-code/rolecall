package web_test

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
	"strings"
	"testing"
	"time"

	buildnet "github.com/lukebrown14-code/rolecall/internal/build"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/sweep"
	"github.com/lukebrown14-code/rolecall/internal/web"
)

// addNow is the day the Add tests run on, so a created folder's name is fixed.
var addNow = time.Date(2026, 12, 14, 9, 0, 0, 0, time.Local)

// addWS is the fixture workspace.json the Add tests start from: two Tracks, so Track is a
// choice rather than a typed first one.
const addWS = `{"tracks":["SWE","Platform"]}`

// addServer is one run over a temp Workspace with its own workspace.json and jobs/.
func addServer(t *testing.T, wsJSON string) (*run, *http.Cookie, string) {
	t.Helper()
	root := t.TempDir()
	if wsJSON != "" {
		write(t, filepath.Join(root, "workspace.json"), wsJSON)
	}
	if err := os.MkdirAll(filepath.Join(root, "jobs"), 0o700); err != nil {
		t.Fatal(err)
	}
	r := startIn(t, root, web.WithClock(func() time.Time { return addNow }), web.WithWatchWindow(10*time.Millisecond))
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
	s, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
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
	meta, err := os.ReadFile(filepath.Join(apps[0].Folder, "meta.yml"))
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

func TestAddRefusesEachInvalidField(t *testing.T) {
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
	r, cookie, root := addServer(t, addWS)
	write(t, filepath.Join(root, "jobs", "SWE", "lumen", "meta.yml"),
		meta("Lumen Ferry", "Lead", `url: "https://example.test/jobs/1"`))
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
	// Adding anyway, as internal/app lets the Owner.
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

func addStubFetch(t *testing.T, fn addTransport) {
	t.Helper()
	restore := sweep.WrapTransportForTests(func(*http.Transport) http.RoundTripper { return fn })
	t.Cleanup(restore)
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
	addStubFetch(t, func(req *http.Request) (*http.Response, error) {
		return stubPage(req, http.StatusOK, "text/html", adPage("Fetched Role", "Fetched Co", longAd, "2026-12-20T00:00:00Z")), nil
	})
	r, cookie, _ := addServer(t, addWS)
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
			addStubFetch(t, func(req *http.Request) (*http.Response, error) {
				switch req.URL.Host {
				case "example.test":
					return stubPage(req, http.StatusNotFound, "text/html", "gone"), nil
				case "127.0.0.1:9":
					return nil, fmt.Errorf("dial tcp %s: %w", req.URL.Host, buildnet.ErrNotPublic)
				case "slow.test":
					return nil, &net.DNSError{Err: "i/o timeout", Name: req.URL.Host, IsTimeout: true}
				case "thin.test":
					return stubPage(req, http.StatusOK, "text/html", "<html><body>Too short to be an ad.</body></html>"), nil
				}
				return nil, fmt.Errorf("unexpected fetch of %s", req.URL)
			})
			r, cookie, _ := addServer(t, addWS)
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
	hostile := "&lt;script&gt;alert(1)&lt;/script&gt; " + longAd
	addStubFetch(t, func(req *http.Request) (*http.Response, error) {
		return stubPage(req, http.StatusOK, "text/html", adPage("Role", "Co", hostile, "")), nil
	})
	r, cookie, _ := addServer(t, addWS)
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
	ws, err := os.ReadFile(filepath.Join(root, "workspace.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(ws), "Nursing") {
		t.Errorf("workspace.json = %q, want the first Track", ws)
	}
}
