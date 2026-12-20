package web_test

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

	core "github.com/lukebrown14-code/rolecall/internal/app"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/web"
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
	r := startIn(t, root, web.WithClock(func() time.Time { return listNow }), web.WithWatchWindow(10*time.Millisecond))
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
func facts(t *testing.T, root string) ([]store.Application, core.Env, []string) {
	t.Helper()
	workspace, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	apps, err := workspace.Scan()
	if err != nil {
		t.Fatal(err)
	}
	settings, err := workspace.Settings()
	if err != nil {
		t.Fatal(err)
	}
	env := core.Env{Root: workspace.Root(), Rules: settings.Rules, Now: listNow, FollowUpDays: 14}
	return apps, env, core.Tracks(apps, settings.Tracks)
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

var rowID = regexp.MustCompile(`id="row-([^"]*)" href=`)

// listed is the rows a list screen shows, then those in its expired group.
func listed(t *testing.T, page string) (rows, expired []string) {
	t.Helper()
	list := between(t, page, `<div id="row-list"`, `<div id="queue-foot"`)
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

type listedView struct {
	value string
	view  core.View
}

var listScreens = []struct {
	path   string
	screen core.Screen
	views  []listedView
}{
	{"/leads", core.Leads, []listedView{{"", core.ViewLeads}, {"dismissed", core.ViewDismissed}, {"filtered", core.ViewFiltered}}},
	{"/drafts", core.Drafts, []listedView{{"", core.ViewDrafts}, {"deadlines", core.ViewDeadlines}}},
	{"/pipeline", core.Pipeline, []listedView{{"", core.ViewCombined}, {"applied", core.ViewApplied}, {"interviewing", core.ViewInterviewing},
		{"offer", core.ViewOffer}, {"closed", core.ViewClosed}, {"follow-ups", core.ViewFollowUps}}},
}

func TestEveryViewListsAndCountsWhatTheRulesDo(t *testing.T) {
	root, err := filepath.Abs(fixture)
	if err != nil {
		t.Fatal(err)
	}
	s := startLists(t, root)
	apps, env, tracks := facts(t, root)
	x := core.NewIndex(apps)
	sorts := map[string]core.Sort{"": core.SortDeadline, "soonest": core.SortSoonest, "company": core.SortCompany, "fit": core.SortFit, "coverage": core.SortCoverage}
	filters := []struct{ track, text string }{{}, {track: "none"}, {text: "docs"}, {text: "no such thing"}}
	for _, name := range tracks {
		filters = append(filters, struct{ track, text string }{track: "t:" + name})
	}
	shown := 0
	for _, screen := range listScreens {
		for _, v := range screen.views {
			for _, f := range filters {
				for sortName, sort := range sorts {
					params := url.Values{"view": {v.value}, "q": {f.text}, "sort": {sortName}}
					q := core.Query{Env: env, Screen: screen.screen, View: v.view, Search: f.text, Sort: sort}
					if name, ok := strings.CutPrefix(f.track, "t:"); ok {
						q.Track = core.OnTrack(name)
						params.Set("track", f.track)
					}
					page := s.get(screen.path+"?"+params.Encode(), "")
					want := x.Rows(q)
					got, _ := listed(t, page)
					if !slices.Equal(got, ids(root, want)) {
						t.Errorf("%s?%s lists %v, want %v", screen.path, params.Encode(), got, ids(root, want))
					}
					shown += len(got)
					if foot := footCount(readable(want)); !strings.Contains(page, foot) {
						t.Errorf("%s?%s: the foot does not say %s", screen.path, params.Encode(), foot)
					}
					counts := viewCounts(t, page)
					for _, other := range screen.views {
						q.View = other.view
						if count := x.Count(q) - x.Unreadable(q); counts[other.value] != count {
							t.Errorf("%s?%s counts %d in %q, want %d", screen.path, params.Encode(), counts[other.value], other.view, count)
						}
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
	root, err := filepath.Abs(fixture)
	if err != nil {
		t.Fatal(err)
	}
	s := startLists(t, root)
	apps, env, _ := facts(t, root)
	x := core.NewIndex(apps)
	for _, needle := range []string{"", "fictional"} {
		for _, group := range append([]core.Group{core.GroupAll}, core.Groups()...) {
			want := x.SearchAll(core.Query{Env: env, Search: needle}, group)
			got, _ := listed(t, s.get("/search?"+url.Values{"view": {strings.ToLower(string(group))}, "q": {needle}}.Encode(), ""))
			if !slices.Equal(got, ids(root, want)) {
				t.Errorf("%q in %q lists %v, want %v", needle, group, got, ids(root, want))
			}
		}
	}
	s.get("/drafts?view=deadlines", "")
	page := s.get("/search?from=drafts", "")
	want := `href="` + s.base + `/drafts?app=`
	back := between(t, page, `<a class="link queue-back"`, `</a>`)
	if !strings.Contains(back, want) || !strings.Contains(back, "view=deadlines") || !strings.Contains(back, "Back to Drafts") {
		t.Errorf("back = %q, want Drafts as it was left", back)
	}
	for _, from := range []string{"", "nowhere", "//example.test"} {
		page := s.get("/search?from="+url.QueryEscape(from), "")
		if back := between(t, page, `<a class="link queue-back"`, `</a>`); !strings.Contains(back, `href="`+s.base+`/today"`) {
			t.Errorf("from %q: back = %q, want Today", from, back)
		}
	}
}

func TestTodayListsWhatTheRulesDo(t *testing.T) {
	root, err := filepath.Abs(fixture)
	if err != nil {
		t.Fatal(err)
	}
	s := startLists(t, root)
	apps, env, _ := facts(t, root)
	today := core.TodayFor(apps, env)
	of := func(items []core.TodayItem) []string {
		var out []store.Application
		for _, i := range items {
			out = append(out, i.App)
		}
		return ids(root, out)
	}
	if len(today.Due) == 0 || len(today.Expired) == 0 {
		t.Fatal("the fixture gives this day nothing due, or nothing expired")
	}
	page := s.get("/today", "")
	due, expired := listed(t, page)
	if !slices.Equal(due, of(today.Due)) || !slices.Equal(expired, of(today.Expired)) {
		t.Errorf("Today lists %v and %v, want %v and %v", due, expired, of(today.Due), of(today.Expired))
	}
	if !strings.Contains(page, `href="`+s.base+`/today?app=`+url.QueryEscape(due[0])+`" aria-current="true"`) {
		t.Errorf("the first due item, %s, is not chosen", due[0])
	}
	count := `<span class="due-count"`
	if badge := between(t, page, count, "</a>"); !strings.Contains(badge, ">"+strconv.Itoa(len(today.Due))+"<") {
		t.Errorf("the masthead counts %q, want %d", badge, len(today.Due))
	}
	if fragment := s.get("/today/count", "count"); !strings.Contains(fragment, ">"+strconv.Itoa(len(today.Due))+"<") {
		t.Errorf("/today/count = %q, want %d", fragment, len(today.Due))
	}
}

func TestAnUnreadableApplicationKeepsItsPlaceAndNoCount(t *testing.T) {
	s := startLists(t, fixture)
	page := s.get("/leads?app=SWE%2Fmalformed", "")
	rows, _ := listed(t, page)
	if !slices.Contains(rows, "SWE/malformed") {
		t.Fatalf("Leads lists %v without the unreadable one", rows)
	}
	for _, want := range []string{"Can’t read", "jobs/SWE/malformed/meta.yml · line ", "1 can’t be read", footCount(len(rows) - 1)} {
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
	s := startLists(t, root)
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
	if !strings.Contains(page, "Acme Example") || strings.Contains(page, "javascript:") {
		t.Error("the record is missing, or links an address that is not a web one")
	}
}

func TestTheAddressKeepsOnlyWhatTheScreenOffers(t *testing.T) {
	s := startLists(t, fixture)
	page := s.get("/leads?track=t%3ANothing&sort=sideways&view=elsewhere&q="+strings.Repeat("é", 300), "")
	at := html.UnescapeString(between(t, page, `class="record-page" data-url="`, `"`))
	u := parse(t, at)
	got := u.Query()
	if got.Has("track") || got.Has("sort") || got.Has("view") || len(got.Get("q")) != 200 {
		t.Errorf("the page's address is %v", got)
	}

	// A chosen Application is in the address; one the screen picked is marked, so that a
	// narrow window shows the list.
	first := s.get("/leads", "")
	rows, _ := listed(t, first)
	if !strings.Contains(first, `data-pane="list"`) || !strings.Contains(first, "list=1") {
		t.Error("a page with no choice does not show the list")
	}
	picked := s.get("/leads?app="+url.QueryEscape(rows[1]), "")
	if !strings.Contains(picked, `data-pane="record"`) || !strings.Contains(picked, `data-rolecall-app="`+rows[1]+`"`) {
		t.Errorf("%s is not the record", rows[1])
	}
}

// Each list comes back as it was left; Today starts fresh.
func TestListsKeepTheirFiltersBetweenScreens(t *testing.T) {
	s := startLists(t, fixture)
	s.get("/leads?q=fern&sort=company", "")
	s.get("/pipeline?view=closed", "")
	s.get("/submitted?view=rejected", "")
	s.get("/today?q=fern", "")
	masthead := html.UnescapeString(between(t, s.get("/drafts", ""), `<header class="masthead">`, `</header>`))
	for _, want := range []string{"q=fern", "sort=company", "view=closed"} {
		if !strings.Contains(masthead, want) {
			t.Errorf("the masthead lost %s", want)
		}
	}
	submitted := address(t, masthead, "href", "/submitted")
	if got := parse(t, submitted).Query().Get("view"); got != "rejected" {
		t.Errorf("the Submitted link has view %q, want rejected", got)
	}
	if !strings.Contains(masthead, `href="`+s.base+`/today"`) {
		t.Error("the Today link keeps a filter")
	}
}

func TestLiveRefreshReadsAgainAndSaysWhyTheRecordChanged(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	acme := filepath.Join(root, "jobs", "SWE", "acme", "meta.yml")
	write(t, acme, meta("Acme Example", "Lead"))
	write(t, filepath.Join(root, "jobs", "SWE", "beta", "meta.yml"), meta("Beta Example", "Lead"))
	s := startLists(t, root)
	s.get("/leads?app=SWE%2Facme", "")
	write(t, acme, meta("Acme Example", "Applied"))

	// htmx's request reads what the watcher vouches for, so it sees the change once that
	// has been told.
	var page string
	for wait := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		page = s.get("/leads?app=SWE%2Facme", "record-body")
		if rows, _ := listed(t, page); slices.Equal(rows, []string{"SWE/beta"}) {
			break
		}
		if time.Now().After(wait) {
			t.Fatal("the list never saw the change")
		}
	}
	if !strings.Contains(page, "Acme Example is no longer in this list · now in") || !strings.Contains(page, `data-rolecall-app="SWE/beta"`) {
		t.Error("the record changed with no reason given")
	}
	// It says where the record went, and links to it there.
	if !regexp.MustCompile(`now in <a class="link" href="/[^"]*/pipeline\?app=SWE%2Facme&amp;view=applied">Pipeline › Applied</a>`).MatchString(page) {
		t.Errorf("the notice does not link to where the record went:\n%s", between(t, page, `class="record-notice"`, "</p>"))
	}
}

// Stats links to /<screen>?app=<id>: each of those addresses shows that Application.
func TestEveryStatsLinkSelectsItsApplication(t *testing.T) {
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
		if !strings.Contains(page, `data-rolecall-app="`+id+`"`) || !strings.Contains(page, `data-pane="record"`) {
			t.Errorf("%s does not show %s", target, id)
		}
	}
}
