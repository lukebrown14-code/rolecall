package screens_test

import (
	"bufio"
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

func TestMain(m *testing.M) {
	if len(os.Args) == 2 && os.Args[1] == "--rolecall-handoff-v1" && os.Getenv("ROLECALL_TEST_HANDOFF") != "" {
		if err := simulateHandoff(); err != nil {
			os.Exit(1)
		}
		os.Exit(0)
	}
	if name := os.Getenv(otherWriterEnv); name != "" {
		otherProcess(name)
	}
	testenv.Main(m)
}

const (
	fixture     = "../../../../fixtures/workspace"
	tokenHeader = "X-Rolecall-Token"
)

var pageToken = regexp.MustCompile(`"X-Rolecall-Token":"([0-9a-f]{64})"`)

// run is one server, driven through its handler with httptest.
type run struct {
	t       *testing.T
	server  *screens.Server
	host    string
	base    string // the random path every address starts with
	token   string
	handler http.Handler
	root    string // the Workspace folder the server reads
	store   *store.Store
}

// start serves a copy of the fixture opened as a SQLite Workspace, as the Desktop opens
// one. startIn serves any other folder the same way, importing its files first; give it a
// copy, never a folder of the repository.
func start(t *testing.T) *run {
	t.Helper()
	workspace, err := store.OpenWorkspace(testenv.ImportedFixture(t, fixture))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = workspace.Close() })
	return startWithStore(t, workspace)
}

func startIn(t *testing.T, root string, options ...screens.Option) *run {
	t.Helper()
	listTracks(t, root)
	workspace, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = workspace.Close() })
	return startWithStore(t, workspace, options...)
}

// listTracks gives a folder with no workspace.json one that lists the Tracks of its jobs/
// folders, since opening it as a Workspace imports each record under a Track the Workspace
// names. A folder that is already imported, or has its own workspace.json, is left alone.
func listTracks(t *testing.T, root string) {
	t.Helper()
	for _, name := range []string{"rolecall.sqlite", "workspace.json"} {
		if _, err := os.Stat(filepath.Join(root, name)); err == nil {
			return
		}
	}
	tracks := []string{}
	entries, err := os.ReadDir(filepath.Join(root, "jobs"))
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.IsDir() {
			tracks = append(tracks, e.Name())
		}
	}
	list, err := json.Marshal(map[string][]string{"tracks": tracks})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(root, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "workspace.json"), list, 0o600); err != nil {
		t.Fatal(err)
	}
}

// sqlExec runs one statement on the Workspace's database from its own connection, as
// another program would.
func sqlExec(t *testing.T, root, query string, args ...any) {
	t.Helper()
	// The served app reads beside it, so wait for its turn.
	db, err := sql.Open("sqlite", filepath.Join(root, "rolecall.sqlite")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if _, err := db.Exec(query, args...); err != nil {
		t.Fatal(err)
	}
}

// damage makes the record of the Application id one the store cannot read, as a damaged
// row would be: its closes value is not a date. mend puts it right.
func damage(t *testing.T, root, id string) {
	t.Helper()
	sqlExec(t, root, "UPDATE applications SET closes='SECRET', revision=revision+1 WHERE folder=?", "jobs/"+id)
}

func mend(t *testing.T, root, id string) {
	t.Helper()
	sqlExec(t, root, "UPDATE applications SET closes=NULL, revision=revision+1 WHERE folder=?", "jobs/"+id)
}

// another opens the Workspace at root a second time, as another program does, and closes it
// when the test ends.
func another(t *testing.T, root string) *store.Store {
	t.Helper()
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

func startWithStore(t *testing.T, workspace *store.Store, options ...screens.Option) *run {
	t.Helper()
	server, err := screens.Listen(workspace, options...)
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
	return &run{t: t, server: server, host: link.Host, base: strings.TrimSuffix(link.Path, "/"), token: link.Query().Get("t"), handler: server.Handler(), root: workspace.Root(), store: workspace}
}

func parse(t *testing.T, link string) *url.URL {
	t.Helper()
	u, err := url.Parse(link)
	if err != nil {
		t.Fatal(err)
	}
	return u
}

// send makes a request under this run's path, as the Owner's browser addresses it, then
// lets edit change it.
func (r *run) send(method, target string, edit func(*http.Request)) *http.Response {
	r.t.Helper()
	return r.sendTo(method, r.base+target, edit)
}

// sendTo is send for a whole address, which may be outside this run's path.
func (r *run) sendTo(method, target string, edit func(*http.Request)) *http.Response {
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

// signIn uses a fresh printed link, since each one works once.
func (r *run) signIn() *http.Cookie {
	r.t.Helper()
	res := r.sendTo(http.MethodGet, parse(r.t, r.server.URL()).RequestURI(), nil)
	if res.StatusCode != http.StatusOK || len(res.Cookies()) != 1 {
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
	t.Parallel()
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
	if a.host == b.host || a.token == b.token || a.base == b.base {
		t.Error("two runs share a port, a token or a path")
	}
}

func TestTokenIsSwappedForASessionCookie(t *testing.T) {
	t.Parallel()
	r := start(t)
	res := r.send(http.MethodGet, "/?t="+r.token, nil)
	// Not a redirect: a browser withholds the cookie from one when a file or another site
	// began the navigation.
	b := body(t, res)
	if res.StatusCode != http.StatusOK || movesTo(b) != r.base+"/" {
		t.Fatalf("status %d, moves to %q; want 200 and a page that moves on to the plain address", res.StatusCode, movesTo(b))
	}
	if strings.Contains(b, r.token) {
		t.Error("the page repeats the token")
	}
	if strings.Contains(b, "<script") {
		t.Error("the page needs a script")
	}
	if got := res.Header.Get("Referrer-Policy"); got != "no-referrer" {
		t.Errorf("Referrer-Policy = %q, want no-referrer: this page's address holds the token", got)
	}
	cookie := r.signIn()
	_, port, _ := net.SplitHostPort(r.host)
	if !cookie.HttpOnly || cookie.SameSite != http.SameSiteStrictMode || cookie.Domain != "" || cookie.Path != r.base ||
		cookie.MaxAge != 0 || !cookie.Expires.IsZero() || !strings.Contains(cookie.Name, port) {
		t.Errorf("cookie = %v; want HttpOnly, SameSite=Strict, host-only, for this run's path, session-long and named for port %s", cookie, port)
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

// The sign-in page names its own icon, so a browser asks for nothing that 404s and logs
// a console error before the page moves on.
func TestSignInPageNamesAnIconThatIsServed(t *testing.T) {
	t.Parallel()
	r := start(t)
	b := body(t, r.send(http.MethodGet, "/?t="+r.token, nil))
	match := regexp.MustCompile(`<link rel="icon" href="([^"]+)">`).FindStringSubmatch(b)
	if match == nil {
		t.Fatalf("the sign-in page names no icon:\n%s", b)
	}
	cookie := r.signIn()
	icon := r.send(http.MethodGet, "/"+match[1], func(q *http.Request) { q.AddCookie(cookie) })
	if icon.StatusCode != http.StatusOK {
		t.Errorf("icon %s: status %d, want 200", match[1], icon.StatusCode)
	}
}

// movesTo is the address a page moves on to by itself.
func movesTo(page string) string {
	if match := regexp.MustCompile(`<meta http-equiv="refresh" content="0; url=([^"]*)">`).FindStringSubmatch(page); match != nil {
		return html.UnescapeString(match[1])
	}
	return ""
}

// The path is this run's own secret: the cookie goes nowhere else, so nothing may tell it
// to a caller who does not have it.
func TestNothingIsServedOutsideTheRandomPath(t *testing.T) {
	t.Parallel()
	r := start(t)
	cookie := r.signIn()
	name := strings.TrimPrefix(r.base, "/")
	if len(name) < 26 || strings.Contains(name, "/") {
		t.Fatalf("the path has %d characters, want one part of at least 26 (128 bits)", len(name))
	}
	if strings.Contains(r.token, name) || strings.Contains(name, r.token) || strings.Contains(cookie.Value, name) {
		t.Error("the path and the tokens share a value")
	}
	for _, target := range []string{
		"/", "/?t=" + r.token, "/leads", "/static/app.css", "/events", "/AAAAAAAAAAAAAAAAAAAAAAAAAA/leads",
		"/" + name[:10] + "/leads", r.base + "x/leads", "/" + strings.ToLower(name) + "/leads", "/leads" + r.base, "//" + name + "/leads",
	} {
		for _, signedIn := range []bool{true, false} {
			res := r.sendTo(http.MethodGet, target, func(q *http.Request) {
				if signedIn {
					q.AddCookie(cookie)
				}
			})
			if res.StatusCode != http.StatusNotFound || len(res.Cookies()) != 0 || res.Header.Get("Location") != "" {
				t.Errorf("%s: status %d, cookies %v, to %q; want 404 and neither", strings.ReplaceAll(target, name, "RANDOM"), res.StatusCode, res.Cookies(), res.Header.Get("Location"))
			}
			if strings.Contains(body(t, res), name) {
				t.Error("the refusal tells the path")
			}
		}
	}
	// Nor does a refusal inside it, such as for a wrong Host.
	for _, edit := range []func(*http.Request){nil, func(q *http.Request) { q.Host = "evil.example" }} {
		if strings.Contains(body(t, r.send(http.MethodGet, "/leads", edit)), name) {
			t.Error("a refusal tells the path")
		}
	}
}

// The link's token may be a near miss someone pasted, so an answer never repeats it.
func TestAWrongLinkIsNotRepeated(t *testing.T) {
	t.Parallel()
	r := start(t)
	res := r.send(http.MethodGet, "/?t=WRONGTOKEN", nil)
	if res.StatusCode != http.StatusUnauthorized || res.Header.Get("Location") != "" || strings.Contains(body(t, res), "WRONGTOKEN") {
		t.Errorf("status %d, or the answer repeats the token; want 401 and no token", res.StatusCode)
	}
}

func TestRejectsAWrongHost(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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

// browserFile asks for the page the browser program is given, and returns its path and the
// link it moves on to.
func (r *run) browserFile() (string, *url.URL) {
	r.t.Helper()
	r.t.Setenv("TMPDIR", r.t.TempDir())
	file, err := r.server.BrowserFile()
	if err != nil {
		r.t.Fatal(err)
	}
	return file, readBrowserFile(r.t, file)
}

func readBrowserFile(t *testing.T, file string) *url.URL {
	t.Helper()
	page, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	return parse(t, movesTo(string(page)))
}

func gone(path string) bool {
	_, err := os.Stat(path)
	return errors.Is(err, os.ErrNotExist)
}

// Other users of the machine can read a program's arguments, so the program that opens the
// browser is given a file only the Owner can read. Its link is worthless once used.
func TestBrowserFileIsPrivateAndItsLinkWorksOnce(t *testing.T) {
	r := start(t)
	file, link := r.browserFile()
	testenv.PrivateFiles(t, func(t *testing.T) {
		for path, want := range map[string]os.FileMode{file: 0o600, filepath.Dir(file): os.ModeDir | 0o700} {
			info, err := os.Stat(path)
			if err != nil {
				t.Fatal(err)
			}
			if info.Mode() != want {
				t.Errorf("%s has mode %v, want %v", filepath.Base(path), info.Mode(), want)
			}
		}
	})
	token := link.Query().Get("t")
	if link.Host != r.host || link.Path != r.base+"/" || len(token) < 26 || token == r.token {
		t.Fatal("the page does not move on to its own link to this server")
	}
	if strings.Contains(file, token) || strings.Contains(file, strings.TrimPrefix(r.base, "/")) {
		t.Error("the file's path tells a secret")
	}
	r.signIn() // the printed link leaves the browser's alone
	if gone(file) {
		t.Error("the file went before its link was used")
	}
	for i, want := range []int{http.StatusOK, http.StatusUnauthorized} {
		if res := r.sendTo(http.MethodGet, link.RequestURI(), nil); res.StatusCode != want {
			t.Errorf("use %d: status %d, want %d", i+1, res.StatusCode, want)
		}
		if !gone(filepath.Dir(file)) {
			t.Errorf("use %d: the file or its folder is still there", i+1)
		}
	}
	r.signIn() // a printed link still works
}

func TestBrowserFileIsReplacedAndRemovedOnClose(t *testing.T) {
	r := start(t)
	first, old := r.browserFile()
	second, link := r.browserFile()
	if old.Query().Get("t") == link.Query().Get("t") {
		t.Fatal("two browser links share a token")
	}
	if !gone(filepath.Dir(first)) || r.sendTo(http.MethodGet, old.RequestURI(), nil).StatusCode != http.StatusUnauthorized {
		t.Error("the replaced file is still there, or its link still works")
	}
	if other, err := start(t).server.BrowserFile(); err != nil {
		t.Fatal(err)
	} else if readBrowserFile(t, other).Query().Get("t") == link.Query().Get("t") {
		t.Error("two runs share a browser token")
	}
	r.server.Close()
	if !gone(filepath.Dir(second)) || r.sendTo(http.MethodGet, link.RequestURI(), nil).StatusCode != http.StatusUnauthorized {
		t.Error("after Close the file is still there, or its link still works")
	}
}

// Without its private file there is no link to leak, and the error says nothing secret.
func TestBrowserFileFailure(t *testing.T) {
	r := start(t)
	missing := filepath.Join(t.TempDir(), "missing")
	t.Setenv("TMPDIR", missing)
	t.Setenv("TMP", missing) // Windows
	file, err := r.server.BrowserFile()
	if err == nil || file != "" || strings.Contains(err.Error(), "http") || strings.Contains(err.Error(), strings.TrimPrefix(r.base, "/")) {
		t.Errorf("BrowserFile = %q, %v; want an error with no address", file, err)
	}
}

// The native desktop window signs in with a single-use token passed in memory, with no
// handoff file written to disk. A second use is refused with 401.
func TestWindowURLWorksOnceWithoutHandoffFile(t *testing.T) {
	r := start(t)
	temp := t.TempDir()
	t.Setenv("TMPDIR", temp)

	raw := r.server.WindowURL()
	if entries, err := os.ReadDir(temp); err != nil || len(entries) != 0 {
		t.Fatalf("WindowURL wrote files to TMPDIR: %v (%v)", entries, err)
	}
	link := parse(t, raw)
	token := link.Query().Get("t")
	if link.Scheme != "http" || link.Host != r.host || link.Path != r.base+"/" || len(token) < 26 || token == r.token {
		t.Fatalf("WindowURL = %q; want a distinct single-use link to this server", raw)
	}

	// Signing in with the printed link does not burn the window token.
	r.signIn()

	first := r.sendTo(http.MethodGet, link.RequestURI(), nil)
	if first.StatusCode != http.StatusOK || len(first.Cookies()) != 1 {
		t.Fatalf("first use: status %d, cookies %v; want 200 and one session cookie", first.StatusCode, first.Cookies())
	}
	if got := movesTo(body(t, first)); got != r.base+"/" {
		t.Errorf("first use moves to %q, want %q", got, r.base+"/")
	}
	page := r.send(http.MethodGet, "/leads", func(q *http.Request) { q.AddCookie(first.Cookies()[0]) })
	if page.StatusCode != http.StatusOK {
		t.Errorf("signed in via WindowURL: status %d, want 200", page.StatusCode)
	}

	second := r.sendTo(http.MethodGet, link.RequestURI(), nil)
	if second.StatusCode != http.StatusUnauthorized || len(second.Cookies()) != 0 {
		t.Errorf("second use: status %d, cookies %v; want 401 and none", second.StatusCode, second.Cookies())
	}

	// Minting another window link replaces an unused previous one, and Close invalidates it.
	replaced := parse(t, r.server.WindowURL())
	current := parse(t, r.server.WindowURL())
	if replaced.Query().Get("t") == current.Query().Get("t") {
		t.Fatal("two window links share a token")
	}
	if res := r.sendTo(http.MethodGet, replaced.RequestURI(), nil); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("replaced window token: status %d, want 401", res.StatusCode)
	}
	r.server.Close()
	if res := r.sendTo(http.MethodGet, current.RequestURI(), nil); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("window token after Close: status %d, want 401", res.StatusCode)
	}
}

// The printed link sits in the terminal, its scrollback and any captured log, so it works
// once. A second use is refused with a page that says how to get another, and asking for
// another replaces any the Owner has not used.
func TestPrintedLinkWorksOnce(t *testing.T) {
	t.Parallel()
	r := start(t)
	first := r.send(http.MethodGet, "/?t="+r.token, nil)
	if first.StatusCode != http.StatusOK || len(first.Cookies()) != 1 {
		t.Fatalf("first use: status %d, cookies %v; want 200 and one session cookie", first.StatusCode, first.Cookies())
	}
	again := r.send(http.MethodGet, "/?t="+r.token, nil)
	if again.StatusCode != http.StatusUnauthorized || len(again.Cookies()) != 0 {
		t.Fatalf("second use: status %d, cookies %v; want 401 and none", again.StatusCode, again.Cookies())
	}
	if said := body(t, again); !strings.Contains(said, "already used") || !strings.Contains(said, "Press Enter") {
		t.Errorf("second use says %q; want it to say the link was used and how to get a new one", said)
	}

	unused := parse(t, r.server.URL()).Query().Get("t")
	fresh := parse(t, r.server.URL()).Query().Get("t")
	if unused == fresh || fresh == r.token {
		t.Fatal("a new printed link repeats a token")
	}
	if res := r.send(http.MethodGet, "/?t="+unused, nil); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("replaced link: status %d, want 401", res.StatusCode)
	}
	res := r.send(http.MethodGet, "/?t="+fresh, nil)
	if res.StatusCode != http.StatusOK || len(res.Cookies()) != 1 || res.Cookies()[0].Value != first.Cookies()[0].Value {
		t.Errorf("new link: status %d, cookies %v; want 200 and the run's session cookie", res.StatusCode, res.Cookies())
	}
	r.server.Close()
	if res := r.send(http.MethodGet, "/?t="+parse(t, r.server.URL()).Query().Get("t"), nil); res.StatusCode != http.StatusUnauthorized {
		t.Errorf("a link minted after Close: status %d, want 401", res.StatusCode)
	}
}

// A server on another port of 127.0.0.1 can set a cookie this one receives; it must not
// sign the Owner out.
func TestAnotherServersCookieDoesNotSignOut(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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

// A GET passes without an Origin or a token, so a change must not answer one.
func TestRescanIsOnlyAPost(t *testing.T) {
	t.Parallel()
	r := start(t)
	cookie := r.signIn()
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		res := r.send(method, "/rescan", func(q *http.Request) { q.AddCookie(cookie) })
		if res.StatusCode != http.StatusMethodNotAllowed || res.Header.Get("HX-Refresh") != "" {
			t.Errorf("%s /rescan: status %d, want 405", method, res.StatusCode)
		}
	}
}

func TestRejectsOtherMethods(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
	// Change this only with a reason to loosen or tighten what a page may do.
	const policy = "default-src 'none'; script-src 'self'; style-src 'self'; font-src 'self'; img-src 'self'; " +
		"connect-src 'self'; form-action 'self'; base-uri 'none'; frame-ancestors 'none'"
	r := start(t)
	cookie := r.signIn()
	for name, res := range map[string]*http.Response{
		"page":     r.send(http.MethodGet, "/leads", func(q *http.Request) { q.AddCookie(cookie) }),
		"static":   r.send(http.MethodGet, "/static/app.css", func(q *http.Request) { q.AddCookie(cookie) }),
		"sign in":  r.sendTo(http.MethodGet, parse(t, r.server.URL()).RequestURI(), nil),
		"refusal":  r.send(http.MethodGet, "/leads", nil),
		"outside":  r.sendTo(http.MethodGet, "/", nil),
		"bad host": r.send(http.MethodGet, "/", func(q *http.Request) { q.Host = "evil.example" }),
	} {
		referrer := "same-origin" // an address goes to no other origin, other ports included
		if name == "sign in" {
			referrer = "no-referrer"
		}
		for header, want := range map[string]string{
			"Content-Security-Policy": policy,
			"Cache-Control":           "no-store", "Referrer-Policy": referrer, "X-Frame-Options": "DENY",
			"X-Content-Type-Options": "nosniff", "Cross-Origin-Resource-Policy": "same-origin", "Cross-Origin-Opener-Policy": "same-origin",
		} {
			if got := res.Header.Get(header); got != want {
				t.Errorf("%s: %s = %q, want %q", name, header, got, want)
			}
		}
	}
}

// htmx runs no code or script from markup, asks no other server, and stores no page. It
// settles no style attribute, which the Content-Security-Policy would refuse. The Recovery
// screen is a separate page and carries the same settings.
func TestHtmxSettings(t *testing.T) {
	t.Parallel()
	r := start(t)
	cookie := r.signIn()
	app := body(t, r.send(http.MethodGet, "/leads", func(q *http.Request) { q.AddCookie(cookie) }))
	rec := startRecovery(t, screens.Recovery{Kind: screens.RecoveryDefaultConflict, Home: t.TempDir(), Path: t.TempDir()})
	_, _, recovery := rec.signedRecovery(t)
	want := map[string]any{
		"historyCacheSize": 0.0, "refreshOnHistoryMiss": true, "allowEval": false,
		"allowScriptTags": false, "includeIndicatorStyles": false, "selfRequestsOnly": true,
		"attributesToSettle": []any{"class", "width", "height"},
	}
	for name, page := range map[string]string{"app": app, "recovery": recovery} {
		match := regexp.MustCompile(`<meta name="htmx-config" content='([^']*)'>`).FindStringSubmatch(page)
		if match == nil {
			t.Fatalf("the %s page has no htmx-config", name)
		}
		var got map[string]any
		if err := json.Unmarshal([]byte(match[1]), &got); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("%s htmx-config = %v, want %v", name, got, want)
		}
	}
}

// A form can be sent while the page still loads, before htmx would take it. The script that
// holds it back must be in place first, so it is not deferred.
func TestEveryPageHoldsBackAnEarlySubmit(t *testing.T) {
	t.Parallel()
	r := start(t)
	cookie := r.signIn()
	app := body(t, r.send(http.MethodGet, "/leads", func(q *http.Request) { q.AddCookie(cookie) }))
	rec := startRecovery(t, screens.Recovery{Kind: screens.RecoveryDefaultConflict, Home: t.TempDir(), Path: t.TempDir()})
	_, _, recovery := rec.signedRecovery(t)
	for name, page := range map[string]string{"app": app, "recovery": recovery} {
		head, _, _ := strings.Cut(page, "</head>")
		if !regexp.MustCompile(`<script src="[^"]*/static/submit-guard\.js"></script>`).MatchString(head) {
			t.Errorf("the head of the %s page does not load submit-guard.js at once", name)
		}
	}
}

// Text from the Workspace is text on the page, whatever it holds.
func TestWorkspaceTextIsEscaped(t *testing.T) {
	testenv.SkipOnWindows(t, "Windows allows no file name holding a quote or angle bracket")
	t.Parallel()
	root := filepath.Join(t.TempDir(), `<img src=x onerror=alert(1)>"'&`)
	testenv.PrepareImportedFixture(t, root, fixture)
	r := startIn(t, root)
	cookie := r.signIn()
	page := body(t, r.send(http.MethodGet, "/settings", func(q *http.Request) { q.AddCookie(cookie) }))
	if strings.Contains(page, "<img") || !strings.Contains(page, "&lt;img src=x onerror=alert(1)&gt;") {
		t.Error("the Workspace's path is drawn as markup")
	}
}

func TestNavAndEmbeddedFiles(t *testing.T) {
	t.Parallel()
	r := start(t)
	cookie := r.signIn()
	get := func(target string) (int, string) {
		res := r.send(http.MethodGet, target, func(q *http.Request) { q.AddCookie(cookie) })
		return res.StatusCode, body(t, res)
	}
	if res := r.send(http.MethodGet, "/", func(q *http.Request) { q.AddCookie(cookie) }); res.Header.Get("Location") != r.base+"/today" {
		t.Errorf("/ goes to %q, want /today under this run's path", res.Header.Get("Location"))
	}
	checkedAssets := make(map[string]bool)
	for _, s := range screenRoutes {
		status, page := get(s.path)
		if status != http.StatusOK || !strings.Contains(page, "<h1>"+s.name+"</h1>") {
			t.Errorf("%s: status %d, or no heading", s.name, status)
		}
		// An open list's own link is empty: the address it is on, filters and all.
		current := regexp.MustCompile(`href="(?:` + r.base + s.path + `)?" aria-current="page"`)
		// The masthead marks the screen; the Settings directory marks its group too, so
		// count within the masthead and More panel only.
		nav := between(t, page, "<header", "<main")
		if strings.Count(nav, `aria-current="page"`) != 1 || !current.MatchString(nav) {
			t.Errorf("%s: the nav does not mark only this screen as current", s.name)
		}
		for _, other := range screenRoutes {
			// A link may carry what the screen it goes to was left showing.
			link := regexp.MustCompile(`href="` + r.base + other.path + `(?:\?[^"]*)?"`)
			if !link.MatchString(page) && (other != s || !current.MatchString(page)) {
				t.Errorf("%s: the nav has no link to %s", s.name, other.name)
			}
		}
		// A job ad's link is followed only when the Owner clicks it; nothing loads it.
		ad := regexp.MustCompile(`<a class="link" href="https?://[^"]*" target="_blank" rel="noopener noreferrer">Job ad</a>`)
		if strings.Contains(ad.ReplaceAllString(page, ""), "//") {
			t.Errorf("%s: the page names an address on another host", s.name)
		}
		for _, link := range regexp.MustCompile(`(?:href|src|hx-[a-z]+|data-events)="(/[^"]*)"`).FindAllStringSubmatch(page, -1) {
			if !strings.HasPrefix(link[1], r.base+"/") {
				t.Errorf("%s: %q is written by hand; build it with path", s.name, link[1])
			}
			asset := strings.TrimPrefix(link[1], r.base)
			if strings.HasPrefix(asset, "/static/") && !checkedAssets[asset] {
				checkedAssets[asset] = true
				if status, content := get(asset); status != http.StatusOK || content == "" {
					t.Errorf("%s links to missing or empty asset %s (HTTP %d)", s.name, asset, status)
				}
			}
		}
		// The policy allows no inline script or style, so a page must not rely on one.
		if found := regexp.MustCompile(`(?i)<[^>]*\s(style|on[a-z]+)\s*=|<style|<script>|javascript:`).FindString(page); found != "" {
			t.Errorf("%s: inline script or style: %s", s.name, found)
		}
	}
	if status, js := get("/static/htmx.min.js"); status != http.StatusOK || !strings.Contains(js, `version:"2.0.11"`) {
		t.Errorf("htmx: status %d, or not version 2.0.11", status)
	}
	if status, _ := get("/static/shell.js"); status != http.StatusOK {
		t.Errorf("shell.js: status %d, want 200", status)
	}
	status, css := get("/static/app.css")
	// Only the bundled, same-origin typefaces may be loaded from CSS.
	for _, weight := range []string{"400", "600", "700"} {
		font := "fonts/HankenGrotesk-" + weight + "-normal.ttf"
		if code, body := get("/static/" + font); code != http.StatusOK || len(body) == 0 {
			t.Errorf("missing embedded font %s", font)
		}
		src := "url('" + font + "')"
		if strings.Count(css, src) != 1 {
			t.Errorf("expected one reference to %s", font)
		}
		css = strings.ReplaceAll(css, src, "")
	}
	if status != http.StatusOK || !strings.Contains(css, "prefers-color-scheme: dark") || strings.Contains(css, "url(") || strings.Contains(css, "@import") {
		t.Errorf("app.css: status %d, or not both themes, or it loads another file", status)
	}
	defined := regexp.MustCompile(`(?m)(?:^|[{;])\s*(--[\w-]+):`).FindAllStringSubmatch(css, -1)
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

var cachedBuild = sync.OnceValues(func() (string, error) {
	dir, err := os.MkdirTemp("", "rolecall-web-testbin-*")
	if err != nil {
		return "", err
	}
	testenv.RegisterCleanup(func() { _ = os.RemoveAll(dir) })
	binary := filepath.Join(dir, testenv.Exe("rolecall"))
	args := append(append([]string{"build"}, testenv.BuildTagArgs()...), "-o", binary, "../../../../cmd/rolecall")
	if out, err := exec.Command("go", args...).CombinedOutput(); err != nil {
		return "", fmt.Errorf("build: %s %w", out, err)
	}
	return binary, nil
})

// build compiles the command once per test binary for the tests that run it.
func build(t *testing.T) string {
	t.Helper()
	binary, err := cachedBuild()
	if err != nil {
		t.Fatal(err)
	}
	return binary
}

// serving is one running `rolecall --browser`. openers is the folder that stands in for PATH,
// so the test says what opening a browser does; temp is where private files go.
type serving struct {
	t      *testing.T
	cmd    *exec.Cmd
	link   string
	stdout bytes.Buffer
	read   chan struct{} // closed when all of stdout is in
	temp   string
}

func serve(t *testing.T, binary, openers string, args ...string) *serving {
	t.Helper()
	return serveWithStderr(t, binary, openers, nil, args...)
}

func serveWithStderr(t *testing.T, binary, openers string, stderr *os.File, args ...string) *serving {
	t.Helper()
	s := &serving{t: t, read: make(chan struct{}), temp: t.TempDir()}
	s.cmd = exec.Command(binary, append([]string{"--browser", "--dir", restartWorkspace(t)}, args...)...)
	s.cmd.Env = append(os.Environ(), "HOME="+t.TempDir(), "USERPROFILE="+t.TempDir(), "PATH="+openers, "TMPDIR="+s.temp)
	if stderr != nil {
		s.cmd.Stderr = stderr
	}
	stdout, err := s.cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.cmd.Process.Kill() })
	lines := bufio.NewReader(stdout)
	first, err := lines.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	s.stdout.WriteString(first)
	go func() {
		defer close(s.read)
		_, _ = io.Copy(&s.stdout, lines)
	}()
	s.link = regexp.MustCompile(`http://127\.0\.0\.1:\d+/\w+/\?t=\w+`).FindString(first)
	if s.link == "" {
		t.Fatal("the first line has no link")
	}
	return s
}

// end stops the command with a signal, and fails unless it exits cleanly and leaves no
// private file behind.
func (s *serving) end(signal os.Signal) {
	s.t.Helper()
	if err := s.cmd.Process.Signal(signal); err != nil {
		s.t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() {
		<-s.read
		done <- s.cmd.Wait()
	}()
	select {
	case err := <-done:
		if err != nil {
			s.t.Errorf("%v: %v, want a clean exit", signal, err)
		}
	case <-time.After(15 * time.Second):
		s.t.Fatalf("still running 15 seconds after %v", signal)
	}
	if left, err := os.ReadDir(s.temp); err != nil || len(left) != 0 {
		s.t.Errorf("%v left %v behind (%v)", signal, left, err)
	}
}

// opener is a folder with a script under every name the command opens a browser with.
func opener(t *testing.T, script string) string {
	t.Helper()
	folder := t.TempDir()
	for _, name := range []string{"xdg-open", "open", "wslview"} {
		if err := os.WriteFile(filepath.Join(folder, name), []byte("#!/bin/sh\n"+script+"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	return folder
}

// recorder is an opener that writes every argument it is given to the returned file.
func recorder(t *testing.T) (folder, given string) {
	t.Helper()
	given = filepath.Join(t.TempDir(), "given")
	return opener(t, "printf '%s\\n' \"$@\" > '"+given+".part' && /bin/mv '"+given+".part' '"+given+"'"), given
}

func waitForFile(t *testing.T, path string) string {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(10 * time.Millisecond) {
		if content, err := os.ReadFile(path); err == nil {
			return string(content)
		}
	}
	t.Fatal("the browser was not opened within 10 seconds")
	return ""
}

// status signs in with a link and gives the answer's status.
func status(t *testing.T, link string) int {
	t.Helper()
	client := &http.Client{Timeout: 10 * time.Second}
	res, err := client.Get(link)
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	return res.StatusCode
}

// readTime is the longest a started program may take to say something, on a slow computer too.
const readTime = 30 * time.Second

// readUntil reads what a program writes, line by line, up to the first line that holds want.
// Rolecall may first report a slow import. It returns every line it read, and an error if the
// program stopped writing or wait passed first. After wait it leaves the reading to end with
// from, which the caller closes.
func readUntil(from io.Reader, want string, wait time.Duration) ([]string, error) {
	lines, ended := make(chan string), make(chan error, 1)
	done := make(chan struct{})
	defer close(done)
	go func() {
		scanner := bufio.NewScanner(from)
		for scanner.Scan() {
			select {
			case lines <- scanner.Text():
			case <-done:
				return
			}
		}
		ended <- scanner.Err()
	}()
	var said []string
	late := time.After(wait)
	for {
		select {
		case line := <-lines:
			said = append(said, line)
			if strings.Contains(line, want) {
				return said, nil
			}
		case err := <-ended:
			return said, errors.Join(fmt.Errorf("the program stopped writing before it said %q", want), err)
		case <-late:
			return said, fmt.Errorf("the program did not say %q within %s", want, wait)
		}
	}
}

func TestReadUntilPassesASlowImportsProgress(t *testing.T) {
	t.Parallel()
	const (
		progress = "Importing this Workspace into rolecall.sqlite. This happens once.\nCopying its files…\nImported 1 of 2 Applications\n"
		wanted   = "Could not open a browser"
	)
	said, err := readUntil(strings.NewReader(progress+wanted+": open the link above yourself.\n"), wanted, readTime)
	if err != nil || len(said) != 4 || !strings.HasPrefix(said[3], wanted) {
		t.Errorf("after the progress lines: %q, %v", said, err)
	}
	if said, err := readUntil(strings.NewReader(progress), wanted, readTime); err == nil || len(said) != 3 {
		t.Errorf("a program that stopped writing: %q, %v", said, err)
	}
	silent, writer := io.Pipe()
	defer writer.Close()
	if said, err := readUntil(silent, wanted, 10*time.Millisecond); err == nil || len(said) != 0 {
		t.Errorf("a program that says nothing: %q, %v", said, err)
	}
}

const useTheLink = "open the link above yourself"

// The command itself: a real listener, the printed link, the browser program and the
// signals that stop it.
func TestServeCommand(t *testing.T) {
	testenv.SkipOnWindows(t, "Windows has no Unix signals to stop the command with, and the browser stand-ins are shell scripts (desktop features are #509)")
	t.Parallel()
	binary := build(t)
	t.Run("opens the browser", func(t *testing.T) {
		openers, given := recorder(t)
		s := serve(t, binary, openers)
		argument := strings.TrimSuffix(waitForFile(t, given), "\n")
		// Every user of the machine can read this, so it must hold no address.
		if filepath.Dir(filepath.Dir(argument)) != s.temp || strings.Contains(argument, "\n") {
			t.Fatal("the browser program was not given one private file alone")
		}
		own := readBrowserFile(t, argument)
		if own.Host != parse(t, s.link).Host || own.String() == s.link {
			t.Fatal("the file does not hold its own link to this server")
		}
		if got := status(t, s.link); got != http.StatusOK {
			t.Errorf("printed link: status %d, want 200", got)
		}
		if got := status(t, own.String()); got != http.StatusOK {
			t.Errorf("browser link: status %d, want 200", got)
		}
		if !gone(argument) {
			t.Error("the file is still there after its link was used")
		}
		s.end(syscall.SIGINT)
		if !strings.Contains(s.stdout.String(), useTheLink) {
			t.Error("nothing says to use the link when the browser shows nothing")
		}
	})
	// The file goes even if no browser ever used it.
	for _, signal := range []syscall.Signal{syscall.SIGINT, syscall.SIGTERM, syscall.SIGHUP} {
		t.Run("unused file, "+signal.String(), func(t *testing.T) {
			openers, given := recorder(t)
			s := serve(t, binary, openers)
			if gone(strings.TrimSuffix(waitForFile(t, given), "\n")) {
				t.Error("the file went before it was used")
			}
			s.end(signal)
		})
	}
	t.Run("--no-open", func(t *testing.T) {
		openers, given := recorder(t)
		s := serve(t, binary, openers, "--no-open")
		if got := status(t, s.link); got != http.StatusOK {
			t.Errorf("printed link: status %d, want 200", got)
		}
		s.end(syscall.SIGINT)
		if !gone(given) || strings.Contains(s.stdout.String(), useTheLink) {
			t.Error("--no-open opened a browser, or wrote about one")
		}
	})
	// An error is copied into bug reports, so it holds no link.
	for name, openers := range map[string]string{"no browser program": t.TempDir(), "browser program fails": opener(t, "echo \"$@\"; exit 3")} {
		t.Run(name, func(t *testing.T) {
			reported, report, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer reported.Close()
			s := serveWithStderr(t, binary, openers, report)
			report.Close()
			// A slow import reports its progress first.
			said, err := readUntil(reported, "Could not open a browser", readTime)
			if err != nil {
				t.Fatalf("%v; stderr = %q", err, said)
			}
			if !strings.Contains(said[len(said)-1], "link above") {
				t.Errorf("stderr = %q, want it to point at the printed link", said)
			}
			for _, line := range said {
				if strings.Contains(line, "http") || strings.Contains(line, "t=") || strings.Contains(line, parse(t, s.link).Query().Get("t")) {
					t.Error("the error shows a link")
				}
			}
			s.end(syscall.SIGINT)
		})
	}
}

// A page can still send a request as the app closes. Its Owner is told why nothing happened.
func TestARequestWhileClosingSaysSo(t *testing.T) {
	t.Parallel()
	r := start(t)
	s := signed{r, r.signIn()}
	token := pageToken.FindStringSubmatch(s.get("/leads", ""))
	if token == nil {
		t.Fatal("the page holds no token")
	}
	r.server.Close()
	res := r.send(http.MethodPost, "/settings/track/add", func(q *http.Request) {
		q.AddCookie(s.cookie)
		q.Header.Set("Origin", "http://"+r.host)
		q.Header.Set(tokenHeader, token[1])
	})
	if text := body(t, res); res.StatusCode != http.StatusServiceUnavailable || !strings.Contains(text, "Rolecall is closing, so nothing was changed") {
		t.Errorf("status %d, %q; want 503 and that Rolecall is closing", res.StatusCode, text)
	}
}
