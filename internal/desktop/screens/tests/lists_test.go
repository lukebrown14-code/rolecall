package screens_test

import (
	"html"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// listNow is the day the list tests run on: late enough for the fixture to hold due
// follow-ups and expired Leads.
var listNow = time.Date(2026, 11, 1, 9, 0, 0, 0, time.Local)

// signed is a server on a Workspace at listNow, with its browser signed in.
type signed struct {
	*run
	cookie *http.Cookie
}

func startLists(t *testing.T, root string) signed {
	t.Helper()
	r := startIn(t, root, screens.WithClock(func() time.Time { return listNow }), screens.WithWatchWindow(10*time.Millisecond))
	return signed{r, r.signIn()}
}

// get is the page at target; htmx names the element that asked, "" for a page load.
func (s signed) get(target, htmx string) string {
	s.t.Helper()
	res := s.send(http.MethodGet, target, func(q *http.Request) {
		q.AddCookie(s.cookie)
		if htmx != "" {
			q.Header.Set("HX-Request", "true")
			q.Header.Set("HX-Trigger", htmx)
		}
	})
	if res.StatusCode != http.StatusOK {
		s.t.Fatalf("GET %s: status %d, want 200", target, res.StatusCode)
	}
	return body(s.t, res)
}

// facts is what the screens read from a Workspace, read the same way.
func facts(t *testing.T, root string) ([]store.Application, tracker.Env, []string) {
	t.Helper()
	workspace, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = workspace.Close() })
	apps, err := workspace.Scan()
	if err != nil {
		t.Fatal(err)
	}
	settings, err := workspace.Settings()
	if err != nil {
		t.Fatal(err)
	}
	env := tracker.Env{Root: workspace.Root(), Rules: settings.Rules, Now: listNow, FollowUpDays: 14}
	return apps, env, tracker.Tracks(apps, settings.Tracks)
}

func ids(root string, apps []store.Application) []string {
	var out []string
	for _, a := range apps {
		rel, err := filepath.Rel(filepath.Join(root, "jobs"), a.Folder)
		if err != nil {
			rel = a.Folder
		}
		out = append(out, filepath.ToSlash(rel))
	}
	return out
}

// A row of a queue is a link, and a row of a list of work a table row.
var rowID = regexp.MustCompile(`id="row-([^"]*)"(?: href=| data-row| class="done)`)

// listed is the rows a list screen shows, then those in its expired group.
func listed(t *testing.T, page string) (rows, expired []string) {
	t.Helper()
	list := between(t, page, `<div id="row-list"`, `id="queue-foot"`)
	list, rest, _ := strings.Cut(list, `<details id="expired"`)
	find := func(part string) (out []string) {
		for _, m := range rowID.FindAllStringSubmatch(part, -1) {
			out = append(out, html.UnescapeString(m[1]))
		}
		return out
	}
	return find(list), find(rest)
}

// viewCounts is the number beside each choice of the View select.
func viewCounts(t *testing.T, page string) map[string]int {
	t.Helper()
	options := between(t, page, `<select id="view" name="view" aria-label="View">`, `</select>`)
	out := map[string]int{}
	for _, m := range regexp.MustCompile(`<option value="([^"]*)"[^>]*>[^<]* · (\d+)</option>`).FindAllStringSubmatch(options, -1) {
		out[m[1]], _ = strconv.Atoi(m[2])
	}
	return out
}

func readable(apps []store.Application) (n int) {
	for _, a := range apps {
		if a.Malformed == nil {
			n++
		}
	}
	return n
}

func footCount(n int) string {
	if n == 1 {
		return "<span>1 application</span>"
	}
	return "<span>" + strconv.Itoa(n) + " applications</span>"
}

var leadViews = map[string]tracker.Place{"": tracker.PlaceLeads, "dismissed": tracker.PlaceDismissed, "filtered": tracker.PlaceFiltered}

func TestEveryViewListsAndCountsWhatTheRulesDo(t *testing.T) {
	t.Parallel()
	root := testenv.ImportedFixture(t, fixture)
	s := startLists(t, root)
	apps, env, tracks := facts(t, root)
	x := tracker.NewIndex(apps)
	sorts := map[string]tracker.Sort{"": tracker.SortDeadline, "soonest": tracker.SortSoonest, "company": tracker.SortCompany, "fit": tracker.SortFit, "coverage": tracker.SortCoverage}
	filters := []struct{ track, text string }{{}, {track: "none"}, {text: "docs"}, {text: "no such thing"}}
	for _, name := range tracks {
		filters = append(filters, struct{ track, text string }{track: "t:" + name})
	}
	shown := 0
	for view, place := range leadViews {
		for _, f := range filters {
			for sortName, sort := range sorts {
				params := url.Values{"view": {view}, "q": {f.text}, "sort": {sortName}}
				q := tracker.Query{Env: env, Place: place, Search: f.text, Sort: sort}
				if name, ok := strings.CutPrefix(f.track, "t:"); ok {
					q.Track = tracker.OnTrack(name)
					params.Set("track", f.track)
				}
				page := s.get("/leads?"+params.Encode(), "")
				want := x.Rows(q)
				got, _ := listed(t, page)
				if !slices.Equal(got, ids(root, want)) {
					t.Errorf("/leads?%s lists %v, want %v", params.Encode(), got, ids(root, want))
				}
				shown += len(got)
				if foot := footCount(readable(want)); !strings.Contains(page, foot) {
					t.Errorf("/leads?%s: the foot does not say %s", params.Encode(), foot)
				}
				counts := viewCounts(t, page)
				for other, place := range leadViews {
					q.Place = place
					if count := readable(x.Rows(q)); counts[other] != count {
						t.Errorf("/leads?%s counts %d in %q, want %d", params.Encode(), counts[other], other, count)
					}
				}
			}
		}
	}
	if shown == 0 {
		t.Fatal("no view listed anything")
	}
}

func TestSearchAllListsEveryGroupAndGoesBack(t *testing.T) {
	t.Parallel()
	root := testenv.ImportedFixture(t, fixture)
	s := startLists(t, root)
	apps, env, _ := facts(t, root)
	x := tracker.NewIndex(apps)
	for _, needle := range []string{"", "fictional"} {
		for _, group := range append([]tracker.Place{tracker.PlaceAll}, tracker.Places()...) {
			want := x.Rows(tracker.Query{Env: env, Place: group, Search: needle, People: true})
			got, _ := listed(t, s.get("/search?"+url.Values{"view": {strings.ToLower(string(group))}, "q": {needle}}.Encode(), ""))
			if !slices.Equal(got, ids(root, want)) {
				t.Errorf("%q in %q lists %v, want %v", needle, group, got, ids(root, want))
			}
		}
	}
	s.get("/waiting?silent=due", "")
	page := s.get("/search?from=waiting", "")
	want := `href="` + s.base + `/waiting?silent=due"`
	back := between(t, page, `<a class="link queue-back"`, `</a>`)
	if !strings.Contains(back, want) || !strings.Contains(back, "Back to Waiting to hear") {
		t.Errorf("back = %q, want Waiting to hear as it was left", back)
	}
	for _, from := range []string{"", "nowhere", "//example.test"} {
		page := s.get("/search?from="+url.QueryEscape(from), "")
		if back := between(t, page, `<a class="link queue-back"`, `</a>`); !strings.Contains(back, `href="`+s.base+`/today"`) {
			t.Errorf("from %q: back = %q, want Today", from, back)
		}
	}
}

func TestTodayListsWhatTheRulesDo(t *testing.T) {
	t.Parallel()
	root := testenv.ImportedFixture(t, fixture)
	if err := another(t, root).Patch(filepath.Join(root, "jobs/SWE/status-draft"), map[string]string{"closes": listNow.Format(time.DateOnly)}); err != nil {
		t.Fatal(err)
	}
	s := startLists(t, root)
	apps, env, _ := facts(t, root)
	today := tracker.TodayFor(apps, nil, env)
	due := today.Due(env.Now)
	if due == 0 || len(today.Missed) == 0 || len(today.FollowUps) == 0 {
		t.Fatalf("the fixture gives this day %d due, %d missed and %d to follow up", due, len(today.Missed), len(today.FollowUps))
	}
	page := s.get("/today", "")
	missed := between(t, page, `id="missed"`, "</details>")
	for _, item := range today.Missed {
		if !strings.Contains(missed, url.QueryEscape(ids(root, []store.Application{item.App})[0])) {
			t.Errorf("Missed lacks %s", item.App.Folder)
		}
	}
	follow := between(t, page, `id="follow-ups"`, "</section>")
	for i, f := range today.FollowUps {
		if i < 5 && !strings.Contains(follow, url.QueryEscape(ids(root, []store.Application{f.App})[0])) {
			t.Errorf("Follow-ups due lacks %s", f.App.Folder)
		}
	}
	count := `<span class="due-count"`
	if badge := between(t, page, count, "</a>"); !strings.Contains(badge, ">"+strconv.Itoa(due)+"<") {
		t.Errorf("the spine counts %q, want %d", badge, due)
	}
	if fragment := s.get("/today/count", "count"); !strings.Contains(fragment, ">"+strconv.Itoa(due)+"<") {
		t.Errorf("/today/count = %q, want %d", fragment, due)
	}
}

func TestAnUnreadableApplicationKeepsItsPlaceAndNoCount(t *testing.T) {
	t.Parallel()
	root := testenv.ImportedFixture(t, fixture)
	s := startLists(t, root)
	damage(t, root, "SWE/fern")
	page := s.get("/leads", "")
	rows, _ := listed(t, page)
	if !slices.Contains(rows, "SWE/fern") {
		t.Fatalf("Leads lists %v without the unreadable one", rows)
	}
	for _, want := range []string{"Can’t read", "jobs/SWE/fern", "1 can’t be read", footCount(len(rows) - 1)} {
		if !strings.Contains(page, want) {
			t.Errorf("the page lacks %q", want)
		}
	}
}

// write makes a fictional Application under a temp Workspace.
func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func meta(company, status string, lines ...string) string {
	return "schema: 1\ntitle: Example Engineer\ncompany: " + company + "\ntrack: SWE\n" + strings.Join(append(lines, ""), "\n") +
		"status_log:\n  - {status: " + status + ", at: 2026-09-28}\n"
}

func TestIDsFromTheAddressNeverLeaveJobs(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	outside := t.TempDir()
	write(t, filepath.Join(root, "jobs", "SWE", "acme", "meta.yml"), meta("Acme Example", "Lead", `url: "javascript:alert(1)"`))
	write(t, filepath.Join(outside, "meta.yml"), meta("Outsidecompany", "Lead"))
	write(t, filepath.Join(root, "profile", "meta.yml"), meta("Profilecompany", "Lead"))
	// A Workspace opens only when its folders hold no links, so these come after.
	s := startLists(t, root)
	linked := true
	for name, target := range map[string]string{"out": outside, "profile": filepath.Join(root, "profile")} {
		linked = linked && os.Symlink(target, filepath.Join(root, "jobs", "SWE", name)) == nil
	}
	if linked {
		if err := os.MkdirAll(filepath.Join(root, "jobs", "SWE", "borrowed"), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(filepath.Join(outside, "meta.yml"), filepath.Join(root, "jobs", "SWE", "borrowed", "meta.yml")); err != nil {
			t.Fatal(err)
		}
	}
	for _, id := range []string{"../profile", "SWE/../../profile", outside, "SWE/out", "SWE/profile", "SWE/borrowed", "SWE\\acme", "SWE/acme\x00", `"><script>`} {
		for _, screen := range []string{"/leads", "/search", "/today"} {
			page := s.get(screen+"?app="+url.QueryEscape(id), "")
			for _, secret := range []string{"Outsidecompany", "Profilecompany", "<script>"} {
				if strings.Contains(page, secret) {
					t.Errorf("%s?app=%q shows %q", screen, id, secret)
				}
			}
		}
	}
	page := s.get("/leads?app=SWE%2Facme", "")
	if !strings.Contains(page, "Acme Example") || len(addresses(page, "href", "javascript:")) > 0 {
		t.Error("the record is missing, or links an address that is not a web one")
	}
}

// A record that leaves the list it was opened from stays open, and says what it is now.
func TestLiveRefreshKeepsTheRecordThatLeftTheList(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	write(t, filepath.Join(root, "jobs", "SWE", "acme", "meta.yml"), meta("Acme Example", "Lead"))
	write(t, filepath.Join(root, "jobs", "SWE", "beta", "meta.yml"), meta("Beta Example", "Lead"))
	s := startLists(t, root)
	says(t, pane(t, s.get("/leads?app=SWE%2Facme", "")), "1 of 2", "Now Lead")
	moveOn(t, root, "SWE/acme", "Applied")

	// htmx's request reads what the watcher vouches for, so it sees the change once that
	// has been told.
	for wait := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if rows, _ := listed(t, s.get("/leads", "row-list")); slices.Equal(rows, []string{"SWE/beta"}) {
			break
		}
		if time.Now().After(wait) {
			t.Fatal("the list never saw the change")
		}
	}
	record := s.get("/leads?app=SWE%2Facme", "record-body")
	says(t, record, `data-rolecall-app="SWE/acme"`, "Now Applied", "1 of 2", `aria-label="Next: Beta Example"`)
}

// Stats links to /<screen>?app=<id>: each of those addresses shows that Application.
func TestEveryStatsLinkOpensItsApplication(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	add := func(name, status string, lines ...string) {
		write(t, filepath.Join(root, "jobs", "SWE", name, "meta.yml"), meta(name, status, lines...))
	}
	add("first", "Lead")
	add("closing-lead", "Lead", "closes: 2026-11-03")
	add("closing-draft", "Draft", "closes: 2026-11-04")
	add("sent", "Applied")
	add("booked-lead", "Lead", "next_step: {at: 2026-11-02, what: Call}")
	add("interviewing", "Interviewing", "next_step: {at: 2026-11-05, what: Panel}")
	s := startLists(t, root)

	links := regexp.MustCompile(`<a class="now-row" href="([^"]*)"`).FindAllStringSubmatch(s.get("/stats", ""), -1)
	if len(links) < 5 {
		t.Fatalf("Stats links %d Applications, want every one that is due", len(links))
	}
	for _, m := range links {
		target := strings.TrimPrefix(html.UnescapeString(m[1]), s.base)
		id := parse(t, target).Query().Get("app")
		page := s.get(target, "")
		if !strings.Contains(page, `data-rolecall-app="`+id+`"`) {
			t.Errorf("%s does not show %s", target, id)
		}
	}
}

// TestLeadsOmitOnlyRedundantAnnualPay pins that a yearly estimate shows only when it adds something.
func TestLeadsOmitOnlyRedundantAnnualPay(t *testing.T) {
	t.Parallel()
	m := moveStart(t,
		moveRecord{slug: "local", company: "Aster", status: "Lead", lines: []string{"pay_min: 110000", "pay_unit: year", "currency: AUD"}},
		moveRecord{slug: "contract", company: "Azalea", status: "Lead", lines: []string{"pay_min: 900", "pay_unit: day", "currency: AUD"}},
		moveRecord{slug: "overseas", company: "Fern", status: "Lead", lines: []string{"pay_min: 100000", "pay_unit: year", "currency: USD"}},
	)
	rows := between(t, m.get("/leads"), `id="row-list"`, `id="queue-foot"`)
	says(t, rows, "$110,000/year AUD", "$900/day AUD · ~A$207k/yr", "$100,000/year USD · ~A$155k/yr")
	silent(t, rows, "~A$110k/yr")
}
