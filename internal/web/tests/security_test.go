package web_test

import (
	"bufio"
	"context"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
	"github.com/lukebrown14-code/rolecall/internal/web"
)

func TestMain(m *testing.M) { testenv.Main(m) }

const (
	fixture     = "../../../fixtures/workspace"
	tokenHeader = "X-Rolecall-Token"
)

var pageToken = regexp.MustCompile(`"X-Rolecall-Token":"([0-9a-f]{64})"`)

// run is one server, driven through its handler with httptest.
type run struct {
	t       *testing.T
	server  *web.Server
	host    string
	token   string
	handler http.Handler
}

func start(t *testing.T) *run {
	t.Helper()
	workspace, err := store.Open(fixture)
	if err != nil {
		t.Fatal(err)
	}
	server, err := web.Listen(workspace)
	if err != nil {
		t.Fatal(err)
	}
	// Serving a context that has ended only closes the listener.
	t.Cleanup(func() {
		ended, cancel := context.WithCancel(context.Background())
		cancel()
		_ = server.Serve(ended)
	})
	link := parse(t, server.URL())
	return &run{t: t, server: server, host: link.Host, token: link.Query().Get("t"), handler: server.Handler()}
}

func parse(t *testing.T, link string) *url.URL {
	t.Helper()
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// send makes a request as the Owner's browser addresses it, then lets edit change it.
func (r *run) send(method, target string, edit func(*http.Request)) *http.Response {
	r.t.Helper()
	req := httptest.NewRequest(method, target, nil)
	req.Host = r.host
	if edit != nil {
		edit(req)
	}
	w := httptest.NewRecorder()
	r.handler.ServeHTTP(w, req)
	return w.Result()
}

func (r *run) signIn() *http.Cookie {
	r.t.Helper()
	res := r.send(http.MethodGet, "/?t="+r.token, nil)
	if res.StatusCode != http.StatusSeeOther || len(res.Cookies()) != 1 {
		r.t.Fatalf("sign in: status %d, cookies %v", res.StatusCode, res.Cookies())
	}
	return res.Cookies()[0]
}

func body(t *testing.T, res *http.Response) string {
	t.Helper()
	b, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestListensOnLoopbackWithAFreshPortAndToken(t *testing.T) {
	a, b := start(t), start(t)
	for _, r := range []*run{a, b} {
		host, port, err := net.SplitHostPort(r.host)
		if err != nil || host != "127.0.0.1" || port == "0" {
			t.Errorf("listens on %q, want 127.0.0.1 and a real port", r.host)
		}
		if len(r.token) < 26 {
			t.Errorf("token has %d characters, want at least 26 (128 bits)", len(r.token))
		}
	}
	if a.host == b.host || a.token == b.token {
		t.Error("two runs share a port or a token")
	}
}

func TestTokenIsSwappedForASessionCookie(t *testing.T) {
	r := start(t)
	res := r.send(http.MethodGet, "/?t="+r.token, nil)
	if res.StatusCode != http.StatusSeeOther || res.Header.Get("Location") != "/" {
		t.Fatalf("status %d to %q, want 303 to / so the token leaves the address bar", res.StatusCode, res.Header.Get("Location"))
	}
	if b := body(t, res); strings.Contains(b, r.token) {
		t.Error("the redirect's body repeats the token")
	}
	cookie := r.signIn()
	_, port, _ := net.SplitHostPort(r.host)
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Domain != "" || cookie.Path != "/" ||
		cookie.MaxAge != 0 || !cookie.Expires.IsZero() || !strings.Contains(cookie.Name, port) {
		t.Errorf("cookie = %v; want HttpOnly, SameSite=Strict, host-only, session-long and named for port %s", cookie, port)
	}
	if strings.Contains(cookie.Value, r.token) {
		t.Error("the cookie carries the link's token")
	}
	page := r.send(http.MethodGet, "/leads", func(q *http.Request) { q.AddCookie(cookie) })
	if page.StatusCode != http.StatusOK {
		t.Errorf("signed in: status %d, want 200", page.StatusCode)
	}
	if strings.Contains(body(t, page), r.token) {
		t.Error("the page holds the link's token")
	}
}

func TestRejectsAWrongHost(t *testing.T) {
	r := start(t)
	cookie := r.signIn()
	_, port, _ := net.SplitHostPort(r.host)
	for _, host := range []string{"", "evil.example", "evil.example:" + port, "localhost:" + port, "127.0.0.1", "127.0.0.1:1", "127.0.0.1.evil.example:" + port} {
		for _, target := range []string{"/leads", "/?t=" + r.token} {
			res := r.send(http.MethodGet, target, func(q *http.Request) {
				q.Host = host
				q.AddCookie(cookie)
			})
			if res.StatusCode != http.StatusForbidden || len(res.Cookies()) != 0 {
				t.Errorf("Host %q: status %d, cookies %v; want 403 and none", host, res.StatusCode, res.Cookies())
			}
		}
	}
}

func TestRejectsAMissingOrWrongToken(t *testing.T) {
	r := start(t)
	other := start(t)
	for name, target := range map[string]string{
		"missing": "/", "empty": "/?t=", "wrong": "/?t=AAAAAAAAAAAAAAAAAAAAAAAAAA", "another run's": "/?t=" + other.token,
		"prefix": "/?t=" + r.token[:10], "screen": "/leads", "static file": "/static/app.css",
		"token on another path": "/leads?t=" + r.token,
	} {
		res := r.send(http.MethodGet, target, nil)
		if res.StatusCode != http.StatusUnauthorized || len(res.Cookies()) != 0 {
			t.Errorf("%s: status %d, cookies %v; want 401 and none", name, res.StatusCode, res.Cookies())
		}
	}
	cookie := r.signIn()
	for name, value := range map[string]string{"made up": "x", "empty": "", "the token itself": r.token} {
		res := r.send(http.MethodGet, "/leads", func(q *http.Request) { q.AddCookie(&http.Cookie{Name: cookie.Name, Value: value}) })
		if res.StatusCode != http.StatusUnauthorized {
			t.Errorf("cookie %s: status %d, want 401", name, res.StatusCode)
		}
	}
}

// Other users of the machine can read a program's arguments, so the link given to the
// browser program must be worthless once the browser has used it.
func TestBrowserLinkWorksOnce(t *testing.T) {
	r := start(t)
	link := parse(t, r.server.BrowserURL())
	if link.Host != r.host || link.Path != "/" || link.Query().Get("t") == r.token {
		t.Fatalf("browser link is not its own token on this server")
	}
	for i, want := range []int{http.StatusSeeOther, http.StatusUnauthorized} {
		if res := r.send(http.MethodGet, link.RequestURI(), nil); res.StatusCode != want {
			t.Errorf("use %d: status %d, want %d", i+1, res.StatusCode, want)
		}
	}
	r.signIn() // the printed link still works
}

// A server on another port of 127.0.0.1 can set a cookie this one receives; it must not
// sign the Owner out.
func TestAnotherServersCookieDoesNotSignOut(t *testing.T) {
	r := start(t)
	cookie := r.signIn()
	res := r.send(http.MethodGet, "/leads", func(q *http.Request) {
		q.AddCookie(&http.Cookie{Name: cookie.Name, Value: "planted"})
		q.AddCookie(cookie)
	})
	if res.StatusCode != http.StatusOK {
		t.Errorf("status %d, want 200", res.StatusCode)
	}
}

func TestPostNeedsThisOriginAndThePagesToken(t *testing.T) {
	r := start(t)
	cookie := r.signIn()
	page := body(t, r.send(http.MethodGet, "/leads", func(q *http.Request) { q.AddCookie(cookie) }))
	match := pageToken.FindStringSubmatch(page)
	if match == nil {
		t.Fatal("the page gives htmx no token to send")
	}
	origin := "http://" + r.host
	// No screen takes a POST yet, so one that passes every check reaches the router, which
	// answers 405. A refused one stops at 401 or 403.
	const passed = http.StatusMethodNotAllowed
	for _, tc := range []struct {
		name, origin, token string
		cookie              bool
		want                int
	}{
		{"from a rolecall page", origin, match[1], true, passed},
		{"cross-site", "http://evil.example", match[1], true, http.StatusForbidden},
		{"another port on 127.0.0.1", "http://127.0.0.1:1", match[1], true, http.StatusForbidden},
		{"localhost", strings.Replace(origin, "127.0.0.1", "localhost", 1), match[1], true, http.StatusForbidden},
		{"opaque origin", "null", match[1], true, http.StatusForbidden},
		{"no origin", "", match[1], true, http.StatusForbidden},
		{"no token", origin, "", true, http.StatusForbidden},
		{"wrong token", origin, strings.Repeat("0", 64), true, http.StatusForbidden},
		{"link's token", origin, r.token, true, http.StatusForbidden},
		{"cookie's value as token", origin, cookie.Value, true, http.StatusForbidden},
		{"no cookie", origin, match[1], false, http.StatusUnauthorized},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res := r.send(http.MethodPost, "/leads", func(q *http.Request) {
				if tc.cookie {
					q.AddCookie(cookie)
				}
				if tc.origin != "" {
					q.Header.Set("Origin", tc.origin)
				}
				if tc.token != "" {
					q.Header.Set(tokenHeader, tc.token)
				}
			})
			if res.StatusCode != tc.want {
				t.Errorf("status %d, want %d", res.StatusCode, tc.want)
			}
		})
	}
	// A POST never signs in, even with the right token in its address.
	if res := r.send(http.MethodPost, "/?t="+r.token, nil); res.StatusCode != http.StatusUnauthorized || len(res.Cookies()) != 0 {
		t.Errorf("POST with the link's token: status %d, cookies %v; want 401 and none", res.StatusCode, res.Cookies())
	}
}

func TestRejectsOtherMethods(t *testing.T) {
	r := start(t)
	cookie := r.signIn()
	for _, method := range []string{http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodOptions, http.MethodTrace} {
		res := r.send(method, "/no-such-page", func(q *http.Request) { q.AddCookie(cookie) })
		if res.StatusCode != http.StatusMethodNotAllowed || res.Header.Get("Access-Control-Allow-Origin") != "" {
			t.Errorf("%s: status %d, want 405 and no CORS", method, res.StatusCode)
		}
	}
}

// Every answer carries the headers, refusals included.
func TestSecurityHeaders(t *testing.T) {
	r := start(t)
	cookie := r.signIn()
	for name, res := range map[string]*http.Response{
		"page":     r.send(http.MethodGet, "/leads", func(q *http.Request) { q.AddCookie(cookie) }),
		"static":   r.send(http.MethodGet, "/static/app.css", func(q *http.Request) { q.AddCookie(cookie) }),
		"sign in":  r.send(http.MethodGet, "/?t="+r.token, nil),
		"refusal":  r.send(http.MethodGet, "/leads", nil),
		"bad host": r.send(http.MethodGet, "/", func(q *http.Request) { q.Host = "evil.example" }),
	} {
		for header, want := range map[string]string{
			"Cache-Control": "no-store", "Referrer-Policy": "same-origin", "X-Frame-Options": "DENY",
			"X-Content-Type-Options": "nosniff", "Cross-Origin-Resource-Policy": "same-origin", "Cross-Origin-Opener-Policy": "same-origin",
		} {
			if got := res.Header.Get(header); got != want {
				t.Errorf("%s: %s = %q, want %q", name, header, got, want)
			}
		}
		csp := res.Header.Get("Content-Security-Policy")
		for _, want := range []string{"default-src 'none'", "script-src 'self'", "frame-ancestors 'none'", "base-uri 'none'", "form-action 'self'"} {
			if !strings.Contains(csp, want) {
				t.Errorf("%s: CSP %q lacks %q", name, csp, want)
			}
		}
		if strings.Contains(csp, "unsafe") || strings.Contains(csp, "http") {
			t.Errorf("%s: CSP %q allows inline code or another host", name, csp)
		}
	}
}

func TestNavAndEmbeddedFiles(t *testing.T) {
	r := start(t)
	cookie := r.signIn()
	get := func(target string) (int, string) {
		res := r.send(http.MethodGet, target, func(q *http.Request) { q.AddCookie(cookie) })
		return res.StatusCode, body(t, res)
	}
	if res := r.send(http.MethodGet, "/", func(q *http.Request) { q.AddCookie(cookie) }); res.Header.Get("Location") != "/leads" {
		t.Errorf("/ goes to %q, want /leads", res.Header.Get("Location"))
	}
	screens := []string{"Leads", "Drafts", "Pipeline", "Stats", "Profile", "Settings"}
	for _, name := range screens {
		status, page := get("/" + strings.ToLower(name))
		if status != http.StatusOK || !strings.Contains(page, "<h1>"+name+"</h1>") {
			t.Errorf("%s: status %d, or no heading", name, status)
		}
		if want := `aria-current="page">` + name + "</a>"; strings.Count(page, "aria-current") != 1 || !strings.Contains(page, want) {
			t.Errorf("%s: the nav does not mark only this screen as current", name)
		}
		for _, other := range screens {
			if !strings.Contains(page, `href="/`+strings.ToLower(other)+`"`) {
				t.Errorf("%s: the nav has no link to %s", name, other)
			}
		}
		if strings.Contains(page, "//") {
			t.Errorf("%s: the page names an address on another host", name)
		}
	}
	if status, js := get("/static/htmx.min.js"); status != http.StatusOK || !strings.Contains(js, `version:"2.0.11"`) {
		t.Errorf("htmx: status %d, or not version 2.0.11", status)
	}
	status, css := get("/static/app.css")
	if status != http.StatusOK || !strings.Contains(css, "color-scheme: light dark") || strings.Contains(css, "url(") || strings.Contains(css, "@import") {
		t.Errorf("app.css: status %d, or not both themes, or it loads another file", status)
	}
	defined := regexp.MustCompile(`(?m)^\s*(--[\w-]+):`).FindAllStringSubmatch(css, -1)
	names := map[string]bool{}
	for _, d := range defined {
		names[d[1]] = true
	}
	for _, used := range regexp.MustCompile(`var\((--[\w-]+)\)`).FindAllStringSubmatch(css, -1) {
		if !names[used[1]] {
			t.Errorf("app.css uses %s, which it never defines", used[1])
		}
	}
}

// The command itself: a real listener, the printed link, the browser program and Ctrl+C.
func TestServeCommand(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "rolecall")
	if out, err := exec.Command("go", "build", "-o", binary, "../../../cmd/rolecall").CombinedOutput(); err != nil {
		t.Fatalf("build: %s %v", out, err)
	}
	for _, tc := range []struct {
		name  string
		args  []string
		opens bool
	}{
		{"opens the browser", nil, true},
		{"--no-open", []string{"--no-open"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			bin, home := t.TempDir(), t.TempDir()
			opened := filepath.Join(home, "opened")
			for _, name := range []string{"xdg-open", "open", "wslview"} {
				script := "#!/bin/sh\nprintf %s \"$1\" > '" + opened + ".part' && /bin/mv '" + opened + ".part' '" + opened + "'\n"
				if err := os.WriteFile(filepath.Join(bin, name), []byte(script), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			cmd := exec.Command(binary, append([]string{"serve", "--dir", fixture}, tc.args...)...)
			cmd.Env = append(os.Environ(), "HOME="+home, "PATH="+bin)
			stdout, err := cmd.StdoutPipe()
			if err != nil {
				t.Fatal(err)
			}
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			defer cmd.Process.Kill()
			line, err := bufio.NewReader(stdout).ReadString('\n')
			if err != nil {
				t.Fatal(err)
			}
			link := regexp.MustCompile(`http://127\.0\.0\.1:\d+/\?t=\w+`).FindString(line)
			if link == "" {
				t.Fatal("the first line has no link")
			}
			client := &http.Client{Timeout: 10 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
			get := func(u string) int {
				res, err := client.Get(u)
				if err != nil {
					t.Fatal(err)
				}
				res.Body.Close()
				return res.StatusCode
			}
			if got := get(link); got != http.StatusSeeOther {
				t.Errorf("printed link: status %d, want 303", got)
			}
			if tc.opens {
				var given []byte
				for deadline := time.Now().Add(10 * time.Second); given == nil && time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
					given, _ = os.ReadFile(opened)
				}
				if parse(t, string(given)).Host != parse(t, link).Host || string(given) == link {
					t.Fatal("the browser was not given its own link to this server")
				}
				if got := get(string(given)); got != http.StatusSeeOther {
					t.Errorf("browser link: status %d, want 303", got)
				}
			}
			if err := cmd.Process.Signal(syscall.SIGINT); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			select {
			case err := <-done:
				if err != nil {
					t.Errorf("Ctrl+C: %v, want a clean exit", err)
				}
			case <-time.After(15 * time.Second):
				t.Fatal("still running 15 seconds after Ctrl+C")
			}
			if _, err := os.Stat(opened); !tc.opens && err == nil {
				t.Error("--no-open opened a browser")
			}
		})
	}
}
