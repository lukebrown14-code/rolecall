package mcp_test

// fetch_ad. Every page is served from memory, or refused by the real transport before it
// connects, so no test reaches the network.

import (
	"context"
	"io"
	"maps"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/sweep"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

type fetchedAd struct {
	Text           string            `json:"text"`
	JDCompleteness string            `json:"jd_completeness"`
	Facts          map[string]string `json:"facts"`
	Signals        []struct {
		Label string `json:"label"`
		Kind  string `json:"kind"`
	} `json:"signals"`
	URL           string   `json:"url"`
	AggregatorURL string   `json:"aggregator_url"`
	Warnings      []string `json:"warnings"`
}

// webPage is one answer of the web the fetch tool is given.
type webPage struct {
	status int
	ctype  string
	body   string
}

func htmlPage(body string) webPage {
	return webPage{status: http.StatusOK, ctype: "text/html; charset=utf-8", body: body}
}

// serveWeb has fetches answered from pages; any other address is a 404.
func serveWeb(pages map[string]webPage) mcp.Option {
	return served(func(*http.Transport) http.RoundTripper {
		return roundTripper(func(r *http.Request) (*http.Response, error) {
			got, ok := pages[r.URL.String()]
			if !ok {
				got = webPage{status: http.StatusNotFound}
			}
			return &http.Response{
				StatusCode: got.status, Header: http.Header{"Content-Type": {got.ctype}},
				Body: io.NopCloser(strings.NewReader(got.body)), Request: r,
			}, nil
		})
	})
}

// served has every fetch go through wrap.
func served(wrap func(guarded *http.Transport) http.RoundTripper) mcp.Option {
	return mcp.WithFetcher(sweep.Fetcher{Wrap: wrap})
}

// fetchSession serves the sweep tools on a copy of the fixture Workspace.
func fetchSession(t *testing.T, options ...mcp.Option) (*sdk.ClientSession, string) {
	t.Helper()
	root := testenv.ImportedFixture(t, fixtures)
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	testenv.AllowGuardrails(t, s)
	return connect(t, mcp.SweepTools(s, "", options...)), root
}

var longAd = strings.Repeat("Plan the fictional sailings. ", 30)

// fetch_ad sends an address the model wrote to a host it chose, so it is not read-only:
// a client that asks before any other tool asks before this one. It changes nothing.
func TestFetchAdIsOpenWorldAndNotReadOnly(t *testing.T) {
	t.Parallel()
	session, _ := fetchSession(t)
	listed, err := session.ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(listed.Tools, func(tool *sdk.Tool) bool { return tool.Name == "fetch_ad" })
	if i < 0 {
		t.Fatal("fetch_ad is not listed")
	}
	a := listed.Tools[i].Annotations
	if a.ReadOnlyHint || a.OpenWorldHint == nil || !*a.OpenWorldHint || a.DestructiveHint == nil || *a.DestructiveHint || a.IdempotentHint {
		t.Errorf("annotations = %+v, want open-world, not read-only and not destructive", a)
	}
}

func TestFetchAdReturnsTheAdAndWritesNothing(t *testing.T) {
	t.Parallel()
	web := serveWeb(map[string]webPage{
		"https://jobs.example.test/1": htmlPage(`<script type="application/ld+json">{"@type":"JobPosting",
			"title":"Harbour Planner","hiringOrganization":{"name":"Example Ferries"},
			"validThrough":"2030-01-02T00:00:00Z","datePosted":"2029-12-01","employmentType":"FULL_TIME",
			"baseSalary":{"currency":"AUD","value":{"minValue":90000,"maxValue":100000,"unitText":"YEAR"}},
			"description":"<p>` + longAd + `Australian citizens only.</p>"}</script>`),
	})
	session, root := fetchSession(t, web)
	before := tree(t, root)
	out := decode[fetchedAd](t, callTool(t, session, "fetch_ad", map[string]any{"url": "https://jobs.example.test/1"}))
	want := map[string]string{"title": "Harbour Planner", "company": "Example Ferries", "closes": "2030-01-02",
		"posted": "2029-12-01", "employment": "Full Time", "pay": "AUD 90000-100000 year"}
	if !maps.Equal(out.Facts, want) {
		t.Errorf("facts = %v, want %v", out.Facts, want)
	}
	if !strings.HasPrefix(out.Text, "Plan the fictional sailings.") || out.URL != "https://jobs.example.test/1" ||
		out.AggregatorURL != "" || out.JDCompleteness != "" || len(out.Warnings) != 0 {
		t.Errorf("out = %+v", out)
	}
	if len(out.Signals) == 0 || out.Signals[0].Kind != "blocker" {
		t.Errorf("signals = %+v, want the citizenship blocker first", out.Signals)
	}
	// Only the cache capture_lead saves from is written.
	after := tree(t, root)
	maps.DeleteFunc(after, func(path, _ string) bool { return strings.Contains(path, store.FetchedAdsDir) })
	if !maps.Equal(before, after) {
		t.Error("fetch_ad changed the Workspace")
	}
}

func TestFetchAdFollowsAListingAndSaysWhenItCannot(t *testing.T) {
	t.Parallel()
	const listing = "https://www.adzuna.com.au/details/1"
	link := `<a href="https://boards.greenhouse.io/exampleco/jobs/1?token=abc">Apply on company site</a>`
	web := serveWeb(map[string]webPage{
		listing: htmlPage(`<p>` + longAd + `</p>` + link),
		"https://boards.greenhouse.io/exampleco/jobs/1?token=abc": htmlPage("<p>The employer's own ad. " + longAd + "</p>"),
	})
	session, _ := fetchSession(t, web)
	out := decode[fetchedAd](t, callTool(t, session, "fetch_ad", map[string]any{"url": listing}))
	if out.AggregatorURL != listing || !strings.HasPrefix(out.URL, "https://boards.greenhouse.io/") ||
		!strings.Contains(out.Text, "The employer's own ad.") || out.JDCompleteness != "" {
		t.Errorf("out = %+v", out)
	}

	// The same listing, where the employer's posting cannot be read.
	session, _ = fetchSession(t, serveWeb(map[string]webPage{listing: htmlPage(`<p>` + longAd + `</p>` + link)}))
	out = decode[fetchedAd](t, callTool(t, session, "fetch_ad", map[string]any{"url": listing}))
	if out.URL != listing || out.AggregatorURL != "" || out.JDCompleteness != "summary" || len(out.Warnings) != 1 ||
		!strings.Contains(out.Warnings[0], "https://boards.greenhouse.io/exampleco/jobs/1?token=abc") {
		t.Errorf("out = %+v", out)
	}
}

// A listing link that itself answers 30x to the employer's page was followed: the page read
// is the employer's, so the listing is kept as aggregator_url and nothing calls the text a
// listing site's copy.
func TestFetchAdKeepsTheListingWhenItRedirectsToTheEmployer(t *testing.T) {
	t.Parallel()
	const listing = "https://www.adzuna.com.au/details/1"
	const employer = "https://jobs.example.test/ad/1"
	web := served(func(*http.Transport) http.RoundTripper {
		return roundTripper(func(r *http.Request) (*http.Response, error) {
			switch r.URL.String() {
			case listing:
				return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": {employer}},
					Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
			case employer:
				return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/html"}},
					Body: io.NopCloser(strings.NewReader("<p>The employer's own ad. " + longAd + "</p>")), Request: r}, nil
			}
			return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
		})
	})
	session, _ := fetchSession(t, web)

	out := decode[fetchedAd](t, callTool(t, session, "fetch_ad", map[string]any{"url": listing}))

	if out.URL != employer || out.AggregatorURL != listing || out.JDCompleteness != "" || len(out.Warnings) != 0 ||
		!strings.Contains(out.Text, "The employer's own ad.") {
		t.Errorf("out = %+v, want the employer's ad, aggregator_url %s and no warning", out, listing)
	}
}

func TestFetchAdWarnsAboutShortUnclearAndVeryLongText(t *testing.T) {
	t.Parallel()
	web := serveWeb(map[string]webPage{
		"https://example.test/short": htmlPage("<p>Closing date: soon. " + strings.Repeat("Sail. ", 80) + "</p>"),
		"https://example.test/long":  htmlPage("<p>" + strings.Repeat("Sail. ", 30_000) + "</p>"),
	})
	session, _ := fetchSession(t, web)
	out := decode[fetchedAd](t, callTool(t, session, "fetch_ad", map[string]any{"url": "https://example.test/short"}))
	if out.JDCompleteness != "blurb" || out.Facts["closes"] != "" || len(out.Warnings) != 1 ||
		!strings.Contains(out.Warnings[0], "closes_unclear") {
		t.Errorf("short = %+v", out)
	}
	out = decode[fetchedAd](t, callTool(t, session, "fetch_ad", map[string]any{"url": "https://example.test/long"}))
	if len([]rune(out.Text)) != 100_000 || len(out.Warnings) != 1 || !strings.Contains(out.Warnings[0], "cut off") {
		t.Errorf("long: %d characters, warnings %q", len([]rune(out.Text)), out.Warnings)
	}
}

func TestFetchAdFailures(t *testing.T) {
	t.Parallel()
	web := serveWeb(map[string]webPage{
		"https://example.test/blocked?token=hidden": {status: http.StatusForbidden, body: secret},
		"https://example.test/broken":               {status: http.StatusInternalServerError, body: secret},
		"https://example.test/file":                 {status: http.StatusOK, ctype: "application/pdf", body: secret},
		"https://example.test/thin":                 htmlPage("<p>" + secret + "</p>"),
	})
	session, root := fetchSession(t, web)
	for _, tc := range []struct {
		url  string
		code mcp.Code
		kind string
	}{
		{"example.test/job", mcp.Invalid, "bad_url"},
		{"file:///etc/hostname", mcp.Invalid, "bad_url"},
		{"/etc/hostname", mcp.Invalid, "bad_url"},
		{"https://user:" + "hidden" + "@example.test/a", mcp.Invalid, "credentials"},
		{"https://www.seek.com.au/job/1?token=hidden", mcp.Refused, "login_wall"},
		{"https://example.test/missing", mcp.NotFound, "not_found"},
		{"https://example.test/blocked?token=hidden", mcp.ExternalFailed, "blocked"},
		{"https://example.test/broken", mcp.ExternalFailed, "unreachable"},
		{"https://example.test/file", mcp.ExternalFailed, "non_html"},
		{"https://example.test/thin", mcp.ExternalFailed, "thin_page"},
	} {
		got := refuses(t, session, root, "fetch_ad", map[string]any{"url": tc.url}, tc.code)
		if !strings.HasPrefix(got.Message, tc.kind+": ") || strings.Contains(got.Message, "hidden") ||
			strings.Contains(got.Message, secret) {
			t.Errorf("%s: message = %q, want kind %s with no query or page text", tc.url, got.Message, tc.kind)
		}
	}
}

// The real transport: a server on this machine is refused before it is reached.
func TestFetchAdRefusesThisMachine(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("the local server was reached")
	}))
	defer server.Close()
	session, root := fetchSession(t)
	got := refuses(t, session, root, "fetch_ad", map[string]any{"url": server.URL}, mcp.Refused)
	if !strings.HasPrefix(got.Message, "local_address: ") {
		t.Errorf("message = %q", got.Message)
	}
}

func TestFetchAdStopsWhenTheCallIsCancelled(t *testing.T) {
	t.Parallel()
	started, stopped := make(chan struct{}), make(chan struct{})
	web := served(func(*http.Transport) http.RoundTripper {
		return roundTripper(func(r *http.Request) (*http.Response, error) {
			close(started)
			<-r.Context().Done()
			close(stopped)
			return nil, r.Context().Err()
		})
	})
	session, _ := fetchSession(t, web)
	ctx, cancel := context.WithCancel(t.Context())
	go func() {
		<-started
		cancel()
	}()
	if _, err := session.CallTool(ctx, &sdk.CallToolParams{Name: "fetch_ad", Arguments: map[string]any{"url": "https://example.test/slow"}}); err == nil {
		t.Error("want the cancelled call to fail")
	}
	// Without cancellation this waits for the fetch's own 20 second limit.
	select {
	case <-stopped:
	case <-t.Context().Done():
		t.Error("the fetch was not cancelled")
	}
}

// An address longer than any job ad's, or with a longer query string, could carry the
// Owner's data out to a host the model chose. It is refused before any request, and the
// message does not repeat it.
func TestFetchAdRefusesAnOverlongAddress(t *testing.T) {
	t.Parallel()
	reached := map[string]bool{}
	web := served(func(*http.Transport) http.RoundTripper {
		return roundTripper(func(r *http.Request) (*http.Response, error) {
			reached[r.URL.String()] = true
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/html"}},
				Body: io.NopCloser(strings.NewReader("<p>" + longAd + "</p>")), Request: r}, nil
		})
	})
	session, root := fetchSession(t, web)
	const base = "https://jobs.example.test/" // 26 characters
	longest := base + strings.Repeat("p", 2000-len(base)-len("?q=")-1021) + "?q=" + strings.Repeat("v", 1021)
	for _, link := range []string{
		base + strings.Repeat("p", 2001-len(base)),
		base + "ad?q=" + strings.Repeat("v", 1023),
		longest + "x",
	} {
		got := refuses(t, session, root, "fetch_ad", map[string]any{"url": link}, mcp.Invalid)
		if !strings.HasPrefix(got.Message, "too_long: ") || strings.Contains(got.Message, "vvvv") || strings.Contains(got.Message, "pppp") {
			t.Errorf("%d characters: message = %q, want too_long without the address", len(link), got.Message)
		}
		if reached[link] || reached[link[:len(link)-1]] {
			t.Errorf("%d characters: the address was fetched", len(link))
		}
	}
	// 2,000 characters with a 1,024-character query string is still read.
	if len(longest) != 2000 {
		t.Fatalf("longest is %d characters", len(longest))
	}
	callTool(t, session, "fetch_ad", map[string]any{"url": longest})
	if !reached[longest] {
		t.Error("a 2,000-character address was not fetched")
	}
}

// Each fetch_ad call leaves one record: the host the model chose, when, and how it ended.
// Never the path, the query string or the page, which may hold what it was meant to carry.
func TestFetchAdLeavesARecordOfEachCall(t *testing.T) {
	t.Parallel()
	web := serveWeb(map[string]webPage{"https://jobs.example.test/1?ref=hidden": htmlPage("<p>" + longAd + "</p>")})
	var mu sync.Mutex
	var records []mcp.FetchRecord
	session, root := fetchSession(t, web, mcp.WithFetchRecord(func(r mcp.FetchRecord) {
		mu.Lock()
		defer mu.Unlock()
		records = append(records, r)
	}))
	before := time.Now()
	callTool(t, session, "fetch_ad", map[string]any{"url": "https://jobs.example.test/1?ref=hidden"})
	refuses(t, session, root, "fetch_ad", map[string]any{"url": "https://example.test/missing-hidden"}, mcp.NotFound)
	refuses(t, session, root, "fetch_ad", map[string]any{"url": "https://jobs.example.test/a?q=" + strings.Repeat("hidden", 200)}, mcp.Invalid)
	refuses(t, session, root, "fetch_ad", map[string]any{"url": "hidden.example.test/job"}, mcp.Invalid)
	after := time.Now()

	mu.Lock()
	defer mu.Unlock()
	want := []mcp.FetchRecord{
		{Tool: "fetch_ad", Host: "jobs.example.test", Outcome: "ok"},
		{Tool: "fetch_ad", Host: "example.test", Outcome: "not_found"},
		{Tool: "fetch_ad", Host: "jobs.example.test", Outcome: "too_long"},
		{Tool: "fetch_ad", Host: "", Outcome: "bad_url"},
	}
	if len(records) != len(want) {
		t.Fatalf("records = %+v, want %d", records, len(want))
	}
	for i, got := range records {
		if got.At.Before(before) || got.At.After(after) {
			t.Errorf("record %d at %v, want between %v and %v", i, got.At, before, after)
		}
		got.At = time.Time{}
		if got != want[i] {
			t.Errorf("record %d = %+v, want %+v", i, got, want[i])
		}
	}
}
