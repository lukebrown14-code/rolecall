package sweep_test

import (
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/sweep"
)

// A listing that links to the employer's own ad.
const aggBase = "https://au.jora.com/job/abc"

func page(anchors ...string) string {
	return "<html><body>" + strings.Join(anchors, "") + "</body></html>"
}

func TestOriginalLinkPicksAnApplyLinkToTheEmployer(t *testing.T) {
	t.Parallel()
	html := page(`<a href="/about">About</a>`,
		`<a href="https://careers.acme.test/jobs/42">Apply on company site</a>`)
	if got := sweep.OriginalLink(html, aggBase); got != "https://careers.acme.test/jobs/42" {
		t.Fatalf("got %q", got)
	}
}

func TestOriginalLinkPrefersAnATSLinkOverAPlainTextMatch(t *testing.T) {
	t.Parallel()
	html := page(`<a href="https://acme.test/careers">Company page</a>`,
		`<a href="https://boards.greenhouse.io/acme/jobs/7">Job</a>`)
	if got := sweep.OriginalLink(html, aggBase); got != "https://boards.greenhouse.io/acme/jobs/7" {
		t.Fatalf("got %q", got)
	}
}

func TestOriginalLinkUnwrapsTheAggregatorsOwnRedirect(t *testing.T) {
	t.Parallel()
	html := page(`<a href="/jobapply?url=https%3A%2F%2Fjobs.lever.co%2Facme%2F9">Apply now</a>`)
	if got := sweep.OriginalLink(html, aggBase); got != "https://jobs.lever.co/acme/9" {
		t.Fatalf("got %q", got)
	}
}

func TestOriginalLinkResolvesARelativeLinkOnlyAgainstThePage(t *testing.T) {
	t.Parallel()
	html := page(`<a href="/apply/3">Apply</a>`)
	if got := sweep.OriginalLink(html, aggBase); got != "" {
		t.Fatalf("got %q, want the same host: not the employer's", got)
	}
}

func TestOriginalLinkIgnoresLinksThatAreNotTheEmployersAd(t *testing.T) {
	t.Parallel()
	for _, href := range []string{
		"https://www.facebook.com/sharer?u=x",
		"https://twitter.com/intent/tweet",
		"https://play.google.com/store/apps/x",
		"mailto:jobs",
		"javascript:void(0)",
		"https://au.jora.com/other",
		"https://www.adzuna.com/job/1",
	} {
		if got := sweep.OriginalLink(page(`<a href="`+href+`">Apply</a>`), aggBase); got != "" {
			t.Errorf("href %q: got %q, want none", href, got)
		}
	}
}

func TestOriginalLinkNeverInventsALink(t *testing.T) {
	t.Parallel()
	if got := sweep.OriginalLink(page("<p>No links, just text</p>"), aggBase); got != "" {
		t.Fatalf("got %q", got)
	}
	if got := sweep.OriginalLink("", aggBase); got != "" {
		t.Fatalf("got %q", got)
	}
}

func TestIsAggregatorMatchesSubdomainsOnly(t *testing.T) {
	t.Parallel()
	if !sweep.IsAggregator("https://au.jora.com/x") {
		t.Fatal("au.jora.com should be an aggregator")
	}
	if sweep.IsAggregator("https://notjora.com/x") {
		t.Fatal("notjora.com is not jora.com")
	}
	if sweep.IsAggregator("https://acme.test/jora.com") {
		t.Fatal("a path is not a host")
	}
}

func TestIsATS(t *testing.T) {
	t.Parallel()
	for host, want := range map[string]bool{
		"https://boards.greenhouse.io/acme/jobs/7": true,
		"https://jobs.lever.co/acme/9":             true,
		"https://acme.test/careers":                false,
	} {
		if got := sweep.IsATS(host); got != want {
			t.Errorf("IsATS(%q) = %v, want %v", host, got, want)
		}
	}
}

func TestHostOf(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"https://www.Example.com/path":         "example.com",
		"https://user@www.example.com:8080/x":  "example.com",
		"https://au.jora.com/job/1":            "au.jora.com",
		"https://acme.test/jora.com":           "acme.test",
		"nonurl":                               "",
		"https://acme.test/jobdetail/1?x=1#y2": "acme.test",
	}
	for in, want := range cases {
		if got := sweep.HostOf(in); got != want {
			t.Errorf("HostOf(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestOriginalLinkHonoursAReplacedAggregatorSet: "localhost" plays the aggregator.
func TestOriginalLinkHonoursAReplacedAggregatorSet(t *testing.T) {
	saved := sweep.Aggregators
	sweep.Aggregators = []string{"localhost"}
	t.Cleanup(func() { sweep.Aggregators = saved })

	base := "http://localhost:8080/job/1"
	html := page(`<a href="http://127.0.0.1:8080/ad">Apply on company site</a>`)
	if got := sweep.OriginalLink(html, base); got != "http://127.0.0.1:8080/ad" {
		t.Fatalf("got %q", got)
	}
}
