package screens_test

import (
	"context"
	"fmt"
	"html"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/reporting"
	"github.com/lukebrown14-code/rolecall/internal/schedule"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// statsMoment is the day every Stats test reads its reports for, in the Owner's zone. The
// clock is fixed with screens.WithClock, so the page and the test read the same reports.
func statsMoment() time.Time { return time.Date(2026, 10, 1, 9, 30, 0, 0, time.UTC) }

// statsFollowUpDays is the period the fixture's config.toml sets.
const statsFollowUpDays = 14

// startStats is the Desktop app on fixtures/workspace with its clock fixed.
func startStats(t *testing.T) *run {
	t.Helper()
	return startStatsIn(t, fixture)
}

// startStatsIn is startStats on another Workspace, for the empty and escaped-text cases.
func startStatsIn(t *testing.T, root string) *run {
	t.Helper()
	workspace, err := store.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	server, err := screens.Listen(workspace, screens.WithClock(statsMoment), screens.WithFollowUpDays(statsFollowUpDays))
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
	return &run{t: t, server: server, host: link.Host, base: strings.TrimSuffix(link.Path, "/"), token: link.Query().Get("t"), handler: server.Handler()}
}

// statsMatches is every match of a pattern and its capture groups; nil when there are none.
func statsMatches(page, pattern string) [][]string {
	return regexp.MustCompile(pattern).FindAllStringSubmatch(page, -1)
}

// statsOne is the capture groups of a pattern that must match exactly once.
func statsOne(t *testing.T, page, pattern string) []string {
	t.Helper()
	found := statsMatches(page, pattern)
	if len(found) != 1 {
		t.Fatalf("the page matches %s %d times, want 1", pattern, len(found))
	}
	return found[0]
}

func statsInt(t *testing.T, s string) int {
	t.Helper()
	n, err := strconv.Atoi(s)
	if err != nil {
		t.Fatalf("%q is not a whole number", s)
	}
	return n
}

// Stats draws internal/reporting's and internal/schedule's figures, for All Tracks and for
// each Track, so the page and the core can never count differently.
func TestStatsNumbersAreTheReports(t *testing.T) {
	r := startStats(t)
	s, err := store.Open(fixture)
	if err != nil {
		t.Fatal(err)
	}
	all, err := s.Scan()
	if err != nil {
		t.Fatal(err)
	}
	listed, err := s.Tracks()
	if err != nil {
		t.Fatal(err)
	}
	now := statsMoment()

	tracks := append([]string{""}, tracker.Tracks(all, listed)...)
	if len(tracks) != 4 { // All, SWE, Platform and the legacy Unknown
		t.Fatalf("the fixture's Tracks are %v, want All and three", tracks)
	}
	for _, track := range tracks {
		name, target := "All Tracks", "/stats"
		if track != "" {
			name, target = track, "/stats?track="+url.QueryEscape(track)
		}
		t.Run(name, func(t *testing.T) {
			page := r.page(target)
			want := reporting.Build(statsOnTrack(all, track), now, statsFollowUpDays)
			statsCheckFunnel(t, page, want)
			statsCheckResponse(t, page, want)
			statsCheckWeeks(t, page, want)
			statsCheckTracks(t, page, want, listed, track)
			statsCheckNow(t, page, r.base, statsOnTrack(all, track), now)
			statsCheckClosure(t, page, want)
			statsCheckInsights(t, page, statsOnTrack(all, track))
			statsCheckUnreadable(t, page, want)
		})
	}
}

// statsOnTrack is the Applications one Track filter covers, malformed ones included.
func statsOnTrack(apps []store.Application, track string) []store.Application {
	if track == "" {
		return apps
	}
	var out []store.Application
	for _, a := range apps {
		if a.Track == track {
			out = append(out, a)
		}
	}
	return out
}

// The funnel: every rung's ever-reached count beside how many are there now.
func statsCheckFunnel(t *testing.T, page string, want reporting.StatsReport) {
	t.Helper()
	says(t, page, `<th scope="col">Ever reached</th><th scope="col">Current</th>`)
	rows := statsMatches(page, `(?s)<tr class="rung">\s*<th scope="row">([^<]+)</th>.*?<strong class="rung-count">(\d+)</strong>\s*</div>(?:\s*<small class="rung-note">([^<]*)</small>)?\s*</td>\s*<td class="rung-now">(\d+)</td>`)
	if len(rows) != len(want.Funnel) {
		t.Fatalf("the page draws %d rungs, reporting has %d", len(rows), len(want.Funnel))
	}
	noted := 0
	for i, m := range rows {
		step := want.Funnel[i]
		if m[1] != step.Status || statsInt(t, m[2]) != step.Count || statsInt(t, m[4]) != step.Current {
			t.Errorf("rung %d is %s %s ever, %s now; reporting says %s %d ever, %d now", i, m[1], m[2], m[4], step.Status, step.Count, step.Current)
		}
		// The note beside a rung is the one reporting.FunnelNote produces.
		wantNote := ""
		if i > 0 {
			wantNote = reporting.FunnelNote(step, want.Funnel[i-1].Status, i == 1)
		}
		if m[3] != wantNote {
			t.Errorf("rung %s note = %q, want %q", step.Status, m[3], wantNote)
		}
		if wantNote != "" {
			noted++
		}
	}
	if noted == 0 && want.Counted > 0 {
		t.Error("no rung carries a note")
	}
}

// The Response rate: the rate, the answered and eligible counts, and what was excluded.
func statsCheckResponse(t *testing.T, page string, want reporting.StatsReport) {
	t.Helper()
	rate := statsOne(t, page, `<strong class="rate">([^<]*)</strong>`)[1]
	if !want.Response.OK {
		if rate != "—" {
			t.Errorf("an empty denominator shows %q, want a dash", rate)
		}
		if !strings.Contains(page, "No eligible Applications yet.") {
			t.Error("the page does not say there is no denominator")
		}
		return
	}
	if got, want := rate, fmt.Sprintf("%d%%", want.Response.Rate); got != want {
		t.Errorf("the page shows %s, reporting says %s", got, want)
	}
	sentence := statsOne(t, page, `(\d+) of (\d+) eligible Applications reached Interviewing or Offer\.`)
	if statsInt(t, sentence[1]) != want.Response.Reached || statsInt(t, sentence[2]) != want.Response.Applied {
		t.Errorf("the page says %s of %s, reporting says %d of %d", sentence[1], sentence[2], want.Response.Reached, want.Response.Applied)
	}
	note := statsOne(t, page, `(\d+) too recent · (\d+) day window · (\d+) Applications counted`)
	if statsInt(t, note[1]) != want.Response.TooNew || statsInt(t, note[2]) != statsFollowUpDays || statsInt(t, note[3]) != want.Counted {
		t.Errorf("the page says %s too recent, %s day window, %s counted; reporting says %d, %d, %d", note[1], note[2], note[3], want.Response.TooNew, statsFollowUpDays, want.Counted)
	}
}

// Applied per week: twelve Monday-start columns, each count with its date, and the busiest
// week, the average and this week's count beside them.
func statsCheckWeeks(t *testing.T, page string, want reporting.StatsReport) {
	t.Helper()
	counts := statsMatches(page, `<span class="week-count">(\d+)</span>`)
	dates := statsMatches(page, `<small class="week-date">([^<]+)</small>`)
	labels := statsMatches(page, `<div class="week" role="img" aria-label="(\d+) applied in the week of ([^"]+)">`)
	if len(counts) != len(want.Weeks) || len(dates) != len(want.Weeks) || len(labels) != len(want.Weeks) {
		t.Fatalf("the page draws %d weeks with %d dates and %d accessible labels, reporting has %d", len(counts), len(dates), len(labels), len(want.Weeks))
	}
	for i, week := range want.Weeks {
		if statsInt(t, counts[i][1]) != week.Count {
			t.Errorf("week %d shows %s, reporting says %d", i, counts[i][1], week.Count)
		}
		if got, want := dates[i][1], week.Start.Format("2 Jan"); got != want {
			t.Errorf("week %d is dated %s, want %s", i, got, want)
		}
		if labels[i][1] != counts[i][1] || labels[i][2] != dates[i][1] {
			t.Errorf("week %d accessible label does not match its date and count", i)
		}
	}
	summary := reporting.SummariseWeeks(want.Weeks)
	figures := statsOne(t, page, `([\d.]+) this week · Peak (\d+) · ([\d.]+) per week`)
	if statsInt(t, figures[1]) != want.Weeks[len(want.Weeks)-1].Count || statsInt(t, figures[2]) != summary.Peak || figures[3] != fmt.Sprintf("%.1f", summary.Average) {
		t.Errorf("the page says %s this week, peak %s, %s per week; reporting says %d, %d, %.1f",
			figures[1], figures[2], figures[3], want.Weeks[len(want.Weeks)-1].Count, summary.Peak, summary.Average)
	}
}

// By Track: one row per Track with anything applied, and one line naming the rest; the
// whole table is absent on one Track.
func statsCheckTracks(t *testing.T, page string, want reporting.StatsReport, listed []string, track string) {
	t.Helper()
	if track != "" {
		if strings.Contains(page, "<h2>By Track</h2>") {
			t.Error("one Track still shows By Track")
		}
		return
	}
	if !strings.Contains(page, "<h2>By Track</h2>") {
		t.Fatal("All Tracks hides By Track")
	}
	sent, idle := reporting.OrderTracks(want.Tracks, listed)
	rows := statsMatches(page, `<tr><th scope="row">([^<]+)</th><td>(\d+)</td><td>(\d+)</td><td>(\d+)</td><td>([^<]*)</td></tr>`)
	if len(rows) != len(sent) {
		t.Fatalf("the page draws %d Track rows, reporting has %d", len(rows), len(sent))
	}
	for i, m := range rows {
		rate := "—"
		if sent[i].OK {
			rate = fmt.Sprintf("%d%%", sent[i].Rate)
		}
		if got := []string{html.UnescapeString(m[1]), m[2], m[3], m[4], m[5]}; got[0] != tracker.TrackLabel(sent[i].Track) ||
			statsInt(t, got[1]) != sent[i].Applied || statsInt(t, got[2]) != sent[i].Judged ||
			statsInt(t, got[3]) != sent[i].Responses || got[4] != rate {
			t.Errorf("Track row %d is %v, reporting says %s %d %d %d %s", i, got, sent[i].Track, sent[i].Applied, sent[i].Judged, sent[i].Responses, rate)
		}
	}
	if len(idle) == 0 {
		return
	}
	names := make([]string, 0, len(idle))
	for _, x := range idle {
		names = append(names, tracker.TrackLabel(x.Track))
	}
	if !strings.Contains(page, "No Applications sent: "+strings.Join(names, ", ")) {
		t.Errorf("the page does not name the idle Tracks %v", names)
	}
}

// Now: schedule's counts as a statement, and one row per item linking to its Application.
func statsCheckNow(t *testing.T, page, base string, apps []store.Application, now time.Time) {
	t.Helper()
	due := schedule.NowFor(apps, now, statsFollowUpDays, schedule.SoonDays)
	items := append(append(append([]store.Application{}, due.FollowUps...), due.NextSteps...), due.Closing...)
	phrases := 0
	if len(due.FollowUps) > 0 {
		phrases++
	}
	if len(due.NextSteps) > 0 {
		phrases++
	}
	if len(due.Closing) > 0 {
		phrases++
	}
	if phrases == 0 {
		if !strings.Contains(page, "Nothing wants doing today.") {
			t.Error("nothing is due, yet the page does not say so")
		}
	} else {
		statement := statsOne(t, page, `(?s)<p class="stats-statement">(.*?)</p>`)[1]
		links := statsMatches(statement, `<a href="([^"]*)">([^<]*)</a>`)
		if len(links) != phrases {
			t.Errorf("the statement has %d links, want %d", len(links), phrases)
		}
		if len(due.FollowUps) > 0 && !strings.Contains(statement, "on Pipeline") {
			t.Error("the follow-up count does not name Pipeline")
		}
		if len(due.Closing) > 0 && !strings.Contains(statement, "on Drafts") {
			t.Error("the closing count does not name Drafts")
		}
	}

	rows := statsMatches(page, `<a class="now-row" href="([^"]*)" title="([^"]*)"><strong>([^<]*)</strong><span class="now-task">([^<]*)</span></a>`)
	if len(rows) != len(items) {
		t.Fatalf("the page draws %d Now rows, schedule says %d", len(rows), len(items))
	}
	for i, m := range rows {
		x := items[i]
		screen := pipelineScreenPath
		switch x.Status {
		case store.StatusLead:
			screen = "/leads"
		case store.StatusDraft:
			screen = "/drafts"
		}
		rel, err := filepath.Rel(filepath.Join(fixture, "jobs"), x.Folder)
		if err != nil {
			t.Fatal(err)
		}
		want := base + screen + "?app=" + url.QueryEscape(filepath.ToSlash(rel))
		if m[1] != want {
			t.Errorf("Now row %d links to %q, want %q", i, m[1], want)
		}
		if html.UnescapeString(m[2]) != x.Title || html.UnescapeString(m[3]) != x.CompanyLabel() {
			t.Errorf("Now row %d is %q by %q, want %q by %q", i, m[3], m[2], x.CompanyLabel(), x.Title)
		}
		if html.UnescapeString(m[4]) == "" {
			t.Errorf("Now row %d has no task", i)
		}
	}
}

// pipelineScreenPath is the Pipeline screen's address, which a sent Application is on.
const pipelineScreenPath = "/pipeline"

// Closure: Closed (Rejected and Withdrawn), Dismissed, and where closed Applications ended.
func statsCheckClosure(t *testing.T, page string, want reporting.StatsReport) {
	t.Helper()
	if want.Closed == 0 && want.Dismissed == 0 {
		if !strings.Contains(page, "No Applications closed or dismissed yet.") {
			t.Error("nothing is closed, yet the page does not say so")
		}
		return
	}
	closed := statsOne(t, page, `Closed (\d+): Rejected (\d+) · Withdrawn (\d+)`)
	if statsInt(t, closed[1]) != want.Closed || statsInt(t, closed[2]) != want.Rejected || statsInt(t, closed[3]) != want.Withdrawn {
		t.Errorf("the page says closed %s: rejected %s, withdrawn %s; reporting says %d/%d/%d", closed[1], closed[2], closed[3], want.Closed, want.Rejected, want.Withdrawn)
	}
	dismissed := statsOne(t, page, `Dismissed (\d+), let go before applying`)
	if statsInt(t, dismissed[1]) != want.Dismissed {
		t.Errorf("the page says %s dismissed, reporting says %d", dismissed[1], want.Dismissed)
	}
	if len(want.DropOff) == 0 {
		if !strings.Contains(page, "No close reason recorded.") {
			t.Error("no close reason anywhere, yet the page does not say so")
		}
		return
	}
	dropped := statsOne(t, page, `(?s)<h3 class="stats-sub">Dropped off</h3>\s*<p class="stats-note">(.*?)</p>`)[1]
	for _, d := range want.DropOff {
		if !strings.Contains(dropped, strings.ToLower(tracker.CloseReasonLabel(d.Reason))+" "+strconv.Itoa(d.Count)) {
			t.Errorf("Dropped off does not count %q %d: %s", d.Reason, d.Count, dropped)
		}
	}
}

// Insights: the gaps fit.md names most, with how many name each and how many it unlocks.
func statsCheckInsights(t *testing.T, page string, apps []store.Application) {
	t.Helper()
	s, err := store.Open(fixture)
	if err != nil {
		t.Fatal(err)
	}
	gaps := s.CommonGaps(apps)
	if len(gaps) > 8 {
		gaps = gaps[:8]
	}
	rows := statsMatches(page, `<li><b>([^<]+)</b> <span class="insight-count">(\d+)</span> <span class="muted">· would unlock ([^<]*)</span></li>`)
	if len(rows) != len(gaps) {
		t.Fatalf("the page draws %d insights, store's gaps are %d", len(rows), len(gaps))
	}
	for i, m := range rows {
		if m[1] != gaps[i].Name || statsInt(t, m[2]) != gaps[i].Count {
			t.Errorf("insight %d is %s %s, store says %s %d", i, m[1], m[2], gaps[i].Name, gaps[i].Count)
		}
		want := fmt.Sprintf("%d Applications", gaps[i].Unlocks)
		if gaps[i].Unlocks == 1 {
			want = "1 Application"
		}
		if got := html.UnescapeString(m[3]); got != want {
			t.Errorf("insight %d unlocks %q, want %q", i, got, want)
		}
	}
	if len(gaps) == 0 && !strings.Contains(page, "No gaps recorded yet") {
		t.Error("no gaps, yet the page does not say so")
	}
}

// The page says how many unreadable records reporting left out.
func statsCheckUnreadable(t *testing.T, page string, want reporting.StatsReport) {
	t.Helper()
	if want.Malformed == 0 {
		if strings.Contains(page, "Not counted:") {
			t.Error("the page counts unreadable records where there are none")
		}
		return
	}
	if !strings.Contains(page, fmt.Sprintf("Not counted: %d unreadable Application", want.Malformed)) {
		t.Errorf("the page does not name %d unreadable Applications", want.Malformed)
	}
}

// The Track filter lives in the URL, By Track is hidden on one Track, and the report
// re-fetches itself when an Application changes.
func TestStatsTrackFilterAndLiveRefresh(t *testing.T) {
	r := startStats(t)
	all := r.page("/stats")
	if !strings.Contains(all, `<h2>By Track</h2>`) {
		t.Error("All Tracks hides By Track")
	}
	if !strings.Contains(all, `<option value="" selected>All Tracks</option>`) {
		t.Error("the Track select does not open on All Tracks")
	}
	// The filter form asks for the report alone and keeps the address in the URL.
	for _, mark := range []string{
		`method="get" action="` + r.base + `/stats"`,
		`hx-target="#stats-report"`, `hx-select="#stats-report"`, `hx-swap="outerHTML"`,
		`hx-push-url="true"`, `hx-trigger="change"`,
	} {
		if !strings.Contains(all, mark) {
			t.Errorf("the Track filter lacks %s", mark)
		}
	}
	// The report re-fetches itself when any Application changes, keeping the filter.
	for _, mark := range []string{
		`id="stats-report"`, `hx-trigger="rolecall:refresh"`, `data-rolecall-apps`,
		`hx-select="#stats-report"`, `hx-swap="outerHTML"`, `hx-disinherit="hx-target hx-select hx-swap"`,
		`hx-get="` + r.base + `/stats"`,
	} {
		if !strings.Contains(all, mark) {
			t.Errorf("the report lacks %s", mark)
		}
	}

	one := r.page("/stats?track=SWE")
	if strings.Contains(one, "<h2>By Track</h2>") {
		t.Error("one Track still shows By Track")
	}
	if !strings.Contains(one, `<option value="SWE" selected>SWE</option>`) {
		t.Error("the Track select does not keep the URL's Track")
	}
	if !strings.Contains(one, `hx-get="`+r.base+`/stats?track=SWE"`) {
		t.Error("the report does not keep the Track filter when it re-fetches itself")
	}

	// A Track that has gone falls back to All, so a stale address hides nothing.
	stale := r.page("/stats?track=Gone")
	if !strings.Contains(stale, `<h2>By Track</h2>`) || !strings.Contains(stale, `<option value="" selected>All Tracks</option>`) {
		t.Error("a Track the filter does not offer does not fall back to All Tracks")
	}
}

// The sections are laid out as the approved design: the funnel and the Response rate, the
// weekly chart and By Track, then Now across the row, then Closure and Insights.
func TestStatsLayoutOrder(t *testing.T) {
	r := startStats(t)
	page := r.page("/stats")
	order := []string{"<h2>Progress by Status</h2>", "<h2>Response rate</h2>", "<h2>Applied per week</h2>", "<h2>By Track</h2>", "<h2>Now</h2>", "<h2>Closure</h2>", "<h2>Insights</h2>"}
	at := 0
	for _, mark := range order {
		i := strings.Index(page[at:], mark)
		if i < 0 {
			t.Fatalf("the page has no %s after the rest", mark)
		}
		at += i
	}
	// Now links to Today, and the report is a whole page's worth of figures in one element.
	if !strings.Contains(page, `<a class="link" href="`+r.base+`/today">Open Today</a>`) {
		t.Error("Now does not link to Today")
	}
}

// A Workspace with no Applications says so and offers Add.
func TestStatsEmptyWorkspace(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "jobs"), 0o755); err != nil {
		t.Fatal(err)
	}
	r := startStatsIn(t, root)
	page := r.page("/stats")
	if !strings.Contains(page, "No Applications yet") {
		t.Error("an empty Workspace does not say so")
	}
	if !strings.Contains(page, `class="button-primary" hx-get="`+r.base+`/leads/add" hx-target="#dialog-body">＋ Add a Lead`) {
		t.Error("an empty Workspace does not offer Add as the primary button")
	}
	if strings.Contains(page, "<h2>By Track</h2>") {
		t.Error("an empty Workspace draws By Track")
	}
}

// Text from the Workspace is text on the page, whatever it holds: company names and titles
// are untrusted, and html/template escapes them.
func TestStatsEscapesWorkspaceText(t *testing.T) {
	t.Parallel()
	root := filepath.Join(t.TempDir(), "ws")
	if err := os.CopyFS(root, os.DirFS(fixture)); err != nil {
		t.Fatal(err)
	}
	// A fictional Lead, due for a follow-up, whose company and title are markup.
	meta := "schema: 1\n" +
		"title: <img src=x onerror=alert(1)>\n" +
		"company: \"<b>Bold</b> & Co\"\n" +
		"track: SWE\n" +
		"status_log:\n  - {status: Applied, at: 2026-01-01}\n"
	if err := os.WriteFile(filepath.Join(root, "jobs", "SWE", "fern", "meta.yml"), []byte(meta), 0o600); err != nil {
		t.Fatal(err)
	}
	r := startStatsIn(t, root)
	page := r.page("/stats")
	if strings.Contains(page, "<img") || strings.Contains(page, "<b>Bold</b>") {
		t.Error("the Workspace's text is drawn as markup")
	}
	for _, want := range []string{"&lt;img src=x onerror=alert(1)&gt;", "&lt;b&gt;Bold&lt;/b&gt; &amp; Co"} {
		if !strings.Contains(page, want) {
			t.Errorf("the page does not hold %s", want)
		}
	}
}

// An empty denominator shows a dash, not a zero: a Workspace with nothing applied has no
// Response rate to give.
func TestStatsEmptyDenominatorIsADash(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.MkdirAll(filepath.Join(root, "jobs", "SWE", "lead"), 0o755); err != nil {
		t.Fatal(err)
	}
	meta := "schema: 1\ntitle: Platform Engineer\ncompany: Fern Systems\ntrack: SWE\nstatus_log:\n  - {status: Lead, at: 2026-09-24T01:00:00Z}\n"
	if err := os.WriteFile(filepath.Join(root, "jobs", "SWE", "lead", "meta.yml"), []byte(meta), 0o600); err != nil {
		t.Fatal(err)
	}
	r := startStatsIn(t, root)
	page := r.page("/stats")
	if !strings.Contains(page, `<strong class="rate">—</strong>`) {
		t.Error("an empty denominator does not show a dash")
	}
	if !strings.Contains(page, "No eligible Applications yet.") {
		t.Error("the page does not say why there is no rate")
	}
	// A Track with nothing applied is named on one line, not drawn as a row of zeros.
	if !strings.Contains(page, "No Applications sent: SWE") {
		t.Error("the page does not name the Track with nothing applied")
	}
	if strings.Contains(page, `<table class="tracks">`) {
		t.Error("the Track table draws a row where there is nothing to show")
	}
}

// The page asks for no script or style of its own, and every address is built with path.
func TestStatsHasNoInlineScriptOrStyle(t *testing.T) {
	r := startStats(t)
	cookie := r.signIn()
	res := r.send(http.MethodGet, "/stats", func(q *http.Request) { q.AddCookie(cookie) })
	if res.StatusCode != http.StatusOK {
		t.Fatalf("GET /stats: status %d, want 200", res.StatusCode)
	}
	page := body(t, res)
	if found := regexp.MustCompile(`(?i)<[^>]*\s(style|on[a-z]+)\s*=|<style|<script>|javascript:`).FindString(page); found != "" {
		t.Errorf("Stats has inline script or style: %s", found)
	}
	if !strings.Contains(page, `<link rel="stylesheet" href="`+r.base+`/static/screens/stats.css">`) {
		t.Error("Stats does not load its own stylesheet")
	}
}
