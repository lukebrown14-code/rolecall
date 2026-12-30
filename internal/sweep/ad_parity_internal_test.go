package sweep

// FetchAd against what the Plugin's new-job.py --fetch-only returned for the same recorded
// pages. fixtures/fetchad/expected.json was written by that script before it was deleted.

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

const adFixtures = "../../fixtures/fetchad"

type recordedReply struct {
	Status   int
	Type     string
	Body     string
	Charset  string
	Location string
	Error    string
}

type adCases struct {
	Fetch     []struct{ Name, URL string }
	Responses map[string]recordedReply
	Pages     []struct {
		Name, HTML string
		ATS        bool
	}
	Facts []struct{ Role, Text string }
}

// expectedAd is a result of new-job.py --fetch-only, less what was empty.
type expectedAd struct {
	Error   string
	JD      string
	Signals [][]string
	Meta    map[string]string
}

type expectations struct {
	Fetch map[string]expectedAd
	Pages map[string]struct {
		Text string
		Meta map[string]string
	}
	Facts []map[string]string
}

func readFixture[T any](t *testing.T, name string) T {
	t.Helper()
	var out T
	data, err := os.ReadFile(filepath.Join(adFixtures, name))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// readDifferently is where FetchAd and the script part, on purpose: the text FetchAd gives
// for a recorded page, by the text the script gave. Each swaps a part of expected.json.
var readDifferently = map[string]struct{ script, here string }{
	// Python 3.14's parser takes what is inside <textarea> and <iframe> as text, so its
	// tags showed in the ad. They are read as tags here, as older Pythons read them.
	"entities-and-breaks": {"typed <b>text</b> <p>framed</p>", "typed text\nframed"},
	// The script never closed its parser, which then dropped a last run of text ending in an
	// unfinished "&" or "<".
	"ends-mid-entity": {"Perks", "Perks Food & drink &"},
	// Python splits the text at a "<" that opens no tag, and joins the parts with a space.
	"stray-brackets": {"c < = d, e < 3 f", "c <= d, e <3 f"},
}

// readText is what FetchAd should give where the script gave text.
func readText(name, text string) string {
	if d, ok := readDifferently[name]; ok {
		return strings.Replace(text, d.script, d.here, 1)
	}
	return text
}

type roundTrip func(*http.Request) (*http.Response, error)

func (f roundTrip) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

type timedOut struct{}

func (timedOut) Error() string   { return "i/o timeout" }
func (timedOut) Timeout() bool   { return true }
func (timedOut) Temporary() bool { return true }

var _ net.Error = timedOut{}

// serveAds answers every fetch from the recorded replies; an address with none is a test
// failure, so nothing reaches the network.
func serveAds(t *testing.T, replies map[string]recordedReply) Fetcher {
	t.Helper()
	return Fetcher{Wrap: func(*http.Transport) http.RoundTripper {
		return roundTrip(func(r *http.Request) (*http.Response, error) {
			reply, ok := replies[r.URL.String()]
			if !ok {
				t.Errorf("fetched %s, which is not recorded", r.URL)
				return nil, errors.New("not recorded")
			}
			switch reply.Error {
			case "timeout":
				return nil, timedOut{}
			case "unreachable":
				return nil, errors.New("connection refused")
			}
			header := http.Header{}
			if reply.Type != "" {
				header.Set("Content-Type", reply.Type)
			}
			if reply.Location != "" {
				header.Set("Location", reply.Location)
			}
			body := reply.Body
			if reply.Charset == "latin-1" {
				var raw []byte
				for _, r := range body {
					raw = append(raw, byte(r))
				}
				body = string(raw)
			}
			return &http.Response{StatusCode: reply.Status, Header: header, Request: r,
				Body: io.NopCloser(strings.NewReader(body))}, nil
		})
	}}
}

// listingHosts makes example.test hosts an aggregator and an ATS, as the parity run did.
func listingHosts(t *testing.T) {
	t.Helper()
	aggregators, ats := Aggregators, ATSHosts
	Aggregators = append(slices.Clone(aggregators), "listing.example.test")
	ATSHosts = append(slices.Clone(ats), "ats.example.test")
	t.Cleanup(func() { Aggregators, ATSHosts = aggregators, ats })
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

func parityStore(t *testing.T) *store.Store {
	t.Helper()
	settings, err := os.ReadFile(filepath.Join(adFixtures, "workspace.json"))
	if err != nil {
		t.Fatal(err)
	}
	return adStore(t, string(settings))
}

// set drops the empty values, as expected.json does.
func set(values map[string]string) map[string]string {
	maps.DeleteFunc(values, func(_, v string) bool { return v == "" })
	return values
}

func TestFetchAdReadsWhatNewJobRead(t *testing.T) {
	cases, want := readFixture[adCases](t, "cases.json"), readFixture[expectations](t, "expected.json")
	web := serveAds(t, cases.Responses)
	listingHosts(t)
	s := parityStore(t)
	if len(cases.Fetch) != len(want.Fetch) {
		t.Fatalf("%d cases, %d expected results", len(cases.Fetch), len(want.Fetch))
	}
	for _, c := range cases.Fetch {
		t.Run(c.Name, func(t *testing.T) {
			expected, ok := want.Fetch[c.Name]
			if !ok {
				t.Fatal("no expected result")
			}
			ad, err := web.FetchAd(context.Background(), s, c.URL)
			if expected.Error != "" {
				var failed *FetchError
				if !errors.As(err, &failed) || failed.Kind != expected.Error {
					t.Fatalf("err = %v, want kind %q", err, expected.Error)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if want := readText(c.Name, expected.JD); ad.Text != want {
				t.Errorf("text:\n%q\nwant:\n%q", ad.Text, want)
			}
			var signals [][]string
			for _, signal := range ad.Signals {
				kind := signal.Kind
				if kind == SignalFavourable {
					kind = "in your favour"
				}
				signals = append(signals, []string{signal.Label, kind})
			}
			if !slices.EqualFunc(signals, expected.Signals, slices.Equal) {
				t.Errorf("signals = %v, want %v", signals, expected.Signals)
			}
			meta := expected.Meta
			// The script gave the address only when it followed a listing; FetchAd always
			// gives the one it read. It marked "blurb" only on saving.
			wantURL, completeness := meta["url"], meta["completeness"]
			if wantURL == "" {
				wantURL = c.URL
				if reply := cases.Responses[c.URL]; reply.Location != "" {
					wantURL = reply.Location
				}
			}
			if completeness == "" && utf8.RuneCountInString(expected.JD) < 600 {
				completeness = store.JDBlurb
			}
			got := set(map[string]string{"role": ad.Title, "company": ad.Company, "salary": ad.Pay,
				"closes": ad.Closes, "posted": ad.Posted, "type": ad.Employment, "seniority": ad.Seniority,
				"completeness": ad.Completeness, "url": ad.URL, "aggregator_url": ad.ListingURL,
				"original_unreachable": ad.Unreadable})
			meta = maps.Clone(meta)
			if meta == nil {
				meta = map[string]string{}
			}
			meta["url"], meta["completeness"] = wantURL, completeness
			if !maps.Equal(got, set(meta)) {
				t.Errorf("facts = %v\nwant    %v", got, meta)
			}
		})
	}
}

func TestPagesAndFactsReadAsNewJobRead(t *testing.T) {
	cases, want := readFixture[adCases](t, "cases.json"), readFixture[expectations](t, "expected.json")
	for _, c := range cases.Pages {
		t.Run(c.Name, func(t *testing.T) {
			text, f := readAdPage(c.HTML, c.ATS)
			facts := map[string]string{"role": f.role, "company": f.company, "description": f.description,
				"salary": f.salary, "closes": f.closes, "posted": f.posted, "type": f.employment}
			expected := want.Pages[c.Name]
			if want := readText(c.Name, expected.Text); text != want {
				t.Errorf("text = %q, want %q", text, want)
			}
			if !maps.Equal(set(facts), set(maps.Clone(expected.Meta))) {
				t.Errorf("facts = %v, want %v", facts, expected.Meta)
			}
		})
	}
	if len(cases.Facts) != len(want.Facts) {
		t.Fatalf("%d fact cases, %d expected results", len(cases.Facts), len(want.Facts))
	}
	for i, c := range cases.Facts {
		t.Run(c.Text, func(t *testing.T) {
			got := set(map[string]string{"salary": statedPay(c.Text), "closes": closingDate(c.Text),
				"type": statedType(c.Text), "seniority": seniority(c.Role, c.Text)})
			if !maps.Equal(got, want.Facts[i]) {
				t.Errorf("facts of %q (role %q) = %v, want %v", c.Text, c.Role, got, want.Facts[i])
			}
		})
	}
}
