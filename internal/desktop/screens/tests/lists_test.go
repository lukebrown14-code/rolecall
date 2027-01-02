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
	env := tracker.Env{Rules: settings.Rules, Now: listNow, FollowUpDays: 14}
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

var leadViews = map[string]tracker.Place{"": tracker.PlaceLeads, "dismissed": tracker.PlaceDismissed, "filtered": tracker.PlaceFiltered}

// onList is what a place holds among apps.
func onList(apps []store.Application, place tracker.Place, env tracker.Env) []tracker.Entry {
	return slices.DeleteFunc(tracker.Entries(apps, nil, env), func(e tracker.Entry) bool { return !e.On(place, env.Now) })
}

func appsOf(entries []tracker.Entry) []store.Application {
	var out []store.Application
	for _, e := range entries {
		out = append(out, e.App)
	}
	return out
}

// Each tab of Leads holds its own, in its own order, and narrows and sorts as it is asked.
func TestEveryTabOfLeadsListsWhatTheRulesDo(t *testing.T) {
	t.Parallel()
	root := testenv.ImportedFixture(t, fixture)
	s := startLists(t, root)
	apps, env, tracks := facts(t, root)
	shown := 0
	for view, place := range leadViews {
		for _, track := range append([]string{"any"}, tracks...) {
			for sort, col := range map[string]string{"": tracker.ColEnded, "interest": tracker.ColInterest, "fit": tracker.ColFit, "newest": tracker.ColAdded, "company": tracker.ColRole} {
				params := url.Values{"view": {view}, "sort": {sort}}
				want := onList(apps, place, env)
				if track != "any" {
					params.Set("track", "t:"+track)
					want = slices.DeleteFunc(want, func(e tracker.Entry) bool { return e.App.Track != track })
				}
				if place == tracker.PlaceLeads {
					tracker.SortLeads(want, env)
				}
				if place != tracker.PlaceLeads || sort != "" {
					tracker.SortEntries(want, col, sort == "" || sort == "newest", env, nil)
				}
				page := s.get("/leads?"+params.Encode(), "")
				got, _ := listed(t, page)
				if !slices.Equal(got, ids(root, appsOf(want[:min(len(want), 20)]))) {
					t.Errorf("/leads?%s lists %v, want %v", params.Encode(), got, ids(root, appsOf(want)))
				}
				shown += len(got)
			}
		}
	}
	if shown == 0 {
		t.Fatal("no tab listed anything")
	}
	page := s.get("/leads", "")
	for view, place := range leadViews {
		label := map[string]string{"": "To decide", "dismissed": "Dismissed", "filtered": "Filtered"}[view]
		if want := label + ` <span class="count">` + strconv.Itoa(len(onList(apps, place, env))) + "</span>"; !strings.Contains(page, want) {
			t.Errorf("Leads does not say %s", want)
		}
	}
	if spine := between(t, page, `class="lead-count"`, "</a>"); !strings.Contains(spine, ">"+strconv.Itoa(len(onList(apps, tracker.PlaceLeads, env)))+"<") {
		t.Errorf("the spine counts %q Leads", spine)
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

// A record that cannot be read is out of the list and its counts. Search finds it by its folder.
func TestAnUnreadableLeadIsNotCountedAndIsFound(t *testing.T) {
	t.Parallel()
	root := testenv.ImportedFixture(t, fixture)
	s := startLists(t, root)
	before, _ := listed(t, s.get("/leads", ""))
	damage(t, root, "SWE/fern")
	page := s.get("/leads", "")
	rows, _ := listed(t, page)
	if slices.Contains(rows, "SWE/fern") || len(rows) != len(before)-1 {
		t.Fatalf("Leads lists %v, want %v without the unreadable one", rows, before)
	}
	says(t, page, strconv.Itoa(len(rows))+" Leads")
	says(t, s.get("/search?q=fern", ""), `id="found-SWE/fern"`, "Can’t be read", "/unreadable")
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
			res, page := s.fetch(s.base + screen + "?app=" + url.QueryEscape(id))
			if code := res.StatusCode; code != http.StatusOK && code != http.StatusSeeOther {
				t.Errorf("%s?app=%q: status %d", screen, id, res.StatusCode)
			}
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
	for id, want := range map[string]string{"local": "$110,000/year AUD<", "contract": "$900/day AUD · ~A$207k/yr", "overseas": "$100,000/year USD · ~A$155k/yr"} {
		says(t, between(t, m.get("/leads?open=SWE%2F"+id), `class="summary-row"`, "</tr>"), want)
	}
}
