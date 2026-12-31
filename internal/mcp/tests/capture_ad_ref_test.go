package mcp_test

// capture_lead of the ad fetch_ad read, by its ad_ref. Every page is served from memory.

import (
	"errors"
	"fmt"
	"io"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/sweep"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// fetchRef is the ad_ref fetch_ad gives for url.
func fetchRef(t *testing.T, session *sdk.ClientSession, url string) string {
	t.Helper()
	out := decode[fetchedRef](t, callTool(t, session, "fetch_ad", map[string]any{"url": url}))
	if out.AdRef == "" {
		t.Fatalf("no ad_ref for %s: %q", url, out.Warnings)
	}
	return out.AdRef
}

type fetchedRef struct {
	AdRef          string   `json:"ad_ref"`
	JDCompleteness string   `json:"jd_completeness"`
	Warnings       []string `json:"warnings"`
}

// refArgs is a capture_lead call of the ad fetch_ad reads at url, with changes over it.
func refArgs(t *testing.T, session *sdk.ClientSession, url string, changes map[string]any) map[string]any {
	t.Helper()
	args := map[string]any{"track": "SWE", "ad_ref": fetchRef(t, session, url)}
	maps.Copy(args, changes)
	return args
}

type capturedAd struct {
	ID             string   `json:"id"`
	JDCompleteness string   `json:"jd_completeness"`
	Warnings       []string `json:"warnings"`
}

// wholeAd is far longer than a blurb, and longer than a client would care to retype.
var wholeAd = strings.Repeat("Plan the fictional sailings. ", 60) + "Last line of the ad."

// postingPage is a page whose JobPosting data holds description, posted posted.
func postingPage(description, posted, extra string) webPage {
	return htmlPage(fmt.Sprintf(`<script type="application/ld+json">{"@type":"JobPosting","title":"Harbour Planner",
		"hiringOrganization":{"name":"Example Ferries"},"datePosted":%q,"validThrough":"2099-01-02",
		"description":"<p>%s</p>"}</script><nav>Menu</nav><p>%s</p>%s`, posted, description, description, extra))
}

func today() string { return time.Now().Format(time.DateOnly) }

func TestCaptureLeadSavesTheWholeAdFetchAdRead(t *testing.T) {
	t.Parallel()
	const link = "https://jobs.example.test/1"
	posted := today()
	session, root := urlSession(t, serveWeb(map[string]webPage{link: postingPage(wholeAd, posted, "")}))

	out := decode[capturedAd](t, callTool(t, session, "capture_lead", refArgs(t, session, link, nil)))

	folder := filepath.Join(root, "jobs", filepath.FromSlash(out.ID))
	if jd := read(t, filepath.Join(folder, "jd.md")); !strings.Contains(jd, wholeAd) {
		t.Errorf("jd.md = %q, want the whole ad", jd)
	}
	meta := recordText(t, root, out.ID)
	for _, want := range []string{"Harbour Planner", "Example Ferries", `jd_completeness: "full"`, link, posted, "2099-01-02"} {
		if !strings.Contains(meta, want) {
			t.Errorf("meta.yml lacks %q:\n%s", want, meta)
		}
	}
	if out.JDCompleteness != "full" || len(out.Warnings) == 0 || !strings.Contains(out.Warnings[len(out.Warnings)-1], "Harbour Planner") {
		t.Errorf("out = %+v", out)
	}

	got := refuses(t, session, root, "capture_lead", refArgs(t, session, link, nil), mcp.Refused)
	if !strings.Contains(got.Message, out.ID) {
		t.Errorf("duplicate message = %q", got.Message)
	}
}

func TestCaptureLeadFromAnAdRefKeepsWhatTheClientGives(t *testing.T) {
	t.Parallel()
	const link = "https://jobs.example.test/1"
	session, root := urlSession(t, serveWeb(map[string]webPage{link: postingPage(wholeAd, today(), "")}))

	out := decode[capturedAd](t, callTool(t, session, "capture_lead", refArgs(t, session, link, map[string]any{
		"title": "Tide Planner", "company": "Example Harbour", "posted": "2000-01-01",
		"url": "https://jobs.example.test/corrected", "closes": "2098-05-05", "ignore_search_rules": true,
	})))

	meta := recordText(t, root, out.ID)
	for _, want := range []string{"Tide Planner", "Example Harbour", "2000-01-01", "2098-05-05", "/corrected"} {
		if !strings.Contains(meta, want) {
			t.Errorf("meta.yml lacks %q:\n%s", want, meta)
		}
	}
	if strings.Contains(meta, "Harbour Planner") || strings.Contains(meta, "2099-01-02") {
		t.Errorf("meta.yml took the page's facts over the client's:\n%s", meta)
	}
}

// The age limit applies to the date read from the page, as to one the client gives.
func TestCaptureLeadFromAnAdRefAppliesSearchRules(t *testing.T) {
	t.Parallel()
	const link = "https://jobs.example.test/1"
	old := time.Now().AddDate(-1, 0, 0).Format(time.DateOnly)
	session, root := urlSession(t, serveWeb(map[string]webPage{link: postingPage(wholeAd, old, "")}))

	got := refuses(t, session, root, "capture_lead", refArgs(t, session, link, nil), mcp.Refused)
	if !strings.Contains(got.Message, "Search rule") {
		t.Errorf("message = %q", got.Message)
	}
}

// full is recorded only when the page shows the text is the whole ad.
func TestCaptureLeadFromAnAdRefDoesNotCallDoubtfulTextFull(t *testing.T) {
	t.Parallel()
	const listing = "https://www.adzuna.com.au/details/1"
	long := "<p>" + wholeAd + "</p>"
	for name, tc := range map[string]struct {
		url, want string
		page      webPage
	}{
		"no posting data": {"https://example.test/plain", "", htmlPage(long)},
		"trails off":      {"https://example.test/teaser", "", postingPage(wholeAd+"...", today(), "")},
		"read more":       {"https://example.test/more", "", postingPage(wholeAd, today(), "<p>Read more</p>")},
		"other text":      {"https://example.test/other", "", htmlPage(`<script type="application/ld+json">{"@type":"JobPosting","description":"` + strings.Repeat("Crew the ferry. ", 45) + `"}</script><p>` + strings.Repeat(wholeAd, 2) + `</p>`)},
		"cut off":         {"https://example.test/huge", "summary", postingPage(wholeAd, today(), "<!--"+strings.Repeat("x", int(sweep.MaxBytes))+"-->")},
		"listing copy":    {listing, "summary", postingPage(wholeAd, today(), "")},
		"blurb":           {"https://example.test/short", "blurb", htmlPage("<p>" + strings.Repeat("Sail. ", 80) + "</p>")},
		"continue inline": {"https://example.test/continue", "", postingPage(wholeAd+" Continue reading to apply.", today(), "")},
		"teaser shown": {"https://example.test/shown", "", htmlPage(`<script type="application/ld+json">{"@type":"JobPosting","description":"` +
			wholeAd + " " + wholeAd + `"}</script><p>` + wholeAd + ` Continue reading</p>`)},
		"password form": {"https://example.test/form", "", postingPage(wholeAd, today(), `<input type="password">`)},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			session, root := urlSession(t, serveWeb(map[string]webPage{tc.url: tc.page}))
			out := decode[capturedAd](t, callTool(t, session, "capture_lead", refArgs(t, session, tc.url,
				map[string]any{"title": "Harbour Planner", "company": "Example Ferries"})))
			meta := recordText(t, root, out.ID)
			if out.JDCompleteness != tc.want || strings.Contains(meta, `jd_completeness: "full"`) ||
				(tc.want != "" && !strings.Contains(meta, `jd_completeness: "`+tc.want+`"`)) ||
				(tc.want == "" && strings.Contains(meta, "jd_completeness")) {
				t.Errorf("jd_completeness = %q, want %q:\n%s", out.JDCompleteness, tc.want, meta)
			}
		})
	}
}

// A page whose own title is set by JavaScript may hold no title but an icon's.
func TestFetchAdDoesNotTakeAnIconTitleForThePages(t *testing.T) {
	t.Parallel()
	const link = "https://example.test/icon"
	session, root := urlSession(t, serveWeb(map[string]webPage{
		link: postingPage(wholeAd, today(), `<header><svg><title>Sign in</title><path d="M0"/></svg></header>`),
	}))
	out := decode[capturedAd](t, callTool(t, session, "capture_lead", refArgs(t, session, link, nil)))
	if meta := recordText(t, root, out.ID); !strings.Contains(meta, `jd_completeness: "full"`) {
		t.Errorf("meta.yml:\n%s", meta)
	}
}

// A preview behind a sign-in is not the ad, whatever posting data it carries.
func TestFetchAdKeepsNoSignInPage(t *testing.T) {
	t.Parallel()
	const link = "https://example.test/preview"
	for name, extra := range map[string]string{
		"password form": `<title>Sign in</title><input type="password">`,
		"title alone":   `<title>Sign in to Example Ferries</title>`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			session, root := urlSession(t, serveWeb(map[string]webPage{link: postingPage(wholeAd, today(), extra)}))
			before := tree(t, root)
			out := decode[fetchedRef](t, callTool(t, session, "fetch_ad", map[string]any{"url": link}))
			if out.AdRef != "" || !strings.Contains(strings.Join(out.Warnings, " "), "sign in") {
				t.Errorf("out = %+v", out)
			}
			if !maps.Equal(before, tree(t, root)) {
				t.Error("a sign-in page was kept")
			}
		})
	}
}

// capture_lead sends nothing: an address a model wrote reaches the web only by fetch_ad.
func TestCaptureLeadMakesNoRequest(t *testing.T) {
	t.Parallel()
	var requests atomic.Int32
	session, root := urlSession(t, served(func(*http.Transport) http.RoundTripper {
		return roundTripper(func(r *http.Request) (*http.Response, error) {
			requests.Add(1)
			return nil, errors.New("unexpected request")
		})
	}))
	args := map[string]any{"track": "SWE", "url": "https://example.test/job?q=profile", "title": "Harbour Planner", "company": "Example Ferries"}
	refuses(t, session, root, "capture_lead", args, mcp.Invalid)
	args["ad_ref"] = strings.Repeat("0", 32)
	got := refuses(t, session, root, "capture_lead", args, mcp.NotFound)
	if !strings.Contains(got.Message, "fetch_ad again") {
		t.Errorf("message = %q", got.Message)
	}
	args["ad_ref"] = "../meta.yml"
	refuses(t, session, root, "capture_lead", args, mcp.NotFound)
	delete(args, "ad_ref")
	args["jd_markdown"], args["jd_completeness"] = "The pasted ad.", "full"
	callTool(t, session, "capture_lead", args)
	if n := requests.Load(); n != 0 {
		t.Errorf("capture_lead made %d requests", n)
	}
}

func TestAdRefOutlastsARestartAndExpires(t *testing.T) {
	t.Parallel()
	const link = "https://jobs.example.test/1"
	web := serveWeb(map[string]webPage{link: postingPage(wholeAd, today(), "")})
	session, root := urlSession(t, web)
	kept := refArgs(t, session, link, nil)
	old := refArgs(t, session, link, nil)
	long := time.Now().Add(-2 * store.FetchedAdLife)
	if err := os.Chtimes(filepath.Join(root, store.FetchedAdsDir, old["ad_ref"].(string)), long, long); err != nil {
		t.Fatal(err)
	}

	restarted := bothTools(t, root, web)
	refuses(t, restarted, root, "capture_lead", old, mcp.NotFound)
	callTool(t, restarted, "capture_lead", kept)

	for range 25 {
		fetchRef(t, restarted, link)
	}
	entries, err := os.ReadDir(filepath.Join(root, store.FetchedAdsDir))
	if err != nil || len(entries) != 21 {
		t.Errorf("%d files (%v), want 20 ads and the .gitignore", len(entries), err)
	}
}

func TestCaptureLeadRefusesAnAdRefItCannotTrust(t *testing.T) {
	t.Parallel()
	const link = "https://example.test/plain"
	session, root := urlSession(t, serveWeb(map[string]webPage{link: htmlPage("<p>" + wholeAd + "</p>")}))
	args := refArgs(t, session, link, map[string]any{"title": "Harbour Planner", "company": "Example Ferries"})
	for key, value := range map[string]string{"jd_completeness": "full", "jd_markdown": "Other text."} {
		both := maps.Clone(args)
		both[key] = value
		refuses(t, session, root, "capture_lead", both, mcp.Invalid)
	}
	delete(args, "title")
	got := refuses(t, session, root, "capture_lead", args, mcp.Invalid)
	if !strings.Contains(got.Message, "title must be text") {
		t.Errorf("message = %q", got.Message)
	}
}

func TestFetchAdSaysPastingStillWorks(t *testing.T) {
	t.Parallel()
	const link = "https://example.test/blocked"
	session, root := urlSession(t, serveWeb(map[string]webPage{link: {status: http.StatusForbidden}}))
	got := refuses(t, session, root, "fetch_ad", map[string]any{"url": link}, mcp.ExternalFailed)
	if !strings.HasPrefix(got.Message, "blocked: ") || !strings.Contains(got.Message, "jd_markdown") {
		t.Errorf("message = %q", got.Message)
	}
}

// A short link to a listing is a listing: its copy is not the whole ad, and its link to
// the employer is followed.
func TestCaptureLeadTreatsAShortLinkToAListingAsOne(t *testing.T) {
	t.Parallel()
	const short, listing = "https://example.test/j/1", "https://www.adzuna.com.au/details/1"
	const employer = "https://boards.greenhouse.io/exampleco/jobs/1"
	for name, tc := range map[string]struct {
		extra, want string
		employer    bool
	}{
		"copy":     {"", `jd_completeness: "summary"`, false},
		"followed": {`<a href="` + employer + `">Apply on company site</a>`, `url: "` + employer + `"`, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			pages := map[string]webPage{listing: postingPage(wholeAd, today(), tc.extra)}
			if tc.employer {
				pages[employer] = postingPage(wholeAd, today(), "")
			}
			session, root := urlSession(t, redirecting(map[string]string{short: listing}, pages))
			out := decode[capturedAd](t, callTool(t, session, "capture_lead", refArgs(t, session, short, nil)))
			meta := recordText(t, root, out.ID)
			if !strings.Contains(meta, tc.want) || tc.employer && !strings.Contains(meta, `aggregator_url: "`+listing+`"`) {
				t.Errorf("meta.yml lacks %q:\n%s", tc.want, meta)
			}
		})
	}
}

// redirecting serves pages, and answers each address of moves with a redirect to its value.
func redirecting(moves map[string]string, pages map[string]webPage) mcp.Option {
	return served(func(*http.Transport) http.RoundTripper {
		return roundTripper(func(r *http.Request) (*http.Response, error) {
			if to, ok := moves[r.URL.String()]; ok {
				return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": {to}},
					Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
			}
			got, ok := pages[r.URL.String()]
			if !ok {
				got = webPage{status: http.StatusNotFound}
			}
			return &http.Response{StatusCode: got.status, Header: http.Header{"Content-Type": {got.ctype}},
				Body: io.NopCloser(strings.NewReader(got.body)), Request: r}, nil
		})
	})
}

// bothTools is the tools `rolecall mcp` serves, fetch_ad among them.
func bothTools(t *testing.T, root string, web mcp.Option) *sdk.ClientSession {
	t.Helper()
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	testenv.AllowGuardrails(t, s)
	return connect(t, append(mcp.Tools(s, defaultDays, web), mcp.SweepTools(s, "", web)...))
}

// urlSession serves every tool on a copy of the fixture Workspace, its fetches from web.
func urlSession(t *testing.T, web mcp.Option) (*sdk.ClientSession, string) {
	t.Helper()
	_, root := workspaceCopy(t)
	return bothTools(t, root, web), root
}

func TestCaptureLeadFromAListingSavesTheEmployersAd(t *testing.T) {
	t.Parallel()
	const listing = "https://www.adzuna.com.au/details/1"
	const employer = "https://boards.greenhouse.io/exampleco/jobs/1"
	session, root := urlSession(t, serveWeb(map[string]webPage{
		listing:  htmlPage(`<p>` + longAd + `</p><a href="` + employer + `">Apply on company site</a>`),
		employer: postingPage(wholeAd, today(), ""),
	}))

	out := decode[capturedAd](t, callTool(t, session, "capture_lead", refArgs(t, session, listing, map[string]any{"url": listing})))

	meta := recordText(t, root, out.ID)
	for _, want := range []string{`url: "` + employer + `"`, `aggregator_url: "` + listing + `"`, `jd_completeness: "full"`} {
		if !strings.Contains(meta, want) {
			t.Errorf("meta.yml lacks %q:\n%s", want, meta)
		}
	}
}

// A redirect changes the url saved, and a Lead saved under the address given still counts.
func TestCaptureLeadFromAnAdRefFindsADuplicateUnderTheAddressGiven(t *testing.T) {
	t.Parallel()
	const short, moved = "https://example.test/j/1", "https://example.test/jobs/harbour-planner"
	session, root := urlSession(t, redirecting(map[string]string{short: moved}, map[string]webPage{moved: postingPage(wholeAd, today(), "")}))
	first := newLead(map[string]any{"title": "Deck Officer", "company": "Example Tugs", "url": short})
	callTool(t, session, "capture_lead", first)

	got := refuses(t, session, root, "capture_lead", refArgs(t, session, short, nil), mcp.Refused)
	if !strings.Contains(got.Message, "likely the same role") {
		t.Errorf("message = %q", got.Message)
	}
}

// A Lead saved under a listing's canonical address is found from its old one, which
// redirects there and on to the employer.
func TestCaptureLeadFindsADuplicateUnderARedirectInBetween(t *testing.T) {
	t.Parallel()
	const old, canonical = "https://www.adzuna.com.au/land/1", "https://www.adzuna.com.au/details/1"
	const employer = "https://jobs.example.test/ad/1"
	link := `<a href="` + employer + `">Apply on company site</a>`
	for name, web := range map[string]mcp.Option{
		"redirected on": redirecting(map[string]string{old: canonical, canonical: employer},
			map[string]webPage{employer: postingPage(wholeAd, today(), "")}),
		"linked on": redirecting(map[string]string{old: canonical},
			map[string]webPage{canonical: htmlPage(`<p>` + longAd + `</p>` + link), employer: postingPage(wholeAd, today(), "")}),
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			session, root := urlSession(t, web)
			callTool(t, session, "capture_lead", newLead(map[string]any{"title": "Deck Officer", "company": "Example Tugs", "url": canonical}))
			got := refuses(t, session, root, "capture_lead", refArgs(t, session, old, nil), mcp.Refused)
			if !strings.Contains(got.Message, "same") {
				t.Errorf("message = %q", got.Message)
			}
		})
	}
}
