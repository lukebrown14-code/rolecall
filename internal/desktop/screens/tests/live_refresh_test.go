package screens_test

import (
	"bufio"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// live is one running server over a temp copy of the fixture Workspace, driven through its
// real listener: an SSE stream cannot be read from an httptest recorder.
type live struct {
	t      *testing.T
	root   string
	server *screens.Server
	origin string
	base   string // origin and this run's random path
	client *http.Client
	stop   func() error // ends the run as Ctrl+C does, and returns what Serve returned
}

func startLive(t *testing.T) *live {
	t.Helper()
	root := t.TempDir()
	if err := testenv.PrepareSQLiteFixture(root, fixture); err != nil {
		t.Fatal(err)
	}
	workspace, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = workspace.Close() })
	return startLiveWithStore(t, workspace)
}

func startLiveWithStore(t *testing.T, workspace *store.Store, options ...screens.Option) *live {
	t.Helper()
	root := workspace.Root()
	// Short windows keep the tests quick; production uses the defaults.
	options = append([]screens.Option{screens.WithWatchWindow(20 * time.Millisecond), screens.WithKeepAlive(20 * time.Millisecond)}, options...)
	server, err := screens.Listen(workspace, options...)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	served := make(chan error, 1)
	go func() { served <- server.Serve(ctx) }()
	stop := sync.OnceValue(func() error {
		cancel()
		return <-served
	})
	t.Cleanup(func() { _ = stop() })
	link := parse(t, server.URL())
	jar, err := cookiejar.New(nil)
	if err != nil {
		t.Fatal(err)
	}
	client := &http.Client{Jar: jar}
	res, err := client.Get(server.URL())
	if err != nil {
		t.Fatal(err)
	}
	res.Body.Close()
	if res.StatusCode != http.StatusOK {
		t.Fatalf("sign in: status %d, want 200", res.StatusCode)
	}
	origin := "http://" + link.Host
	return &live{t: t, root: root, server: server, origin: origin, base: origin + strings.TrimSuffix(link.Path, "/"), client: client, stop: stop}
}

func (l *live) get(target string) *http.Response {
	l.t.Helper()
	res, err := l.client.Get(l.base + target)
	if err != nil {
		l.t.Fatal(err)
	}
	return res
}

func (l *live) post(target, token string) *http.Response {
	l.t.Helper()
	req, err := http.NewRequest(http.MethodPost, l.base+target, nil)
	if err != nil {
		l.t.Fatal(err)
	}
	req.Header.Set("Origin", l.origin)
	req.Header.Set(tokenHeader, token)
	res, err := l.client.Do(req)
	if err != nil {
		l.t.Fatal(err)
	}
	return res
}

// sseEvent is one event off a stream: a named event, or a "comment" line (a keep-alive).
type sseEvent struct {
	name string
	data string
}

// sse reads one /events stream into a channel, so a test never blocks on a read that may
// not come; the body closing at cleanup ends the reader.
type sse struct {
	t      *testing.T
	events chan sseEvent
	body   io.ReadCloser
	err    error // how the stream ended, once events is closed; nil when the server ended it
}

func (l *live) stream() *sse { return l.streamSince("") }

// streamSince connects as a page that shows version does.
func (l *live) streamSince(version string) *sse {
	l.t.Helper()
	res, err := l.client.Get(l.base + "/events?since=" + url.QueryEscape(version))
	if err != nil {
		l.t.Fatal(err)
	}
	if res.StatusCode != http.StatusOK {
		l.t.Fatalf("GET /events: status %d, want 200", res.StatusCode)
	}
	if ct := res.Header.Get("Content-Type"); !strings.HasPrefix(ct, "text/event-stream") {
		l.t.Fatalf("GET /events: Content-Type %q, want text/event-stream", ct)
	}
	// The stream sits behind the same checks as every page.
	if csp := res.Header.Get("Content-Security-Policy"); !strings.Contains(csp, "default-src 'none'") {
		l.t.Fatalf("GET /events: CSP %q is not the page policy", csp)
	}
	s := &sse{t: l.t, events: make(chan sseEvent, 64), body: res.Body}
	go s.read()
	l.t.Cleanup(func() { res.Body.Close() })
	return s
}

// read parses the SSE wire format: a blank line ends an event, a leading ":" is a comment
// (the connection notice and the keep-alives), and data lines are joined.
func (s *sse) read() {
	defer close(s.events)
	scanner := bufio.NewScanner(s.body)
	var name string
	var data []string
	flush := func() {
		if name != "" || len(data) > 0 {
			s.events <- sseEvent{name: name, data: strings.Join(data, "\n")}
		}
		name, data = "", nil
	}
	for scanner.Scan() {
		line := scanner.Text()
		switch {
		case line == "":
			flush()
		case strings.HasPrefix(line, ":"):
			s.events <- sseEvent{name: "comment", data: strings.TrimSpace(strings.TrimPrefix(line, ":"))}
		case strings.HasPrefix(line, "event:"):
			name = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		case strings.HasPrefix(line, "data:"):
			data = append(data, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		}
	}
	s.err = scanner.Err()
}

// waitFor returns the next event matching want, within a generous deadline.
func (s *sse) waitFor(what string, want func(sseEvent) bool) sseEvent {
	s.t.Helper()
	deadline := time.After(10 * time.Second)
	for {
		select {
		case e, ok := <-s.events:
			if !ok {
				s.t.Fatalf("the stream closed before %s", what)
			}
			if want(e) {
				return e
			}
		case <-deadline:
			s.t.Fatalf("no %s within 10s", what)
		}
	}
}

func (s *sse) next(name string) sseEvent {
	s.t.Helper()
	return s.waitFor("a "+name+" event", func(e sseEvent) bool { return e.name == name })
}

// applications reads the Application ids a changed event carries.
func applications(t *testing.T, e sseEvent) []string {
	t.Helper()
	var payload struct {
		Applications []string `json:"applications"`
	}
	if err := json.Unmarshal([]byte(e.data), &payload); err != nil {
		t.Fatalf("changed event data %q: %v", e.data, err)
	}
	return payload.Applications
}

// liveMeta is fictional data for a new Application.
const liveMeta = "schema: 1\ntitle: Live Refresh Role\ncompany: Testco Fictional\ntrack: SWE\n" +
	"status_log:\n  - {status: Lead, at: 2026-10-01T01:00:00Z}\n"

func writeApplication(t *testing.T, root, id string) {
	t.Helper()
	dir := filepath.Join(root, "jobs", filepath.FromSlash(id))
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "meta.yml"), []byte(liveMeta), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The required end-to-end test: a meta.yml written in a temp Workspace arrives as a
// changed event naming its Application, with no file contents in it.
func TestEventsStreamsAMetaYmlWrite(t *testing.T) {
	t.Parallel()
	l := startLive(t)
	stream := l.stream()
	stream.next("refresh") // a fresh page is told to refresh everything first

	writeApplication(t, l.root, "SWE/live-new")

	got := stream.next("changed")
	if ids := applications(t, got); !slices.Contains(ids, "SWE/live-new") {
		t.Fatalf("changed event names %v, want SWE/live-new", ids)
	}
	if strings.Contains(got.data, "Live Refresh Role") {
		t.Fatalf("the event carries file contents: %q", got.data)
	}
}

// A document write counts as a change to its Application.
func TestEventsCountADocumentWriteAsItsApplication(t *testing.T) {
	t.Parallel()
	l := startLive(t)
	stream := l.stream()
	stream.next("refresh")

	resume := filepath.Join(l.root, "jobs", "SWE", "fern", "resume.md")
	if err := os.WriteFile(resume, []byte("# Fictional resume body\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	got := stream.next("changed")
	if ids := applications(t, got); !slices.Contains(ids, "SWE/fern") {
		t.Fatalf("changed event names %v, want SWE/fern", ids)
	}
	if strings.Contains(got.data, "Fictional resume body") {
		t.Fatalf("the event carries file contents: %q", got.data)
	}
}

// A removed Application is reported too, so a page can drop its row: the id comes from the
// watched path, not from a file that is now gone.
func TestEventsReportARemovedApplication(t *testing.T) {
	t.Parallel()
	l := startLive(t)
	stream := l.stream()
	stream.next("refresh")

	if err := os.RemoveAll(filepath.Join(l.root, "jobs", "SWE", "orbit")); err != nil {
		t.Fatal(err)
	}

	got := stream.next("changed")
	if ids := applications(t, got); !slices.Contains(ids, "SWE/orbit") {
		t.Fatalf("changed event names %v, want SWE/orbit", ids)
	}
}

// One watcher, fanned out: two open pages both see the change; neither steals it.
func TestEventsFanOutToEveryPage(t *testing.T) {
	t.Parallel()
	l := startLive(t)
	a, b := l.stream(), l.stream()
	a.next("refresh")
	b.next("refresh")

	writeApplication(t, l.root, "SWE/live-both")

	for _, stream := range []*sse{a, b} {
		if ids := applications(t, stream.next("changed")); !slices.Contains(ids, "SWE/live-both") {
			t.Fatalf("a page saw %v, want SWE/live-both", ids)
		}
	}
}

// A page that connects (or reconnects) is told to refresh everything before any change.
func TestEventsRefreshOnEveryConnect(t *testing.T) {
	t.Parallel()
	l := startLive(t)
	l.stream().next("refresh")
	// A second connection stands in for a reconnect: it must not wait for a change.
	l.stream().next("refresh")
}

// pageVersion is the version of the Workspace a page was read at.
var pageVersion = regexp.MustCompile(`data-version="([^"]*)"`)

// A page that already shows the Workspace as it is does not fetch it all again when it
// connects; one that a change has overtaken does.
func TestEventsRefreshOnlyAPageThatIsBehind(t *testing.T) {
	t.Parallel()
	l := startLive(t)
	page := body(t, l.get("/leads"))
	version := pageVersion.FindStringSubmatch(page)
	if version == nil || version[1] == "" {
		t.Fatal("the page names no version")
	}
	first := func(s *sse) string {
		return s.waitFor("an event", func(e sseEvent) bool { return e.name != "comment" }).name
	}
	current := l.streamSince(version[1])
	if got := first(current); got != "reminders" {
		t.Fatalf("a current page is first sent %q, want its reminders alone", got)
	}
	writeApplication(t, l.root, "SWE/live-behind")
	current.next("changed") // a page that connected without a refresh still hears of changes
	if got := first(l.streamSince(version[1])); got != "refresh" {
		t.Fatalf("a page read before a change is first sent %q, want a refresh", got)
	}

	// A POST may change what no event reports.
	page = body(t, l.get("/leads"))
	version = pageVersion.FindStringSubmatch(page)
	l.post("/move/dismiss", pageToken.FindStringSubmatch(page)[1]).Body.Close()
	if got := first(l.streamSince(version[1])); got != "refresh" {
		t.Fatalf("a page read before a POST is first sent %q, want a refresh", got)
	}
}

// An idle stream is held open with a keep-alive comment, inside its own write deadline.
func TestEventsKeepAlive(t *testing.T) {
	t.Parallel()
	l := startLive(t)
	stream := l.stream()
	stream.waitFor("a keep-alive comment", func(e sseEvent) bool {
		return e.name == "comment" && e.data == "keep-alive"
	})
}

// Rescan (POST /rescan) reloads the page that pressed it and tells every other open page
// to refresh everything.
func TestRescanRefreshesEveryPage(t *testing.T) {
	t.Parallel()
	l := startLive(t)
	stream := l.stream()
	stream.next("refresh")

	page := body(t, l.get("/leads"))
	match := pageToken.FindStringSubmatch(page)
	if match == nil {
		t.Fatal("the page gives htmx no token to send")
	}
	res := l.post("/rescan", match[1])
	if res.StatusCode != http.StatusNoContent || res.Header.Get("HX-Refresh") != "true" {
		t.Fatalf("rescan: status %d, HX-Refresh %q; want 204 and a full reload", res.StatusCode, res.Header.Get("HX-Refresh"))
	}
	stream.next("refresh")
}

// The shell wires the mechanism: our own EventSource client on every page, and the Rescan
// control, with no inline script and the CSP untouched.
func TestShellCarriesLiveRefresh(t *testing.T) {
	t.Parallel()
	l := startLive(t)
	page := body(t, l.get("/profile"))
	path := strings.TrimPrefix(l.base, l.origin)
	for _, want := range []string{`src="` + path + `/static/live-refresh.js" data-events="` + path + `/events"`, `hx-post="` + path + `/rescan"`} {
		if !strings.Contains(page, want) {
			t.Errorf("the shell lacks %q", want)
		}
	}
	if strings.Contains(page, "<script>") || strings.Contains(page, "onclick=") {
		t.Error("the shell carries inline script")
	}
	js := body(t, l.get("/static/live-refresh.js"))
	for _, want := range []string{"EventSource", "htmx.trigger", "data-rolecall-app", "data-rolecall-apps", "rolecall:refresh"} {
		if !strings.Contains(js, want) {
			t.Errorf("live-refresh.js lacks %q", want)
		}
	}
}

// The stream is refused before it opens, like every page.
func TestEventsNeedsASession(t *testing.T) {
	t.Parallel()
	r := start(t)
	// If it did open, the request ending would end it.
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	res := r.send(http.MethodGet, "/events", func(q *http.Request) { *q = *q.WithContext(ctx) })
	if res.StatusCode != http.StatusUnauthorized || strings.Contains(body(t, res), "event:") {
		t.Errorf("status %d, want 401 and no event", res.StatusCode)
	}
}

// Stopping ends each stream itself. If it did not, Shutdown would wait for the page, then
// cut the connection, which the page sees as an unexpected end.
func TestStoppingEndsOpenStreams(t *testing.T) {
	t.Parallel()
	l := startLive(t)
	stream := l.stream()
	stream.next("refresh")
	if err := l.stop(); err != nil {
		t.Errorf("Serve returned %v, want a clean stop", err)
	}
	deadline := time.After(10 * time.Second)
	for {
		select {
		case _, open := <-stream.events:
			if open {
				continue
			}
			if stream.err != nil {
				t.Errorf("the stream was cut off (%v), want it ended by the server", stream.err)
			}
			return
		case <-deadline:
			t.Fatal("the stream is still open after Serve returned")
		}
	}
}

// Any server on 127.0.0.1 can fill the browser's cookies for this host, and the browser
// sends them all here. Chromium keeps at most 180 for one host, of 4 KB each.
func TestPlantedCookiesDoNotLockTheOwnerOut(t *testing.T) {
	t.Parallel()
	l := startLive(t)
	const cookies, size = 180, 4096
	planted := strings.Repeat("; x="+strings.Repeat("x", size-len("x=")), cookies)
	for name, link := range map[string]string{"the printed link": l.server.URL(), "a page": l.base + "/leads"} {
		req, err := http.NewRequest(http.MethodGet, link, nil)
		if err != nil {
			t.Fatal(err)
		}
		session := l.client.Jar.Cookies(req.URL)
		if len(session) != 1 {
			t.Fatalf("the browser holds %d cookies for %s, want the session's", len(session), name)
		}
		req.Header.Set("Cookie", session[0].String()+planted)
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.StatusCode != http.StatusOK {
			t.Errorf("%s: status %d, want 200", name, res.StatusCode)
		}
	}
}

// visibilityScript runs live-refresh.js against a stand-in page that is shown and hidden, and
// prints how many streams are open after each step.
const visibilityScript = `
const open = new Set(), listeners = {}, steps = [];
let refreshed = 0;
const onWindow = {};
global.window = { EventSource: true, htmx: { trigger() { refreshed++; } }, addEventListener: (name, f) => { onWindow[name] = f; } };
let now = 0;
Date.now = () => now;
global.EventSource = class {
  constructor(address) { this.address = address; this.on = {}; open.add(this); }
  addEventListener(name, f) { this.on[name] = f; }
  close() { open.delete(this); }
};
global.document = {
  hidden: true,
  currentScript: { getAttribute: (name) => ({ "data-events": "/RANDOM/events", "data-version": "v1" })[name] },
  addEventListener: (name, f) => { listeners[name] = f; },
  querySelectorAll: () => [{}],
};
const step = () => steps.push(open.size);
require(process.argv[1]);
step();
for (const hidden of [false, false, true, true, false]) {
  document.hidden = hidden;
  listeners.visibilitychange();
  step();
}
let [source] = open;
const first = source.address;
source.on.refresh({ lastEventId: "v2" });
console.log(steps.join(" "), first, refreshed);
const reopen = (hiddenFor) => {
  document.hidden = true;
  listeners.visibilitychange();
  now += hiddenFor;
  document.hidden = false;
  listeners.visibilitychange();
  [source] = open;
  console.log(source.address);
};
reopen(1000);
reopen(61 * 1000);
// A refresh that was turned down for a draft leaves the page behind.
onWindow["htmx:beforeSwap"]({ type: "htmx:beforeSwap", detail: { shouldSwap: false, requestConfig: { triggeringEvent: { type: "rolecall:refresh" } } } });
reopen(1000);
`

// A browser allows about six connections to one server, so a hidden tab holds none, and a
// tab that shows again opens one, naming the version it shows if it can still be trusted. CI runs no browser (ADR-0012), so this
// runs the script itself, where Node happens to be installed.
func TestOnlyAShowingTabHoldsAStream(t *testing.T) {
	t.Parallel()
	js, err := os.ReadFile("../static/live-refresh.js")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"visibilitychange", "document.hidden", "source.close()"} {
		if !strings.Contains(string(js), want) {
			t.Errorf("live-refresh.js lacks %q", want)
		}
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Skip("node is not installed")
	}
	script, err := filepath.Abs("../static/live-refresh.js")
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command(node, "-e", visibilityScript, script).CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	// Loaded hidden, shown, still shown, hidden, still hidden, shown.
	if got, want := strings.TrimSpace(string(out)), "0 1 1 0 0 1 /RANDOM/events?since=v1 1\n"+
		"/RANDOM/events?since=v2\n/RANDOM/events?since=\n/RANDOM/events?since="; got != want {
		t.Errorf("streams open after each step, address, refreshes = %q, want %q", got, want)
	}
}

// A page that stops half way through sending a form is making no change yet, so it does not
// hold up the end of the run. Nor does an open live-refresh stream.
func TestStoppingDoesNotWaitForAStuckPage(t *testing.T) {
	t.Parallel()
	l := startLive(t)
	page := l.get("/leads")
	text := body(t, page)
	page.Body.Close()
	token := pageToken.FindStringSubmatch(text)
	if token == nil {
		t.Fatal("the page holds no token")
	}
	stream := l.get("/events")
	defer stream.Body.Close()

	form, sending := io.Pipe()
	defer sending.Close()
	req, err := http.NewRequest(http.MethodPost, l.base+"/settings/track/add", form)
	if err != nil {
		t.Fatal(err)
	}
	req.ContentLength = 100
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", l.origin)
	req.Header.Set(tokenHeader, token[1])
	answered := make(chan struct{})
	go func() {
		defer close(answered)
		if res, err := l.client.Do(req); err == nil {
			res.Body.Close()
		}
	}()
	if _, err := io.WriteString(sending, "name="); err != nil {
		t.Fatal(err)
	}
	time.Sleep(200 * time.Millisecond) // the server starts to read the form
	started := time.Now()
	if err := l.stop(); err != nil {
		t.Errorf("stop: %v", err)
	}
	if took := time.Since(started); took > 15*time.Second {
		t.Errorf("stopping took %v", took)
	}
	_ = sending.CloseWithError(io.ErrUnexpectedEOF)
	<-answered
}

// Another program keeps the lock past the time a save waits for it, and the run ends
// meanwhile. The page is still told that its change was not made.
func TestStoppingAnswersASaveThatWaitsInVain(t *testing.T) {
	testenv.SkipOnWindows(t, "Windows has no Workspace lock yet (#503)")
	t.Parallel()
	l := startLive(t)
	token := pageToken.FindStringSubmatch(body(t, l.get("/leads")))
	if token == nil {
		t.Fatal("the page holds no token")
	}
	// On macOS the Workspace's file watcher keeps every file open, the lock file too. That is no
	// writer, and here it is the same on each system.
	watched, err := os.Open(filepath.Join(l.root, ".rolecall-lock"))
	if err != nil {
		t.Fatal(err)
	}
	defer watched.Close()
	other := another(t, l.root)
	held, release, released := make(chan struct{}), make(chan struct{}), make(chan error, 1)
	go func() {
		released <- other.Exclusively(context.Background(), func(*store.Store) error {
			close(held)
			<-release
			return nil
		})
	}()
	<-held
	defer func() {
		close(release)
		<-released
	}()

	req, err := http.NewRequest(http.MethodPost, l.base+"/settings/track/add", strings.NewReader("name=Robotics"))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("Origin", l.origin)
	req.Header.Set(tokenHeader, token[1])
	type answer struct {
		text string
		err  error
	}
	answered := make(chan answer, 1)
	go func() {
		res, err := l.client.Do(req)
		if err != nil {
			answered <- answer{err: err}
			return
		}
		defer res.Body.Close()
		text, err := io.ReadAll(res.Body)
		answered <- answer{string(text), err}
	}()
	awaitLockWaiters(t, l.root, 2)
	if err := l.stop(); err != nil {
		t.Errorf("stop: %v", err)
	}
	if got := <-answered; got.err != nil || !strings.Contains(got.text, "this change was not made") {
		t.Errorf("the page got %q, %v; want to hear that the change was not made", got.text, got.err)
	}
}
