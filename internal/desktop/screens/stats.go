package screens

import (
	"cmp"
	"fmt"
	"html/template"
	"math"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/reporting"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// How it's going: plain sentences first, with the figures folded behind them. Nothing here is a
// score. Every figure comes from internal/reporting; this file words them. The Track filter is kept
// in the URL as ?track=, and live refresh re-fetches the report when an Application changes.

func (a *app) statsPage(w http.ResponseWriter, q *http.Request, t *template.Template) {
	// As on the list screens, a page load reads the Workspace again and htmx's requests use
	// what the watcher vouches for.
	a.render(w, t, statsScreen, a.statsView(q.URL.Query(), q.Header.Get("HX-Request") == ""))
}

// statsView is everything the template draws.
type statsView struct {
	Problem    string // a Workspace that could not be read: the page says so alone
	ReportHref string // re-fetches this report, with the Track filter, on live refresh
	Track      *selectBox
	Empty      *emptyState
	Statement  []phrase
	Parts      []statsPart
	Unread     *link
}

// statsPart is one thing the record shows: a sentence, then what is behind it.
type statsPart struct {
	ID, Title string
	Says      string
	Weeks     *statsChart
	More      string // what opens the figures
	Note      string // how they are counted
	Table     *statsTable
	Tally     []statsTally
	Link      *link
}

// statsChart is the applications sent in each week. Heights are classes, because a page may carry no
// inline style: Tall is the chart's, and a week's Level is out of chartLevels.
type statsChart struct {
	Label string
	Tall  int
	Weeks []statsWeek
}

type statsWeek struct {
	Count, Level int
	Title        string
	Day          string // under every other week
	Half         bool   // left out when there is little room
	Current      bool
}

const (
	chartLevels = 12
	chartTall   = 4 // from this many in one week on, every chart is as tall
	fullWeeks   = 8 // what the average is over
)

type statsTable struct {
	Heads []string
	Rows  []statsRow
}

type statsRow struct {
	Name  string
	Cells []link
}

type statsTally struct {
	link
	Count int
}

const (
	// topGaps is how many gaps the page lists.
	topGaps = 8
	// trackEnough is how many applications a Track needs before its rate means anything, and
	// trackApart how many points two rates must differ by.
	trackEnough = 5
	trackApart  = 10

	pair     = 2 // the fewest that can be compared
	dayEvery = 4 // weeks between the days named when there is little room

	wordGaps = "Gaps"
)

func (a *app) statsView(q url.Values, fresh bool) statsView {
	apps, err := a.applications(fresh)
	if err != nil {
		return statsView{Problem: err.Error()}
	}
	if len(apps) == 0 {
		return statsView{ReportHref: a.path(statsScreen.Path), Empty: &emptyState{Heading: "Nothing to report yet",
			Text:    "Figures appear once you have sent an application. Rolecall does not score you.",
			Primary: &emptyAction{Label: wordAddLead, Get: a.path(addPath)}}}
	}
	// A workspace.json this build cannot read: the filter still offers every Track a record is on.
	listed, _ := a.workspace.Tracks()
	tracks := tracker.Tracks(apps, listed)
	chosen := q.Get(paramTrack)
	on := apps
	if slices.Contains(tracks, chosen) {
		on = slices.DeleteFunc(slices.Clone(apps), func(x store.Application) bool { return x.Track != chosen })
	} else {
		chosen = ""
	}

	box := selectBox{ID: paramTrack, Name: paramTrack, Label: wordTrack, Options: []choice{{Label: wordAllTracks}}, Selected: chosen, Bare: true}
	for _, track := range tracks {
		box.Options = append(box.Options, choice{Value: track, Label: tracker.TrackLabel(track)})
	}
	d := statsDrawing{app: a, track: chosen, days: a.followUpPeriod(), apps: on}
	d.report = reporting.Build(on, a.clock(), d.days)
	view := statsView{Track: &box, ReportHref: a.path(statsScreen.Path), Statement: d.statement()}
	if chosen != "" {
		view.ReportHref += "?" + url.Values{paramTrack: {chosen}}.Encode()
	}
	if d.report.Malformed > 0 {
		view.Unread = &link{Label: counted(d.report.Malformed, "record", "records") + " can’t be read, so " + isAre(d.report.Malformed, "it is", "they are") + " not counted.", Href: a.path(unreadablePath)}
	}
	// With nothing old enough to judge, one honest sentence and no empty charts.
	if d.report.Response.Applied == 0 {
		return view
	}
	view.Parts = append(view.Parts, d.weeks())
	if chosen == "" && len(tracks) > 1 {
		view.Parts = append(view.Parts, d.byTrack(tracks))
	}
	view.Parts = append(view.Parts, d.howFar())
	if d.report.Closed > 0 {
		view.Parts = append(view.Parts, d.ended())
	}
	if gaps := a.workspace.CommonGaps(on); len(gaps) > 0 {
		view.Parts = append(view.Parts, d.gaps(gaps[:min(len(gaps), topGaps)]))
	}
	return view
}

// statsDrawing words one report.
type statsDrawing struct {
	app    *app
	track  string
	days   int
	apps   []store.Application
	report reporting.StatsReport
}

// list is All applications, narrowed to what a figure counted.
func (d statsDrawing) list(view string, asks map[string]string) string {
	st := listState{view: view, asks: asks}
	if d.track != "" {
		st.track = trackPrefix + d.track
	}
	return d.app.address(allScreen, st)
}

func (d statsDrawing) statement() []phrase {
	r := d.report.Response
	switch {
	case r.Applied == 0 && r.TooNew == 0:
		return []phrase{words(fmt.Sprintf("Nothing has been sent yet. This page starts %d days after your first application.", d.days))}
	case r.Applied == 0:
		return []phrase{words(counted(r.TooNew, "application is", "applications are") + fmt.Sprintf(" too recent to judge. One counts %d days after you send it.", d.days))}
	}
	var out []phrase
	if r.Applied == 1 {
		did := "has not led"
		if r.Reached > 0 {
			did = "led"
		}
		out = []phrase{words("The one application old enough to count " + did + " to an interview or offer.")}
	} else {
		out = []phrase{{Text: fmt.Sprintf("%d of %d", r.Reached, r.Applied), Strong: true}, words(fmt.Sprintf(" applications led to an interview or offer (%d%%).", r.Rate))}
	}
	if r.TooNew > 0 {
		out = append(out, words(" "+counted(r.TooNew, "more is", "more are")+" too recent to count."))
	}
	return out
}

func isAre(n int, one, many string) string {
	if n == 1 {
		return one
	}
	return many
}

func (d statsDrawing) weeks() statsPart {
	all := d.report.Weeks
	last := len(all) - 1
	peak, sent := 1, 0
	for i, week := range all {
		peak = max(peak, week.Count)
		if i < last && i >= last-fullWeeks {
			sent += week.Count
		}
	}
	chart := &statsChart{Tall: min(peak, chartTall)}
	said := make([]string, 0, len(all))
	for i, week := range all {
		on := week.Start.Format("2 Jan")
		said = append(said, on+" "+strconv.Itoa(week.Count))
		w := statsWeek{Count: week.Count, Level: int(math.Ceil(float64(week.Count*chartLevels) / float64(peak))), Title: "Week of " + on + ": " + strconv.Itoa(week.Count) + " sent"}
		switch {
		case i == last:
			w.Current, w.Day, w.Title = true, "This week", w.Title+" so far"
		case i%2 == 0 && i < last-1:
			w.Day, w.Half = on, i%dayEvery != 0
		}
		chart.Weeks = append(chart.Weeks, w)
	}
	chart.Label = "Applications sent each week: " + strings.Join(said, ", ")
	average := strings.TrimSuffix(fmt.Sprintf("%.1f", float64(sent)/fullWeeks), ".0")
	return statsPart{ID: "weeks", Title: "Each week", Says: "You sent " + average + " a week over the last eight full weeks.", Weeks: chart}
}

// byTrack compares the two Tracks that do best, and says when there is too little to go on.
func (d statsDrawing) byTrack(order []string) statsPart {
	rows := make([]reporting.TrackStats, 0, len(order))
	for _, track := range order {
		at := slices.IndexFunc(d.report.Tracks, func(t reporting.TrackStats) bool { return t.Track == track })
		if at < 0 {
			rows = append(rows, reporting.TrackStats{Track: track})
			continue
		}
		rows = append(rows, d.report.Tracks[at])
	}
	table := &statsTable{Heads: []string{wordTrack, "Sent", "Counted", "Responses", "Rate"}}
	var judged []reporting.TrackStats
	var thin []string
	for _, t := range rows {
		rate := "–"
		if t.OK {
			rate = strconv.Itoa(t.Rate) + "%"
		}
		table.Rows = append(table.Rows, statsRow{Name: tracker.TrackLabel(t.Track), Cells: figures(strconv.Itoa(t.Applied), strconv.Itoa(t.Judged), strconv.Itoa(t.Responses), rate)})
		if t.Judged >= trackEnough {
			judged = append(judged, t)
		} else {
			thin = append(thin, tracker.TrackLabel(t.Track))
		}
	}
	part := statsPart{ID: "tracks", Title: "By Track", More: "Show the figures", Table: table,
		Note: fmt.Sprintf("Counted: sent at least %d days ago, or answered since.", d.days)}
	if len(judged) < pair {
		part.Says = "There are not yet two Tracks with enough sent applications to compare."
		return part
	}
	slices.SortStableFunc(judged, func(x, y reporting.TrackStats) int { return cmp.Compare(y.Rate, x.Rate) })
	best, next := judged[0], judged[1]
	of := func(t reporting.TrackStats) string {
		return fmt.Sprintf("%d of %d (%d%%)", t.Responses, t.Judged, t.Rate)
	}
	one, two := tracker.TrackLabel(best.Track), tracker.TrackLabel(next.Track)
	if best.Rate-next.Rate < trackApart {
		part.Says = one + " and " + two + " are too close to call. " + one + " led to an interview or offer in " + of(best) + ", " + two + " in " + of(next) + "."
	} else {
		part.Says = one + " is doing better: " + of(best) + " led to an interview or offer, against " + two + "’s " + of(next) + "."
	}
	if len(thin) > 0 {
		part.Says += " " + strings.Join(thin, ", ") + isAre(len(thin), " has", " have") + " too few to compare."
	}
	return part
}

func figures(text ...string) []link {
	out := make([]link, 0, len(text))
	for _, t := range text {
		out = append(out, link{Label: t})
	}
	return out
}

func (d statsDrawing) howFar() statsPart {
	ever := map[string]int{}
	table := &statsTable{Heads: []string{wordStatus, "Ever reached", "There now"}}
	for _, step := range d.report.Funnel {
		ever[step.Status] = step.Count
		now := link{Label: strconv.Itoa(step.Current)}
		if step.Current > 0 {
			now.Href = d.list("", map[string]string{tracker.AskStatus: step.Status})
		}
		table.Rows = append(table.Rows, statsRow{Name: step.Status, Cells: []link{{Label: strconv.Itoa(step.Count)}, now}})
	}
	says := "You saved " + numbered(d.report.Counted) + " and sent " + numbered(ever[store.StatusApplied]) + ". "
	switch talked, offers := ever[store.StatusInterviewing], ever[store.StatusOffer]; {
	case talked == 0:
		says += "None has reached an interview yet."
	case offers == 0:
		says += "Of those, " + numbered(talked) + " reached an interview. No offers yet."
	default:
		says += "Of those, " + numbered(talked) + " reached an interview, and " + numbered(offers) + " had an offer."
	}
	letGo := 0
	for _, x := range d.apps {
		if x.Malformed == nil && x.Status == store.StatusDismissed && !x.Filtered() {
			letGo++
		}
	}
	if letGo > 0 {
		says += " You let " + numbered(letGo) + " go before applying."
	}
	return statsPart{ID: "far", Title: "How far", Says: says, More: "Show each step", Table: table}
}

func (d statsDrawing) ended() statsPart {
	part := statsPart{ID: "ended", Title: "Why they ended", More: "Show every reason",
		Link: &link{Label: "Read the closed ones", Href: d.list(toneClosed, nil)}}
	for _, r := range d.report.DropOff {
		part.Tally = append(part.Tally, statsTally{link{Label: tracker.CloseReasonLabel(r.Reason)}, r.Count})
	}
	recorded := len(part.Tally) > 0
	none := d.report.Unrecorded
	if !recorded {
		none = d.report.Closed
	}
	if none > 0 {
		part.Tally = append(part.Tally, statsTally{link{Label: "No reason recorded"}, none})
	}
	switch {
	case d.report.Closed == 1 && recorded:
		part.Says = "One has closed: " + lowerFirst(part.Tally[0].Label) + "."
	case d.report.Closed == 1:
		part.Says = "One has closed, with no reason recorded."
	case !recorded:
		part.Says = "So far " + numbered(d.report.Closed) + " have closed, with no reasons recorded."
	case none > part.Tally[0].Count:
		part.Says = "So far " + numbered(d.report.Closed) + " have closed. Most often, no reason is recorded."
	default:
		part.Says = "So far " + numbered(d.report.Closed) + " have closed. The most common reason was “" + lowerFirst(part.Tally[0].Label) + "”, " + times(part.Tally[0].Count) + "."
	}
	return part
}

func times(n int) string {
	if n == 1 {
		return "once"
	}
	return numbered(n) + " times"
}

func (d statsDrawing) gaps(gaps []store.GapCount) statsPart {
	part := statsPart{ID: "gaps", Title: wordGaps, More: "Show the others"}
	for _, g := range gaps {
		part.Tally = append(part.Tally, statsTally{link{Label: upperFirst(g.Name), Href: d.list("", map[string]string{askGap: g.Name})}, g.Count})
	}
	part.Says = part.Tally[0].Label + " came up most: " + numbered(gaps[0].Count) + " ads asked for it, and your Profile does not cover it."
	if gaps[0].Count == 1 {
		part.Says = part.Tally[0].Label + " came up once. Your Profile does not cover it."
	}
	return part
}
