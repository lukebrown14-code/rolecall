package store_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// The Go store and the Plugin key every ad URL alike and agree which are search pages:
// plugin/tests/test_conformance.py asserts the same file.
func TestAdURLsMatchTheSharedConformanceFixture(t *testing.T) {
	b, err := os.ReadFile(filepath.Join("..", "..", "..", "fixtures", "conformance.json"))
	if err != nil {
		t.Fatal(err)
	}
	var c struct {
		URLs []struct {
			URL, Key string
			Search   bool
		}
	}
	if err := json.Unmarshal(b, &c); err != nil {
		t.Fatal(err)
	}
	if len(c.URLs) == 0 {
		t.Fatal("no URL vectors")
	}
	for _, v := range c.URLs {
		if got := store.URLKey(v.URL); got != v.Key {
			t.Errorf("URLKey(%q) = %q, want %q", v.URL, got, v.Key)
		}
		if got := store.IsSearchURL(v.URL); got != v.Search {
			t.Errorf("IsSearchURL(%q) = %v, want %v", v.URL, got, v.Search)
		}
	}
}

// The Add form's duplicate question covers the same ad URL under another title, but never
// a search page that many roles share.
func TestLikelyDuplicatesMatchesTheAdURL(t *testing.T) {
	s := fixtureProfileStore(t)
	writeLead(t, s, "one-ad", "schema: 1\ntitle: Engineer\ncompany: Acme\ntrack: SWE\n"+
		"url: https://jobs.example.test/ad/9\nstatus_log: []\n")
	writeLead(t, s, "a-search", "schema: 1\ntitle: Analyst\ncompany: Beta\ntrack: SWE\n"+
		"url: https://jobs.example.test/search?q=dev\nstatus_log: []\n")
	for adURL, want := range map[string]int{
		"http://www.jobs.example.test/ad/9/?utm_source=x": 1,
		"https://jobs.example.test/search?q=dev":          0,
		"":                                                0,
	} {
		got, err := s.LikelyDuplicates("Other Co", "", "Different Title", "", adURL)
		if err != nil || len(got) != want {
			t.Errorf("%q: %d matches (%v), want %d", adURL, len(got), err, want)
		}
	}
}

func TestWebURLAcceptsOnlyHTTPAndHTTPSLinks(t *testing.T) {
	for _, raw := range []string{"https://boards.example.test/acme/backend", "  http://example.test/a?b=1&c=2 \n", "HTTPS://example.test/a"} {
		if store.WebURL(raw) == nil {
			t.Errorf("WebURL refused %q", raw)
		}
	}
	for name, links := range map[string][]string{
		"file":       {"file:///etc/passwd", "file://example.test/share"},
		"javascript": {"javascript:alert(1)", "javascript://example.test/%0aalert(1)", "JavaScript:alert(1)"},
		"another":    {"data:text/html,x", "mailto:alex@example.test", "ftp://example.test/a"},
		"no scheme":  {"", "boards.example.test/acme", "//example.test/a", "/etc/passwd"},
		"no host":    {"http://", "https:///acme/backend", "https:example.test", "https://alex@"},
		"not a URL":  {"http://exa mple.test", "http://[::1"},
	} {
		for _, raw := range links {
			if got := store.WebURL(raw); got != nil {
				t.Errorf("%s: WebURL(%q) = %q, want it refused", name, raw, got)
			}
		}
	}
}
