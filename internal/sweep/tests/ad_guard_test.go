package sweep_test

// What FetchAd refuses, and how much of a hostile page it reads. Nothing here reaches the
// network: pages are served from memory, or refused by the real guard before it connects.

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/sweep"
)

var prose = strings.Repeat("Plan the fictional sailings. ", 30)

// answer is one response served from memory.
func answer(r *http.Request, status int, header http.Header, body string) *http.Response {
	return &http.Response{StatusCode: status, Header: header, Request: r, Body: io.NopCloser(strings.NewReader(body))}
}

// localServer fails the test if anything reaches it.
func localServer(t *testing.T) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("the local server was reached: %s", r.URL)
	}))
	t.Cleanup(server.Close)
	return server.URL
}

// firstFromMemory serves one address from memory and passes every other to the real guard.
func firstFromMemory(address string, status int, header http.Header, body string) sweep.Fetcher {
	return sweep.Fetcher{Wrap: func(guarded *http.Transport) http.RoundTripper {
		return roundTrip(func(r *http.Request) (*http.Response, error) {
			if r.URL.String() == address {
				return answer(r, status, header, body), nil
			}
			return guarded.RoundTrip(r)
		})
	}}
}

func TestFetchAdGuardsARedirectToThisMachine(t *testing.T) {
	const link = "https://example.test/moved"
	web := firstFromMemory(link, http.StatusFound, http.Header{"Location": {localServer(t) + "/admin"}}, "")
	_, err := web.FetchAd(t.Context(), adStore(t, ""), link)
	if failed := fetchErrorOf(t, err); failed.Kind != "local_address" {
		t.Errorf("err = %v (%s), want local_address", err, failed.Kind)
	}
}

func TestFetchAdGuardsALinkTakenFromAPage(t *testing.T) {
	listingHosts(t)
	const link = "https://listing.example.test/1"
	original := localServer(t) + "/careers/job/1"
	web := firstFromMemory(link, http.StatusOK, http.Header{"Content-Type": {"text/html"}},
		"<p>"+prose+`</p><a href="`+original+`">Apply on company site</a>`)
	ad, err := web.FetchAd(t.Context(), adStore(t, ""), link)
	if err != nil {
		t.Fatal(err)
	}
	if ad.URL != link || ad.Completeness != "summary" || ad.Unreadable != original {
		t.Errorf("ad = url %q completeness %q unreadable %q", ad.URL, ad.Completeness, ad.Unreadable)
	}
}

func TestFetchAdRefusesRedirectsItShouldNotFollow(t *testing.T) {
	t.Parallel()
	for name, location := range map[string]string{
		"to a password": "https://user:" + "hidden" + "@example.test/next",
		"to a file":     "file:///etc/hostname",
		"to itself":     "https://example.test/start?token=hidden",
	} {
		t.Run(name, func(t *testing.T) {
			hops := 0
			web := sweep.Fetcher{Wrap: func(*http.Transport) http.RoundTripper {
				return roundTrip(func(r *http.Request) (*http.Response, error) {
					hops++
					return answer(r, http.StatusFound, http.Header{"Location": {location}}, ""), nil
				})
			}}
			_, err := web.FetchAd(t.Context(), adStore(t, ""), "https://example.test/start?token=hidden")
			if err == nil || strings.Contains(err.Error(), "hidden") {
				t.Errorf("err = %v, want a refusal that shows no password or query", err)
			}
			if hops > 10 {
				t.Errorf("made %d requests", hops)
			}
		})
	}
}

func TestFetchAdSendsNoRefererOn(t *testing.T) {
	t.Parallel()
	web := sweep.Fetcher{Wrap: func(*http.Transport) http.RoundTripper {
		return roundTrip(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/start" {
				return answer(r, http.StatusFound, http.Header{"Location": {"https://ads.example.test/1"}}, ""), nil
			}
			if referer := r.Header.Get("Referer"); referer != "" {
				t.Errorf("sent the Referer %q", referer)
			}
			return answer(r, http.StatusOK, http.Header{"Content-Type": {"text/html"}}, "<p>"+prose+"</p>"), nil
		})
	}}
	ad, err := web.FetchAd(t.Context(), adStore(t, ""), "https://example.test/start?token=hidden")
	if err != nil || ad.URL != "https://ads.example.test/1" {
		t.Errorf("url = %q, %v", ad.URL, err)
	}
}

// fetchPageOf is FetchAd of a page served from memory.
func fetchPageOf(t *testing.T, header http.Header, body string) (sweep.Ad, error) {
	t.Helper()
	web := sweep.Fetcher{Wrap: func(*http.Transport) http.RoundTripper {
		return roundTrip(func(r *http.Request) (*http.Response, error) {
			return answer(r, http.StatusOK, header, body), nil
		})
	}}
	return web.FetchAd(context.Background(), adStore(t, ""), "https://example.test/a")
}

func TestFetchAdRefusesACompressedReply(t *testing.T) {
	t.Parallel()
	_, err := fetchPageOf(t, http.Header{"Content-Type": {"text/html"}, "Content-Encoding": {"gzip"}}, "<p>"+prose+"</p>")
	if failed := fetchErrorOf(t, err); failed.Kind != "non_html" {
		t.Errorf("kind = %q, want non_html", failed.Kind)
	}
}

func TestFetchAdReadsNoMoreThanTheBodyCap(t *testing.T) {
	t.Parallel()
	ad, err := fetchPageOf(t, http.Header{"Content-Type": {"text/html"}},
		"<p>"+strings.Repeat("Sail. ", sweep.MaxBytes/6+1)+"</p><p>PAST-THE-CAP</p>")
	if err != nil {
		t.Fatal(err)
	}
	if utf8.RuneCountInString(ad.Text) > sweep.MaxBytes || strings.Contains(ad.Text, "PAST-THE-CAP") {
		t.Errorf("read %d characters", len(ad.Text))
	}
}

// Nothing in the reader recurses over a page's tags, and its JSON is read to a set depth.
func TestFetchAdReadsDeeplyNestedAndHugePages(t *testing.T) {
	t.Parallel()
	const n = 100_000
	posting := func(description string) string {
		return `<script type="application/ld+json">` + description + `</script>`
	}
	nested := func(depth int, inner string) string {
		return strings.Repeat(`{"a":`, depth) + inner + strings.Repeat("}", depth)
	}
	deep := `{"@type":"JobPosting","title":"Too Deep","hiringOrganization":"Example Ferries"}`
	for name, tc := range map[string]struct{ page, title string }{
		"nested tags":     {strings.Repeat("<div>", n) + prose + strings.Repeat("</div>", n), ""},
		"unclosed tags":   {strings.Repeat("<a href=x><b><svg>", n/10) + "</svg>", ""},
		"nested JSON-LD":  {posting(nested(900, deep)) + prose, "Too Deep"},
		"too deep":        {posting(nested(1100, deep)) + prose, ""},
		"far too deep":    {posting(strings.Repeat("[", 9*n)+strings.Repeat("]", 9*n)) + prose, ""},
		"deep next data":  {`<script id="__NEXT_DATA__">` + nested(n, `"x"`) + `</script>` + prose, ""},
		"huge JSON-LD":    {posting(`[`+strings.Repeat(`{"@type":"Thing","n":1},`, n/2)+deep+`]`) + prose, "Too Deep"},
		"many scripts":    {strings.Repeat(posting(`{}`), n/5) + prose, ""},
		"many metas":      {strings.Repeat(`<meta property="x">`, n/2) + prose, ""},
		"unfinished tags": {prose + strings.Repeat("<meta <title <script ", n/10), ""},
		"many figures":    {prose + "<p>" + strings.Repeat("$1 - $2 1 years closes ", n/20) + "</p>", ""},
		"digits":          {prose + "<p>closing 1-" + strings.Repeat("1", 9*n) + " $" + strings.Repeat("1,", 4*n) + "</p>", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			ad, err := fetchPageOf(t, http.Header{"Content-Type": {"text/html"}}, tc.page)
			var failed *sweep.FetchError
			if err != nil && (!errors.As(err, &failed) || failed.Kind != "thin_page") {
				t.Fatal(err)
			}
			if tc.title != "" && ad.Title != tc.title {
				t.Errorf("title = %q, want %q", ad.Title, tc.title)
			}
			if tc.title == "" && ad.Title == "Too Deep" {
				t.Error("read JSON past the depth limit")
			}
		})
	}
}

// Lowercasing can change a letter's length, so a link's place is never found that way.
func TestOriginalLinkOnAPageOfNonASCIILetters(t *testing.T) {
	t.Parallel()
	const want = "https://boards.greenhouse.io/exampleco/jobs/1"
	html := strings.Repeat("İȺẞ", 500) + `<A HREF="` + want + `">Apply on company site</A>`
	if got := sweep.OriginalLink(html, "https://www.adzuna.com/1"); got != want {
		t.Errorf("OriginalLink = %q, want %q", got, want)
	}
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

// listingHosts makes example.test hosts an aggregator and an ATS, as the parity run did.
func listingHosts(t *testing.T) {
	t.Helper()
	aggregators, ats := sweep.Aggregators, sweep.ATSHosts
	sweep.Aggregators = append(slices.Clone(aggregators), "listing.example.test")
	sweep.ATSHosts = append(slices.Clone(ats), "ats.example.test")
	t.Cleanup(func() { sweep.Aggregators, sweep.ATSHosts = aggregators, ats })
}

func adStore(t *testing.T, workspaceJSON string) *store.Store {
	t.Helper()
	root := t.TempDir()
	// An empty folder has nothing to import, so it always gets a workspace.json.
	if workspaceJSON == "" {
		workspaceJSON = "{}"
	}
	if err := os.WriteFile(filepath.Join(root, "workspace.json"), []byte(workspaceJSON), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}
