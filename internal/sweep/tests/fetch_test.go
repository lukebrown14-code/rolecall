package sweep_test

import (
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/sweep"
)

// These cases are those of plugin/tests/test_httpfetch.py, driven against an httptest server
// instead of Python's http.server. A server listens on 127.0.0.1, which Fetch refuses, so
// each test opens exactly its own (openTestServer); guard_test.go proves the refusal.

func fetchErrorOf(t *testing.T, err error) *sweep.FetchError {
	t.Helper()
	var fe *sweep.FetchError
	if !errors.As(err, &fe) {
		t.Fatalf("err = %v, want a *sweep.FetchError", err)
	}
	return fe
}

func TestFetchReadsAnHTTPPage(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, "<h1>Data Engineer</h1>")
	}))
	defer server.Close()
	web := openTestServer(server)
	got, err := web.Fetch(t.Context(), server.URL+"/ok", sweep.FetchOptions{})
	if err != nil || got != "<h1>Data Engineer</h1>" {
		t.Fatalf("got %q, err = %v", got, err)
	}
}

func TestFetchCapsTheBody(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, strings.Repeat("x", 5000))
	}))
	defer server.Close()
	web := openTestServer(server)
	got, err := web.Fetch(t.Context(), server.URL+"/big", sweep.FetchOptions{MaxBytes: 1000})
	if err != nil || len(got) != 1000 {
		t.Fatalf("len = %d, err = %v", len(got), err)
	}
}

func TestFetchRefusesABodyOverTheLimit(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, strings.Repeat("x", 5000))
	}))
	defer server.Close()
	web := openTestServer(server)
	_, err := web.Fetch(t.Context(), server.URL+"/big", sweep.FetchOptions{MaxBytes: 1000, RefuseOverLimit: true})
	fe := fetchErrorOf(t, err)
	if fe.Kind != "too_large" || !strings.Contains(fe.Message, "1 KB") || !strings.Contains(fe.Message, "larger") {
		t.Fatalf("fetch error = %+v", fe)
	}
}

func TestFetchReportsHTTPStatusAndBody(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, "no such job")
	}))
	defer server.Close()
	web := openTestServer(server)
	_, err := web.Fetch(t.Context(), server.URL+"/gone", sweep.FetchOptions{})
	fe := fetchErrorOf(t, err)
	if fe.Status != http.StatusNotFound || !strings.Contains(fe.Body, "no such job") {
		t.Fatalf("fetch error = %+v", fe)
	}
	if fe.Kind != "not_found" {
		t.Fatalf("kind = %q", fe.Kind)
	}
}

func TestFetchBlockedKinds(t *testing.T) {
	t.Parallel()
	cases := []struct {
		status int
		kind   string
	}{
		{http.StatusNotFound, "not_found"},
		{http.StatusGone, "not_found"},
		{http.StatusForbidden, "blocked"},
		{http.StatusTooManyRequests, "blocked"},
		{http.StatusUnauthorized, "blocked"},
		{999, "blocked"},
		{http.StatusInternalServerError, "unreachable"},
	}
	for _, c := range cases {
		if got := sweep.KindFor(c.status); got != c.kind {
			t.Errorf("KindFor(%d) = %q, want %q", c.status, got, c.kind)
		}
	}
}

func TestFetchRejectsNonWebURLsBeforeReading(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{"example.com", "file:///etc/hostname", "ftp://x.test/a", ""} {
		_, err := guarded.Fetch(t.Context(), raw, sweep.FetchOptions{Timeout: time.Second})
		fe := fetchErrorOf(t, err)
		if fe.Kind != "bad_url" || fe.Status != 0 || strings.Contains(fe.Message, "\n") {
			t.Errorf("%q: fetch error = %+v", raw, fe)
		}
	}
}

func TestCheckURLAcceptsWebAddresses(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{"http://x.test/a", "https://x.test", "HTTPS://X.test/a"} {
		if err := sweep.CheckURL(raw); err != nil {
			t.Errorf("CheckURL(%q) = %v", raw, err)
		}
	}
}

func TestFetchFallsBackToUTF8ForAnUnknownCharset(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=x-bogus")
		fmt.Fprint(w, "<h1>Café data role</h1>")
	}))
	defer server.Close()
	web := openTestServer(server)
	got, err := web.Fetch(t.Context(), server.URL, sweep.FetchOptions{})
	if err != nil || got != "<h1>Café data role</h1>" {
		t.Fatalf("got %q, err = %v", got, err)
	}
}

func TestFetchHonoursLatin1(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=latin-1")
		_, _ = w.Write([]byte("Caf\xe9"))
	}))
	defer server.Close()
	web := openTestServer(server)
	got, err := web.Fetch(t.Context(), server.URL, sweep.FetchOptions{})
	if err != nil || got != "Café" {
		t.Fatalf("got %q, err = %v", got, err)
	}
}

func TestFetchHonoursWindows1252(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=windows-1252")
		_, _ = w.Write([]byte("it\x92s"))
	}))
	defer server.Close()
	web := openTestServer(server)
	got, err := web.Fetch(t.Context(), server.URL, sweep.FetchOptions{})
	if err != nil || got != "it’s" {
		t.Fatalf("got %q, err = %v", got, err)
	}
}

func TestFetchReplacesEachBadUTF8Byte(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte("a\xff\xfeb"))
	}))
	defer server.Close()
	web := openTestServer(server)
	got, err := web.Fetch(t.Context(), server.URL, sweep.FetchOptions{})
	if err != nil || got != "a\uFFFD\uFFFDb" {
		t.Fatalf("got %q, err = %v", got, err)
	}
}

func TestFetchTimeout(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer server.Close()
	web := openTestServer(server)
	_, err := web.Fetch(t.Context(), server.URL+"/slow", sweep.FetchOptions{Timeout: 50 * time.Millisecond})
	if got := fetchErrorOf(t, err).Kind; got != "timeout" {
		t.Fatalf("kind = %q", got)
	}
}

func TestFetchRefusedConnectionIsUnreachable(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	web := openTestServer(server)
	url := server.URL
	server.Close() // nothing listens here any more
	_, err := web.Fetch(t.Context(), url+"/", sweep.FetchOptions{Timeout: time.Second})
	if got := fetchErrorOf(t, err).Kind; got != "unreachable" {
		t.Fatalf("kind = %q", got)
	}
}

func TestFetchFollowsRedirect(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/start" {
			http.Redirect(w, r, "/landed", http.StatusFound)
			return
		}
		fmt.Fprint(w, "landed here")
	}))
	defer server.Close()
	web := openTestServer(server)
	got, err := web.Fetch(t.Context(), server.URL+"/start", sweep.FetchOptions{})
	if err != nil || got != "landed here" {
		t.Fatalf("got %q, err = %v", got, err)
	}
}

func TestFetchGivesUpOnARedirectLoop(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/again", http.StatusFound)
	}))
	defer server.Close()
	web := openTestServer(server)
	_, err := web.Fetch(t.Context(), server.URL+"/again", sweep.FetchOptions{Timeout: 5 * time.Second})
	if err == nil {
		t.Fatal("want an error after too many redirects")
	}
}

func TestFetchRefusesANonWebPageWithHTMLOnly(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/pdf")
		fmt.Fprint(w, "%PDF-1.4 not a page")
	}))
	defer server.Close()
	web := openTestServer(server)
	// Without HTMLOnly the same body is read.
	if _, err := web.Fetch(t.Context(), server.URL+"/doc.pdf", sweep.FetchOptions{}); err != nil {
		t.Fatalf("plain fetch: %v", err)
	}
	_, err := web.Fetch(t.Context(), server.URL+"/doc.pdf", sweep.FetchOptions{HTMLOnly: true})
	fe := fetchErrorOf(t, err)
	if fe.Kind != "non_html" || !strings.Contains(fe.Message, "not a web page") {
		t.Fatalf("fetch error = %+v", fe)
	}
}

func TestFetchSendsTheUserAgentAndNoGzip(t *testing.T) {
	t.Parallel()
	var ua, encoding string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ua, encoding = r.Header.Get("User-Agent"), r.Header.Get("Accept-Encoding")
		fmt.Fprint(w, "ok")
	}))
	defer server.Close()
	web := openTestServer(server)
	if _, err := web.Fetch(t.Context(), server.URL, sweep.FetchOptions{UserAgent: "Mozilla/5.0 rolecall"}); err != nil {
		t.Fatal(err)
	}
	if ua != "Mozilla/5.0 rolecall" {
		t.Fatalf("user agent = %q", ua)
	}
	if strings.Contains(encoding, "gzip") {
		t.Fatalf("accept-encoding = %q, want no gzip (urllib sends none)", encoding)
	}
}

func TestIsWebPage(t *testing.T) {
	t.Parallel()
	for ct, want := range map[string]bool{
		"text/html":             true,
		"application/xhtml+xml": true,
		"text/plain":            true,
		"application/pdf":       false,
		"application/json":      false,
	} {
		if got := sweep.IsWebPage(ct); got != want {
			t.Errorf("IsWebPage(%q) = %v, want %v", ct, got, want)
		}
	}
}
