package mcp_test

// check_listings, the tool that replaced `rules.py recheck`. Every page is served from
// memory, or refused by the real guard before it connects, so no test reaches the network.

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

type listingResult struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Company string `json:"company"`
	State   string `json:"state"`
	Reason  string `json:"reason"`
}

type checkListingsOut struct {
	Live      int             `json:"live"`
	Gone      int             `json:"gone"`
	Closed    int             `json:"closed"`
	Unchecked int             `json:"unchecked"`
	Listings  []listingResult `json:"listings"`
}

func checkListings(t *testing.T, session *sdk.ClientSession, args map[string]any) checkListingsOut {
	t.Helper()
	return decode[checkListingsOut](t, callTool(t, session, "check_listings", args))
}

// found is each row as id → state, with the reason when there is one.
func found(out checkListingsOut) map[string]string {
	rows := map[string]string{}
	for _, r := range out.Listings {
		rows[r.ID] = strings.TrimSpace(r.State + " " + r.Reason)
	}
	return rows
}

func expect(t *testing.T, out checkListingsOut, want map[string]string) {
	t.Helper()
	got := found(out)
	if len(out.Listings) != len(want) {
		t.Errorf("%d rows, want %d: %v", len(out.Listings), len(want), got)
	}
	for id, state := range want {
		if got[id] != state {
			t.Errorf("%s = %q, want %q", id, got[id], state)
		}
	}
}

func address(url string) string { return "url: " + url + "\n" }

// listingWorkspace is a Workspace holding one Lead for each name, its ad at
// https://<name>.example.test/ad, so no two share a host.
func listingWorkspace(t *testing.T, names ...string) string {
	t.Helper()
	root := t.TempDir()
	put(t, filepath.Join(root, "workspace.json"), `{"tracks":["SWE"]}`)
	for _, name := range names {
		putApplication(t, root, name, address(adOf(name)), "Lead")
	}
	return root
}

func adOf(name string) string { return "https://" + name + ".example.test/ad" }

// metaOf is the record of the Lead name as meta.yml text.
func metaOf(t *testing.T, root, name string) string { return recordText(t, root, "SWE/"+name) }

// recordKey is where readAll lists the record of the Lead name.
func recordKey(root, name string) string { return "record " + inJobs(root, "SWE", name) }

// recorded is name's meta.yml as check_listings leaves before once it has found state.
func recorded(before, state string) string {
	day := time.Now().Format(time.DateOnly)
	return strings.Replace(before, "status_log:", "listing: \""+state+"\"\nlisting_checked: \""+day+"\"\nstatus_log:", 1)
}

func TestCheckListingsIsAnIdempotentOpenWorldWrite(t *testing.T) {
	t.Parallel()
	listed, err := fixtureSession(t).ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(listed.Tools, func(tool *sdk.Tool) bool { return tool.Name == "check_listings" })
	if i < 0 {
		t.Fatal("check_listings is not listed")
	}
	a := listed.Tools[i].Annotations
	if a.ReadOnlyHint || !a.IdempotentHint || a.DestructiveHint == nil || *a.DestructiveHint ||
		a.OpenWorldHint == nil || !*a.OpenWorldHint {
		t.Errorf("annotations = %+v, want an idempotent, open-world write that is not destructive", a)
	}
}

// The old recheck test: what was found is recorded, and the Search rules then offer the
// pulled ads for dismissal and leave the live one.
func TestCheckListingsRecordsWhatCheckRulesThenDismisses(t *testing.T) {
	t.Parallel()
	ad := "<p>" + longAd + "</p>"
	web := serveWeb(map[string]webPage{
		adOf("filled"): htmlPage("<p>This position has been filled.</p>"),
		adOf("open"):   htmlPage(ad + "<p>Apply now</p>"),
		adOf("sorry"):  htmlPage(ad + "<p>Sorry, this job is no longer available.</p>"),
		adOf("moved"):  {status: http.StatusGone},
	})
	root := listingWorkspace(t, "filled", "open", "sorry", "moved", "missing")
	// An earlier check stays unless this one finds something.
	put(t, inJobs(root, "SWE", "open", "meta.yml"), "schema: 1\ntitle: \"Engineer\"\ncompany: Open\ntrack: SWE\n"+
		"url: "+adOf("open")+"\nlisting: closed\nlisting_checked: 2026-01-02\n"+
		"status_log:\n  - {status: Lead, at: 2026-11-01}\n")
	session := listingSession(t, root, web)
	before := readAll(t, root)

	out := checkListings(t, session, nil)
	expect(t, out, map[string]string{"SWE/filled": "closed", "SWE/open": "live", "SWE/sorry": "closed",
		"SWE/moved": "gone", "SWE/missing": "gone"})
	if out.Live != 1 || out.Closed != 2 || out.Gone != 2 || out.Unchecked != 0 {
		t.Errorf("counts = %d live, %d gone, %d closed, %d unchecked", out.Live, out.Gone, out.Closed, out.Unchecked)
	}
	row := out.Listings[slices.IndexFunc(out.Listings, func(r listingResult) bool { return r.ID == "SWE/filled" })]
	if row.Title != "Engineer" || row.Company != "filled" {
		t.Errorf("row = %+v", row)
	}
	after := readAll(t, root)
	for name, state := range map[string]string{"filled": "closed", "sorry": "closed", "moved": "gone", "missing": "gone"} {
		if path := recordKey(root, name); after[path] != recorded(before[path], state) {
			t.Errorf("%s:\n%s", name, after[path])
		}
	}
	day := time.Now().Format(time.DateOnly)
	want := strings.NewReplacer(`listing: "closed"`, `listing: "live"`, `"2026-01-02"`, `"`+day+`"`).Replace(before[recordKey(root, "open")])
	if got := after[recordKey(root, "open")]; got != want {
		t.Errorf("open:\n%s\nwant\n%s", got, want)
	}
	if len(after) != len(before) {
		t.Errorf("%d files and records, want the %d there were", len(after), len(before))
	}

	// A repeat gives the same answer and changes nothing more.
	expect(t, checkListings(t, session, nil), found(out))
	if !equalFiles(after, readAll(t, root)) {
		t.Error("a second check changed the Workspace")
	}

	offered := decode[checkRulesOut](t, callTool(t, session, "check_rules", map[string]any{}))
	ids := rowIDs(offered.WouldDismiss)
	slices.Sort(ids)
	if pulled := []string{"SWE/filled", "SWE/missing", "SWE/moved", "SWE/sorry"}; !slices.Equal(ids, pulled) {
		t.Fatalf("would dismiss %v, want %v", ids, pulled)
	}
	applied := decode[applyRulesOut](t, callTool(t, session, "apply_rules", map[string]any{"ids": ids}))
	if len(applied.Dismissed) != 4 || !strings.Contains(metaOf(t, root, "filled"), `filter_reason: "pulled"`) {
		t.Errorf("dismissed %v", applied.Dismissed)
	}
}

// What the old recheck could not tell, a login page it called live included, writes nothing.
func TestCheckListingsWritesNothingWhenItCannotTell(t *testing.T) {
	t.Parallel()
	web := serveWeb(map[string]webPage{
		adOf("forbidden"): {status: http.StatusForbidden, body: secret},
		adOf("login"):     htmlPage("<title>Sign in</title><p>" + longAd + secret + "</p>"),
		adOf("thin"):      htmlPage("<p>" + secret + "</p>"),
		adOf("broken"):    {status: http.StatusBadGateway},
		adOf("pdf"):       {status: http.StatusOK, ctype: "application/pdf", body: secret},
	})
	root := listingWorkspace(t, "forbidden", "login", "thin", "broken", "pdf")
	putApplication(t, root, "walled", address("https://www.seek.com.au/job/1"), "Lead")
	session := listingSession(t, root, web)
	before := tree(t, root)

	result := callTool(t, session, "check_listings", nil)
	out := decode[checkListingsOut](t, result)
	expect(t, out, map[string]string{
		"SWE/forbidden": "unchecked blocked", "SWE/login": "unchecked login_wall", "SWE/thin": "unchecked thin_page",
		"SWE/broken": "unchecked unreachable", "SWE/pdf": "unchecked non_html", "SWE/walled": "unchecked login_wall",
	})
	if out.Unchecked != 6 || out.Live+out.Gone+out.Closed != 0 {
		t.Errorf("out = %+v", out)
	}
	if text, ok := result.Content[0].(*sdk.TextContent); !ok || strings.Contains(text.Text, secret) {
		t.Error("the result quotes a page")
	}
	if !equalFiles(before, tree(t, root)) {
		t.Error("an unchecked ad changed the Workspace")
	}
}

func TestCheckListingsChecksOnlyLeadsWithAnAdAddress(t *testing.T) {
	t.Parallel()
	var asked atomic.Int32
	web := served(func(*http.Transport) http.RoundTripper {
		return roundTripper(func(r *http.Request) (*http.Response, error) {
			if r.URL.Host != "lead.example.test" {
				t.Errorf("fetched %s", r.URL)
			}
			asked.Add(1)
			return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
		})
	})
	root := listingWorkspace(t, "lead")
	putApplication(t, root, "draft", address(adOf("draft")), "Draft")
	putApplication(t, root, "sent", address(adOf("sent")), "Applied")
	putApplication(t, root, "nourl", "", "Lead")
	putApplication(t, root, "mail", "url: mailto:jobs@example.test\n", "Lead")
	putApplication(t, root, "broken", "", "Lead")
	breakRecord(t, root, "SWE/broken")
	session := listingSession(t, root, web)

	expect(t, checkListings(t, session, nil), map[string]string{"SWE/lead": "gone"})

	before := tree(t, root)
	ids := []string{"SWE/draft", "SWE/sent", "SWE/nourl", "SWE/mail", "SWE/broken", "SWE/absent",
		"../outside", "SWE/draft", "SWE/lead"}
	out := checkListings(t, session, map[string]any{"ids": ids})
	expect(t, out, map[string]string{
		"SWE/draft": "unchecked not_a_lead", "SWE/sent": "unchecked not_a_lead", "SWE/nourl": "unchecked no_url",
		"SWE/mail": "unchecked no_url", "SWE/broken": "unchecked malformed", "SWE/absent": "unchecked not_found",
		"../outside": "unchecked invalid", "SWE/lead": "gone",
	})
	if out.Unchecked != 7 || out.Gone != 1 || asked.Load() != 2 {
		t.Errorf("unchecked %d, gone %d, %d fetches", out.Unchecked, out.Gone, asked.Load())
	}
	if !equalFiles(before, tree(t, root)) {
		t.Error("the second check changed the Workspace")
	}
}

// holdAds serves every ad as gone, but each only once release is closed. arrived gets the
// host of each request as it starts.
func holdAds() (web mcp.Option, arrived chan string, release chan struct{}) {
	arrived, release = make(chan string, 16), make(chan struct{})
	web = served(func(*http.Transport) http.RoundTripper {
		return roundTripper(func(r *http.Request) (*http.Response, error) {
			arrived <- r.URL.Host
			select {
			case <-release:
			case <-r.Context().Done():
				return nil, r.Context().Err()
			}
			return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
		})
	})
	return web, arrived, release
}

// await is the next value of ch, or a failure when the fetch it stands for never happens.
func await[T any](t *testing.T, ch <-chan T) T {
	t.Helper()
	select {
	case v := <-ch:
		return v
	case <-time.After(10 * time.Second):
		t.Fatal("nothing was fetched")
		panic("unreachable")
	}
}

type answered struct {
	result *sdk.CallToolResult
	err    error
}

func startCheck(ctx context.Context, session *sdk.ClientSession, args map[string]any) <-chan answered {
	done := make(chan answered, 1)
	go func() {
		result, err := session.CallTool(ctx, &sdk.CallToolParams{Name: "check_listings", Arguments: args})
		done <- answered{result, err}
	}()
	return done
}

func finish(t *testing.T, done <-chan answered) checkListingsOut {
	t.Helper()
	got := <-done
	if got.err != nil {
		t.Fatal(got.err)
	}
	return decode[checkListingsOut](t, got.result)
}

// Other tools write while the ads are being fetched, and what they changed is not written
// over: only a Lead with the url that was fetched is recorded.
func TestCheckListingsHoldsNoLockWhileItFetches(t *testing.T) {
	t.Parallel()
	web, arrived, release := holdAds()
	root := listingWorkspace(t, "kept", "relinked", "dismissed", "removed")
	session := listingSession(t, root, web)
	done := startCheck(t.Context(), session, nil)
	for range 4 {
		await(t, arrived)
	}

	// Each of these waits for the writer lock, so it would hang if a fetch held it.
	decode[map[string]any](t, callTool(t, session, "update_application",
		map[string]any{"id": "SWE/relinked", "fields": map[string]any{"url": adOf("elsewhere")}}))
	decode[map[string]any](t, callTool(t, session, "move_application",
		map[string]any{"id": "SWE/dismissed", "status": "Dismissed"}))
	if err := os.RemoveAll(inJobs(root, "SWE", "removed")); err != nil {
		t.Fatal(err)
	}
	relinked, dismissed := metaOf(t, root, "relinked"), metaOf(t, root, "dismissed")
	kept := metaOf(t, root, "kept")
	close(release)

	out := finish(t, done)
	expect(t, out, map[string]string{"SWE/kept": "gone", "SWE/relinked": "unchecked changed",
		"SWE/dismissed": "unchecked changed", "SWE/removed": "unchecked changed"})
	if out.Gone != 1 || out.Unchecked != 3 {
		t.Errorf("counts = %+v", out)
	}
	if metaOf(t, root, "relinked") != relinked || metaOf(t, root, "dismissed") != dismissed {
		t.Error("wrote to an Application that changed while its ad was fetched")
	}
	if got := metaOf(t, root, "kept"); got != recorded(kept, "gone") {
		t.Errorf("kept:\n%s", got)
	}
	if _, err := os.Stat(inJobs(root, "SWE", "removed")); err == nil {
		t.Error("remade a removed folder")
	}
}

func TestCheckListingsRunsOneAtATime(t *testing.T) {
	t.Parallel()
	web, arrived, release := holdAds()
	root := listingWorkspace(t, "first", "second")
	session := listingSession(t, root, web)
	first := startCheck(t.Context(), session, map[string]any{"ids": []string{"SWE/first"}})
	await(t, arrived)
	second := startCheck(t.Context(), session, map[string]any{"ids": []string{"SWE/second"}})
	select {
	case host := <-arrived:
		t.Errorf("a second run fetched %s while the first was running", host)
	case <-time.After(100 * time.Millisecond):
	}
	close(release)
	expect(t, finish(t, first), map[string]string{"SWE/first": "gone"})
	expect(t, finish(t, second), map[string]string{"SWE/second": "gone"})
}

// A cancelled call stops fetching and keeps what it had already found.
func TestCheckListingsKeepsPartialResultsWhenCancelled(t *testing.T) {
	t.Parallel()
	started, stopped := make(chan struct{}), make(chan struct{})
	web := served(func(*http.Transport) http.RoundTripper {
		return roundTripper(func(r *http.Request) (*http.Response, error) {
			if r.URL.Path == "/slow" {
				close(started)
				<-r.Context().Done()
				close(stopped)
				return nil, r.Context().Err()
			}
			return &http.Response{StatusCode: http.StatusNotFound, Body: io.NopCloser(strings.NewReader("")), Request: r}, nil
		})
	})
	root := listingWorkspace(t)
	// One host, so the first is recorded before the second is asked for.
	putApplication(t, root, "quick", address("https://jobs.example.test/quick"), "Lead")
	putApplication(t, root, "slow", address("https://jobs.example.test/slow"), "Lead")
	session := listingSession(t, root, web)
	quick, slow := metaOf(t, root, "quick"), metaOf(t, root, "slow")

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := startCheck(ctx, session, nil)
	await(t, started)
	cancel()
	if got := <-done; got.err == nil {
		t.Error("want the cancelled call to fail")
	}
	select {
	case <-stopped:
	case <-time.After(10 * time.Second):
		t.Fatal("the fetch was not cancelled")
	}
	if got := metaOf(t, root, "quick"); got != recorded(quick, "gone") {
		t.Errorf("quick:\n%s", got)
	}
	if got := metaOf(t, root, "slow"); got != slow {
		t.Errorf("slow:\n%s", got)
	}
	// The cancelled run has let the next one in.
	expect(t, checkListings(t, session, map[string]any{"ids": []string{"SWE/quick"}}), map[string]string{"SWE/quick": "gone"})
}

func TestUpdateApplicationRefusesTheListingKeys(t *testing.T) {
	t.Parallel()
	root := listingWorkspace(t, "lead")
	session := rulesSession(t, root)
	for _, fields := range []map[string]any{{"listing": "gone"}, {"listing_checked": "2026-01-02"}} {
		refuses(t, session, root, "update_application", map[string]any{"id": "SWE/lead", "fields": fields}, mcp.Refused)
	}
}

// The built server, with its real transport: an ad on this machine is never asked for.
func TestCheckListingsInTheBinaryRefusesThisMachine(t *testing.T) {
	t.Parallel()
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {
		t.Error("the local server was reached")
	}))
	defer server.Close()
	_, port, ok := strings.Cut(strings.TrimPrefix(server.URL, "http://"), ":")
	if !ok {
		t.Fatalf("no port in %s", server.URL)
	}
	root := listingWorkspace(t)
	putApplication(t, root, "number", address(server.URL+"/ad"), "Lead")
	putApplication(t, root, "name", address("http://localhost:"+port+"/ad"), "Lead")

	ctx, cancel := context.WithTimeout(t.Context(), time.Minute)
	defer cancel()
	client := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "0"}, nil)
	session, err := client.Connect(ctx, &sdk.CommandTransport{Command: command(ctx, t, binary(t), "", "--dir", root)}, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = session.Close() }()
	before := tree(t, root)
	expect(t, checkListings(t, session, nil),
		map[string]string{"SWE/number": "unchecked local_address", "SWE/name": "unchecked local_address"})
	if !equalFiles(before, tree(t, root)) {
		t.Error("a refused address changed the Workspace")
	}
}

// listingSession serves the tools on root, with fetches made through web.
func listingSession(t *testing.T, root string, web mcp.Option) *sdk.ClientSession {
	t.Helper()
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	testenv.AllowGuardrails(t, s)
	return connect(t, mcp.Tools(s, defaultDays, web))
}
