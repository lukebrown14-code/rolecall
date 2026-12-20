package web

import (
	"fmt"
	"html/template"
	"math"
	"net/http"
	"net/url"
	"path/filepath"
	"strings"
	"time"

	apprules "github.com/lukebrown14-code/rolecall/internal/app"
	"github.com/lukebrown14-code/rolecall/internal/reporting"
	"github.com/lukebrown14-code/rolecall/internal/schedule"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// The Stats screen (docs/reference/spec.md "Stats screen", DESIGN.md "Secondary workspaces" and
// "Reports"): server-drawn HTML and CSS, with no chart library and no script of its own.
// Every figure comes from internal/reporting and internal/schedule; this file lays them
// out and counts nothing itself. The Track filter is kept in the URL as ?track=, and live
// refresh re-fetches the report when an Application changes.
//
// Layout, as the approved design: the funnel and the Response rate on the left, the weekly
// chart and By Track on the right, Now across the row, then Closure and Insights.

// statsPage draws the Stats screen (GET /stats).
func (a *app) statsPage(w http.ResponseWriter, q *http.Request, t *template.Template) {
	// As on the list screens, a page load reads the Workspace again and htmx's requests use
	// what the watcher vouches for.
	a.render(w, t, statsScreen, a.statsView(q.URL.Query(), q.Header.Get("HX-Request") == ""))
}

// statsView is everything the Stats template draws.
type statsView struct {
	// Problem, when set, is a Workspace the page could not read: the page says so alone.
	Problem string
	// Track is the filter's select, TrackName the chosen Track ("" on All).
	Track     selectBox
	TrackName string
	// AddHref is the Add dialog's address (internal/web/README.md's dialog pattern).
	AddHref string
	// Empty is a Workspace or Track with no Application to report on.
	Empty     bool
	EmptyText string
	// Report is reporting's value for the Applications after the Track filter.
	Report reporting.StatsReport
	// ReportHref re-fetches this report, with the Track filter, on live refresh.
	ReportHref string
	// FollowUpDays is the Owner's Follow-up period, as the page says it in words.
	FollowUpDays int
	// Funnel is the ever-reached rungs, each with the strip it draws.
	Funnel []statsRung
	// Weeks is the weekly chart, ThisWeek its current week's count, and WeekSummary the
	// figures beside it.
	Weeks       []statsWeek
	ThisWeek    int
	WeekSummary reporting.WeeksSummary
	// ByTrack draws the per-track table; the design hides it on one Track.
	ByTrack    bool
	TrackRows  []statsTrackRow
	IdleTracks string
	// Now is what wants doing today, from internal/schedule.
	Now statsNow
	// Closure is Closed, Dismissed and where closed Applications ended.
	Closure statsClosure
	// Insights is the gaps fit.md names most.
	Insights []statsInsight
	// Unreadable names the Applications reporting left out, "" when it left out none.
	Unreadable string
}

// FunnelSkips reports a rung that holds Applications which skipped the one above it, so
// a bar can outgrow the bar above it and the caption says that any Status can be a start.
func (v statsView) FunnelSkips() bool {
	for i, step := range v.Report.Funnel {
		if i > 0 && step.Skipped > 0 {
			return true
		}
	}
	return false
}

// statsRung is one rung of the ever-reached funnel: the Status, how many Applications ever
// reached it, how many are at it now, and the strip's segments. Every rung shares one
// denominator (the busiest rung), as DESIGN.md's "Reports" asks, so the rungs compare.
type statsRung struct {
	Status string
	Ever   int
	Now    int
	// Note says how the rung relates to the one above (reporting.FunnelNote), "" for the
	// first rung and where there is nothing true to say.
	Note     string
	Segments []bool
}

// statsWeek is one column of the weekly chart: the Monday it starts on, its count, and the
// bar's height as a level (the Content-Security-Policy allows no inline style).
type statsWeek struct {
	Start string // "2 Jan"
	Count int
	Level int
}

// statsTrackRow is one row of the By Track table.
type statsTrackRow struct {
	Track     string
	Applied   int
	Judged    int
	Responses int
	Rate      string // "33%", or "—" when nothing is eligible
}

// statsNow is what wants doing today (internal/schedule): the counts as a statement, each
// with the screen that lists it, and one row per item, linking to its Application.
type statsNow struct {
	Phrases []statsPhrase
	Rows    []statsNowRow
}

// statsPhrase is one count of what wants doing today and the screen that lists it.
type statsPhrase struct {
	Text, Href string
}

// statsNowRow is one Application that wants doing today.
type statsNowRow struct {
	Href, Company, Title, Task string
}

// statsClosure is the closure section: Closed (Rejected and Withdrawn) and Dismissed, then
// where the closed Applications ended, by close_reason.
type statsClosure struct {
	Closed, Rejected, Withdrawn, Dismissed int
	Reasons                                []statsReason
	// NoReason is how many closed Applications carry no close_reason.
	NoReason int
	// None is a report with nothing closed and nothing dismissed.
	None bool
	// Recorded is whether any closed Application has a close_reason, so the page shows the
	// reasons only when there are some.
	Recorded bool
}

// statsReason is one close_reason and how many closed Applications carry it.
type statsReason struct {
	Label string
	Count int
}

// statsInsight is one gap fit.md names most, with how many Applications name it and how
// many it would unlock.
type statsInsight struct {
	Name    string
	Count   int
	Unlocks string // "1 Application" or "3 Applications"
}

// statsTopGaps is how many gaps the Insights panel lists.
const statsTopGaps = 8

// statsWeekLevels is how many bar heights the weekly chart draws. The count is printed
// above each bar, so the bar shows the shape; a height is a class because the page may
// carry no inline style.
const statsWeekLevels = 8

// statsView builds the page for one set of query values. Nothing here counts or rates
// anything: it filters the Applications by the URL's Track, asks internal/reporting and
// internal/schedule for the figures, and formats them.
func (a *app) statsView(q url.Values, fresh bool) statsView {
	now := a.clock()
	apps, err := a.applications(fresh)
	if err != nil {
		return statsView{Problem: err.Error(), AddHref: a.statsAddHref()}
	}
	tracks, err := a.workspace.Tracks()
	if err != nil {
		// A workspace.json this build cannot read: the filter still offers every Track a
		// row is on, so nothing is hidden, and the Settings screen explains the file.
		tracks = nil
	}

	options := []choice{{Value: "", Label: "All Tracks"}}
	for _, track := range apprules.Tracks(apps, tracks) {
		options = append(options, choice{Value: track, Label: apprules.TrackLabel(track)})
	}
	chosen := q.Get(paramTrack)
	if !statsHasChoice(options, chosen) {
		chosen = ""
	}
	on := statsApplications(apps, chosen)
	days := a.statsFollowUpDays()
	report := reporting.Build(on, now, days)
	summary := reporting.SummariseWeeks(report.Weeks)

	view := statsView{
		Track:        selectBox{ID: paramTrack, Name: paramTrack, Label: wordTrack, Options: options, Selected: chosen, Bare: true},
		TrackName:    chosen,
		AddHref:      a.statsAddHref(),
		Empty:        report.Counted == 0,
		EmptyText:    statsEmptyText(chosen),
		Report:       report,
		ReportHref:   a.statsReportHref(chosen),
		FollowUpDays: days,
		Funnel:       statsFunnel(report),
		Weeks:        statsWeeks(report, summary),
		WeekSummary:  summary,
		ByTrack:      chosen == "",
		Closure:      statsClosureOf(report),
		Insights:     a.statsInsights(on),
		Now:          a.statsNow(on, now, days),
		Unreadable:   statsUnreadable(report.Malformed),
	}
	view.TrackRows, view.IdleTracks = statsTrackRows(report, tracks)
	if n := len(report.Weeks); n > 0 {
		view.ThisWeek = report.Weeks[n-1].Count
	}
	return view
}

// statsReportHref is the address the report re-fetches itself from, keeping the Track
// filter: live refresh asks for the same page and takes #stats-report out of it.
func (a *app) statsReportHref(chosen string) string {
	href := a.path(statsScreen.Path)
	if chosen != "" {
		href += "?track=" + url.QueryEscape(chosen)
	}
	return href
}

// statsApplications is the Applications one Track filter covers, malformed ones included
// so reporting can say how many it left out. chosen is "" on All.
func statsApplications(apps []store.Application, chosen string) []store.Application {
	if chosen == "" {
		return apps
	}
	var out []store.Application
	for _, x := range apps {
		if x.Track == chosen {
			out = append(out, x)
		}
	}
	return out
}

// statsHasChoice reports whether a select's options hold a value.
func statsHasChoice(options []choice, value string) bool {
	for _, o := range options {
		if o.Value == value {
			return true
		}
	}
	return false
}

// statsEmptyText is what the page says when there is nothing to report on.
func statsEmptyText(chosen string) string {
	if chosen != "" {
		return "No Applications in " + apprules.TrackLabel(chosen)
	}
	return "No Applications yet"
}

// statsFunnel is the ever-reached funnel: one rung per Status, its count and how many are
// at it now, and a strip scaled to the busiest rung.
func statsFunnel(report reporting.StatsReport) []statsRung {
	most := 0
	for _, step := range report.Funnel {
		most = max(most, step.Count)
	}
	rungs := make([]statsRung, len(report.Funnel))
	for i, step := range report.Funnel {
		rungs[i] = statsRung{
			Status:   step.Status,
			Ever:     step.Count,
			Now:      step.Current,
			Segments: reportRow{Count: step.Count, Total: most}.Segments(),
		}
		if i > 0 {
			rungs[i].Note = reporting.FunnelNote(step, report.Funnel[i-1].Status, i == 1)
		}
	}
	return rungs
}

// statsWeeks is the weekly chart: every week reporting drew, with its bar's height level.
func statsWeeks(report reporting.StatsReport, summary reporting.WeeksSummary) []statsWeek {
	weeks := make([]statsWeek, len(report.Weeks))
	for i, week := range report.Weeks {
		weeks[i] = statsWeek{Start: week.Start.Format("2 Jan"), Count: week.Count, Level: statsWeekLevel(week.Count, summary.Peak)}
	}
	return weeks
}

// statsWeekLevel is one week's bar as a height: an empty week draws none, and a week with
// any Applied is at least the lowest bar, so "some" never reads as none.
func statsWeekLevel(count, peak int) int {
	if count <= 0 || peak <= 0 {
		return 0
	}
	level := int(math.Ceil(float64(count) * statsWeekLevels / float64(peak)))
	return min(max(level, 1), statsWeekLevels)
}

// statsTrackRows is the By Track table: the Tracks with anything applied, busiest first
// (reporting.OrderTracks), and one line naming the rest. The table is hidden on one Track.
func statsTrackRows(report reporting.StatsReport, tracks []string) (rows []statsTrackRow, idleText string) {
	sent, idle := reporting.OrderTracks(report.Tracks, tracks)
	rows = make([]statsTrackRow, 0, len(sent))
	for _, t := range sent {
		row := statsTrackRow{Track: apprules.TrackLabel(t.Track), Applied: t.Applied, Judged: t.Judged, Responses: t.Responses, Rate: "—"}
		if t.OK {
			row.Rate = fmt.Sprintf("%d%%", t.Rate)
		}
		rows = append(rows, row)
	}
	if len(idle) == 0 {
		return rows, ""
	}
	names := make([]string, 0, len(idle))
	for _, t := range idle {
		names = append(names, apprules.TrackLabel(t.Track))
	}
	return rows, "No Applications sent: " + strings.Join(names, ", ")
}

// statsClosureOf is the closure section from the report.
func statsClosureOf(report reporting.StatsReport) statsClosure {
	out := statsClosure{
		Closed: report.Closed, Rejected: report.Rejected, Withdrawn: report.Withdrawn,
		Dismissed: report.Dismissed, NoReason: report.Unrecorded,
		None: report.Closed == 0 && report.Dismissed == 0, Recorded: len(report.DropOff) > 0,
	}
	for _, d := range report.DropOff {
		// In words, lower case mid-line: "no response 4 · after screen 2 · no reason 1".
		out.Reasons = append(out.Reasons, statsReason{Label: strings.ToLower(apprules.CloseReasonLabel(d.Reason)), Count: d.Count})
	}
	return out
}

// statsUnreadable names how many Applications reporting left out because they could not
// be read, so the page's counts reconcile with the lists that show them as rows.
func statsUnreadable(n int) string {
	if n == 0 {
		return ""
	}
	return statsPlural(n, "unreadable Application", "unreadable Applications") + ", listed as Can’t read"
}

// statsNow is what wants doing today, from internal/schedule: the counts as a statement,
// each linking to the screen that lists it, and one row per item, linking to its
// Application.
func (a *app) statsNow(apps []store.Application, now time.Time, days int) statsNow {
	due := schedule.NowFor(apps, now, days, schedule.SoonDays)
	var out statsNow
	if n := len(due.FollowUps); n > 0 {
		out.Phrases = append(out.Phrases, statsPhrase{
			Text: fmt.Sprintf("%s on %s", statsPlural(n, "follow-up due", "follow-ups due"), pipelineScreen.Name),
			Href: a.path(pipelineScreen.Path),
		})
	}
	if n := len(due.NextSteps); n > 0 {
		out.Phrases = append(out.Phrases, statsPhrase{
			Text: fmt.Sprintf("%s within %d days on %s", statsPlural(n, "next step", "next steps"), schedule.SoonDays, pipelineScreen.Name),
			Href: a.path(pipelineScreen.Path),
		})
	}
	if n := len(due.Closing); n > 0 {
		out.Phrases = append(out.Phrases, statsPhrase{
			Text: fmt.Sprintf("%d closing within %d days on %s", n, schedule.SoonDays, draftsScreen.Name),
			Href: a.path(draftsScreen.Path),
		})
	}
	for _, x := range due.FollowUps {
		out.Rows = append(out.Rows, a.statsNowRow(x, "Follow up"))
	}
	for _, x := range due.NextSteps {
		out.Rows = append(out.Rows, a.statsNowRow(x, statsNextStep(x.NextStep, now)))
	}
	for _, x := range due.Closing {
		out.Rows = append(out.Rows, a.statsNowRow(x, "Closes "+statsDay(x.Closes, now)))
	}
	return out
}

// statsNowRow is one Now row: the Application as its link shows it, and what is due.
func (a *app) statsNowRow(x store.Application, task string) statsNowRow {
	return statsNowRow{Href: a.statsApplicationHref(x), Company: x.CompanyLabel(), Title: x.Title, Task: task}
}

// statsNextStep names a next step as its row shows it: what the Owner does next, then when
// ("Phone screen · 3 Dec · 10am").
func statsNextStep(ns *store.NextStep, now time.Time) string {
	what := nextStepName
	if ns != nil && ns.What != "" {
		what = ns.What
	}
	if ns == nil {
		return what
	}
	when := statsDay(ns.Day(), now)
	if at := ns.Time(); at != "" {
		when += " · " + at
	}
	return what + " · " + when
}

// statsDay is a date-only field as the page shows it ("3 Dec"), in the Owner's zone.
func statsDay(date string, now time.Time) string {
	day, ok := store.LocalDay(date, now.Location())
	if !ok {
		return date
	}
	return day.Format("2 Jan")
}

// statsApplicationHref is the address of one Application on the screen that lists it, as
// the frame section of internal/web/README.md words it: the screen's full page with the
// Application chosen. The list screens are built alongside this one, so the address here is
// the README's own example, /<screen>?app=<id>, with the id the Application's folder under
// jobs/ ("SWE/fern"). A sent Application is on Pipeline; a Lead or Draft is on its own
// screen.
func (a *app) statsApplicationHref(x store.Application) string {
	screen := pipelineScreen.Path
	switch x.Status {
	case store.StatusLead:
		screen = leadsScreen.Path
	case store.StatusDraft:
		screen = draftsScreen.Path
	}
	return a.path(screen) + "?app=" + url.QueryEscape(statsApplicationID(a.workspace.Root(), x.Folder))
}

// statsApplicationID is an Application as the pages name it: its folder under jobs/,
// slashed. The folder is the one thing every page can agree on.
func statsApplicationID(root, folder string) string {
	rel, err := filepath.Rel(filepath.Join(root, "jobs"), folder)
	if err != nil {
		return filepath.ToSlash(folder)
	}
	return filepath.ToSlash(rel)
}

// statsAddHref is the Add dialog's address. The README's dialog pattern serves one Add
// form for every screen that offers it; the Leads screen owns the form, so Stats asks it
// for the same dialog rather than keeping a second one.
func (a *app) statsAddHref() string { return a.path("/leads/add") }

// statsFollowUpDays is the Owner's Follow-up period, or reporting's default when none was
// set. reporting.Build and schedule.NowFor must read the same number, so the Desktop app,
// MCP server and `rolecall now` never count differently.
func (a *app) statsFollowUpDays() int {
	// config.toml is read afresh, so a change in Settings reaches Today, Pipeline and Stats
	// at once; the value serve read at start is the fallback when there is no machine.
	if days := a.liveFollowUpDays(); days > 0 {
		return days
	}
	if a.followUpDays > 0 {
		return a.followUpDays
	}
	return reporting.DefaultFollowUpDays
}

// statsInsights is the gaps fit.md names most, with how many Applications name each and
// how many not Dismissed it would unlock, read via store's CommonGaps rule.
func (a *app) statsInsights(apps []store.Application) []statsInsight {
	gaps := a.workspace.CommonGaps(apps)
	if len(gaps) > statsTopGaps {
		gaps = gaps[:statsTopGaps]
	}
	out := make([]statsInsight, 0, len(gaps))
	for _, g := range gaps {
		out = append(out, statsInsight{Name: g.Name, Count: g.Count, Unlocks: statsPlural(g.Unlocks, "Application", "Applications")})
	}
	return out
}

// statsPlural is a count and its wording: "1 Application", "3 Applications".
func statsPlural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return fmt.Sprintf("%d %s", n, many)
}
