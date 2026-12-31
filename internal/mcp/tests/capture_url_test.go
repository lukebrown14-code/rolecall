package mcp_test

// capture_lead from a url alone. Every page is served from memory.

import (
	"fmt"
	"io"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/sweep"
)

type capturedFromURL struct {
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

func TestCaptureLeadReadsAndSavesTheWholeAdFromItsURL(t *testing.T) {
	t.Parallel()
	const link = "https://jobs.example.test/1"
	posted := today()
	session, root := urlSession(t, serveWeb(map[string]webPage{link: postingPage(wholeAd, posted, "")}))

	out := decode[capturedFromURL](t, callTool(t, session, "capture_lead", map[string]any{"track": "SWE", "url": link}))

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

	got := refuses(t, session, root, "capture_lead", map[string]any{"track": "SWE", "url": link}, mcp.Refused)
	if !strings.Contains(got.Message, out.ID) {
		t.Errorf("duplicate message = %q", got.Message)
	}
}

func TestCaptureLeadFromURLKeepsWhatTheClientGives(t *testing.T) {
	t.Parallel()
	const link = "https://jobs.example.test/1"
	session, root := urlSession(t, serveWeb(map[string]webPage{link: postingPage(wholeAd, today(), "")}))

	out := decode[capturedFromURL](t, callTool(t, session, "capture_lead", map[string]any{
		"track": "SWE", "url": link, "title": "Tide Planner", "company": "Example Harbour", "posted": "2000-01-01",
		"closes": "2098-05-05", "ignore_search_rules": true,
	}))

	meta := recordText(t, root, out.ID)
	for _, want := range []string{"Tide Planner", "Example Harbour", "2000-01-01", "2098-05-05"} {
		if !strings.Contains(meta, want) {
			t.Errorf("meta.yml lacks %q:\n%s", want, meta)
		}
	}
	if strings.Contains(meta, "Harbour Planner") || strings.Contains(meta, "2099-01-02") {
		t.Errorf("meta.yml took the page's facts over the client's:\n%s", meta)
	}
}

// The age limit applies to the date read from the page, as to one the client gives.
func TestCaptureLeadFromURLAppliesSearchRules(t *testing.T) {
	t.Parallel()
	const link = "https://jobs.example.test/1"
	old := time.Now().AddDate(-1, 0, 0).Format(time.DateOnly)
	session, root := urlSession(t, serveWeb(map[string]webPage{link: postingPage(wholeAd, old, "")}))

	got := refuses(t, session, root, "capture_lead", map[string]any{"track": "SWE", "url": link}, mcp.Refused)
	if !strings.Contains(got.Message, "Search rule") {
		t.Errorf("message = %q", got.Message)
	}
}

// full is recorded only when the page shows the text is the whole ad.
func TestCaptureLeadFromURLDoesNotCallDoubtfulTextFull(t *testing.T) {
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
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			session, root := urlSession(t, serveWeb(map[string]webPage{tc.url: tc.page}))
			out := decode[capturedFromURL](t, callTool(t, session, "capture_lead", map[string]any{
				"track": "SWE", "url": tc.url, "title": "Harbour Planner", "company": "Example Ferries"}))
			meta := recordText(t, root, out.ID)
			if out.JDCompleteness != tc.want || strings.Contains(meta, `jd_completeness: "full"`) ||
				(tc.want != "" && !strings.Contains(meta, `jd_completeness: "`+tc.want+`"`)) ||
				(tc.want == "" && strings.Contains(meta, "jd_completeness")) {
				t.Errorf("jd_completeness = %q, want %q:\n%s", out.JDCompleteness, tc.want, meta)
			}
		})
	}
}

func TestCaptureLeadSaysWhenThePageCannotBeReadAndTakesPastedText(t *testing.T) {
	t.Parallel()
	session, root := urlSession(t, serveWeb(map[string]webPage{
		"https://example.test/blocked": {status: http.StatusForbidden},
		"https://example.test/sign-in": htmlPage(`<title>Sign in</title><input type="password"><p>` + wholeAd + `</p>`),
	}))
	args := func(url string) map[string]any {
		return map[string]any{"track": "SWE", "url": url, "title": "Harbour Planner", "company": "Example Ferries"}
	}
	for _, tc := range []struct {
		url  string
		code mcp.Code
		kind string
	}{
		{"https://example.test/blocked", mcp.ExternalFailed, "blocked: "},
		{"https://example.test/sign-in", mcp.Refused, "login_wall: "},
		{"https://www.seek.com.au/job/1", mcp.Refused, "login_wall: "},
	} {
		got := refuses(t, session, root, "capture_lead", args(tc.url), tc.code)
		if !strings.HasPrefix(got.Message, tc.kind) || !strings.Contains(got.Message, "paste the ad's text as jd_markdown") {
			t.Errorf("%s: message = %q", tc.url, got.Message)
		}
	}

	pasted := args("https://example.test/blocked")
	pasted["jd_markdown"], pasted["jd_completeness"] = "The pasted ad.", "full"
	callTool(t, session, "capture_lead", pasted)
}

// urlSession serves every tool on a copy of the fixture Workspace, its fetches from web.
func urlSession(t *testing.T, web mcp.Option) (*sdk.ClientSession, string) {
	t.Helper()
	_, root := workspaceCopy(t)
	return listingSession(t, root, web), root
}

func TestCaptureLeadFromAListingSavesTheEmployersAd(t *testing.T) {
	t.Parallel()
	const listing = "https://www.adzuna.com.au/details/1"
	const employer = "https://boards.greenhouse.io/exampleco/jobs/1"
	session, root := urlSession(t, serveWeb(map[string]webPage{
		listing:  htmlPage(`<p>` + longAd + `</p><a href="` + employer + `">Apply on company site</a>`),
		employer: postingPage(wholeAd, today(), ""),
	}))

	out := decode[capturedFromURL](t, callTool(t, session, "capture_lead", map[string]any{"track": "SWE", "url": listing}))

	meta := recordText(t, root, out.ID)
	for _, want := range []string{`url: "` + employer + `"`, `aggregator_url: "` + listing + `"`, `jd_completeness: "full"`} {
		if !strings.Contains(meta, want) {
			t.Errorf("meta.yml lacks %q:\n%s", want, meta)
		}
	}
}

// A redirect changes the url saved, and a Lead saved under the address given still counts.
func TestCaptureLeadFromURLFindsADuplicateUnderTheAddressGiven(t *testing.T) {
	t.Parallel()
	const short, moved = "https://example.test/j/1", "https://example.test/jobs/harbour-planner"
	web := served(func(*http.Transport) http.RoundTripper {
		return roundTripper(func(r *http.Request) (*http.Response, error) {
			if r.URL.String() == short {
				return &http.Response{StatusCode: http.StatusFound, Header: http.Header{"Location": {moved}},
					Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
			}
			return &http.Response{StatusCode: http.StatusOK, Header: http.Header{"Content-Type": {"text/html"}},
				Body: io.NopCloser(strings.NewReader(postingPage(wholeAd, today(), "").body)), Request: r}, nil
		})
	})
	session, root := urlSession(t, web)
	first := newLead(map[string]any{"title": "Deck Officer", "company": "Example Tugs", "url": short})
	callTool(t, session, "capture_lead", first)

	got := refuses(t, session, root, "capture_lead", map[string]any{"track": "SWE", "url": short}, mcp.Refused)
	if !strings.Contains(got.Message, "likely the same role") {
		t.Errorf("message = %q", got.Message)
	}
}

func TestCaptureLeadFromURLNeedsWhatThePageDoesNotSay(t *testing.T) {
	t.Parallel()
	session, root := urlSession(t, serveWeb(map[string]webPage{"https://example.test/plain": htmlPage("<p>" + wholeAd + "</p>")}))

	got := refuses(t, session, root, "capture_lead", map[string]any{"track": "SWE", "url": "https://example.test/plain"}, mcp.Invalid)
	if !strings.Contains(got.Message, "title must be text") {
		t.Errorf("message = %q", got.Message)
	}
	refuses(t, session, root, "capture_lead", map[string]any{"track": "SWE", "url": "https://example.test/plain", "jd_completeness": "full"}, mcp.Invalid)
}
