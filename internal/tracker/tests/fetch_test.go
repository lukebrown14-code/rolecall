package tracker_test

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/sweep"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

type replies func(*http.Request) (*http.Response, error)

func (f replies) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func emptyStore(t *testing.T, workspaceJSON string) *store.Store {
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

// recorded answers every fetch of the Fetcher it returns with one reply.
func recorded(status int, ctype, body string, failure error) sweep.Fetcher {
	return sweep.Fetcher{Wrap: func(*http.Transport) http.RoundTripper {
		return replies(func(r *http.Request) (*http.Response, error) {
			if failure != nil {
				return nil, failure
			}
			return &http.Response{StatusCode: status, Request: r, Header: http.Header{"Content-Type": {ctype}},
				Body: io.NopCloser(strings.NewReader(body))}, nil
		})
	}}
}

// password stands for the one in a link, which no message may show.
const password = "hunter2"

// The words the Add form shows for each way a fetch fails.
func TestFetchAdShowsAMessageForEachFailure(t *testing.T) {
	t.Parallel()
	const link = "https://example.test/a"
	for _, tc := range []struct {
		name, link, ctype, body string
		status                  int
		failure                 error
		want                    string
	}{
		{name: "login wall", link: "https://www.seek.com.au/job/000", want: "needs a login"},
		{name: "refused", link: link, status: 403, want: "The site refused the request"},
		{name: "rate limited", link: link, status: 429, want: "The site refused the request"},
		{name: "gone", link: link, status: 404, want: "That page was not found"},
		{name: "server error", link: link, status: 500, want: "Could not reach the site"},
		{name: "no answer", link: link, failure: errors.New("connection refused"), want: "Could not reach the site"},
		{name: "slow", link: link, failure: context.DeadlineExceeded, want: "took too long to answer"},
		{name: "not a web address", link: "example.com/job", want: "not a web address"},
		{name: "a file", link: link, status: 200, ctype: "application/pdf", want: "a file, not a web page"},
		{name: "thin page", link: link, status: 200, ctype: "text/html", body: "<p>Loading</p>", want: "built in the browser"},
		{name: "a password", link: "https://someone:" + password + "@example.test/a", want: "holds a user name or password"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			web := recorded(tc.status, tc.ctype, tc.body, tc.failure)
			got := tracker.FetchAd(t.Context(), web, emptyStore(t, ""), tc.link)
			if !strings.Contains(got.Failed, tc.want) || got.URL != tc.link || got.JD != "" {
				t.Fatalf("got %+v, want Failed containing %q", got, tc.want)
			}
			if strings.Contains(got.Failed, password) {
				t.Fatalf("Failed shows the password: %q", got.Failed)
			}
		})
	}
}

// The real transport refuses this machine, so a server on it is never read.
func TestFetchAdRefusesALocalServer(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("the local server was reached")
	}))
	defer server.Close()
	got := tracker.FetchAd(t.Context(), sweep.Fetcher{}, emptyStore(t, ""), server.URL)
	if !strings.Contains(got.Failed, "on this machine or a local network") {
		t.Fatalf("got %+v", got)
	}
}

func TestFetchAdFillsTheForm(t *testing.T) {
	t.Parallel()
	ad := strings.Repeat("Plan the fictional sailings. ", 20) + "Closing date: 2030-01-02. Australian citizens only."
	web := recorded(200, "text/html", `<title>Harbour Planner at Example Ferries</title><p>`+ad+`</p>`, nil)
	got := tracker.FetchAd(t.Context(), web, emptyStore(t, ""), "https://example.test/a")
	// The page's title is part of its text, and a close date the text states fills Closes.
	want := tracker.FetchResult{URL: "https://example.test/a", JD: "Harbour Planner at Example Ferries\n" + ad,
		Signals: []string{"requires Australian citizenship"},
		Meta:    tracker.FetchMeta{Role: "Harbour Planner", Company: "Example Ferries", Closes: "2030-01-02"}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got  %+v\nwant %+v", got, want)
	}
}

// A blocker list rolecall cannot read stops the fetch before anything is sent.
func TestFetchAdSaysWhenTheBlockersCannotBeRead(t *testing.T) {
	t.Parallel()
	web := recorded(0, "", "", errors.New("fetched"))
	got := tracker.FetchAd(t.Context(), web, emptyStore(t, `{"blockers": [["(", "broken"]]}`), "https://example.test/a")
	if !strings.Contains(got.Failed, "rolecall.sqlite") || !strings.Contains(got.Failed, "blockers") {
		t.Fatalf("Failed = %q", got.Failed)
	}
}
