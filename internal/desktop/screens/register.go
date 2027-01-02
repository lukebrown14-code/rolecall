package screens

import (
	"math"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/schedule"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// The lists: Leads with its Dismissed and Filtered tabs, Preparing, Waiting to hear, Interviews &
// offers, and All applications with its Closed tab. They are one table, with the columns that suit the question each place asks.
// internal/tracker's Entry holds the rules; register_cells.go words the cells and
// register_line.go the sentence at the top.

// pageRows is how many rows a page of a list has.
const pageRows = 20

// register is what one list of work offers.
type register struct {
	place       tracker.Place
	class       string // what register.css widens its columns by
	placeholder string
	cols        []string
	sort        string // its own order; "-" first counts down
	asks        []string
	ticks       bool
	wide        bool // groups, extra columns and the Filters menu
	// decide is set for Leads: a click opens a summary under the row, a select sorts them, and
	// each is decided where it stands. when names the column of the date.
	decide bool
	when   string
}

// The orders of Leads that a select offers, by what the address says.
const (
	sortNewest  = "newest"
	sortCompany = "company"
)

// sorts are the orders a list's select offers, or nil for one sorted by its headings.
func (g *register) sorts() []choice {
	if !g.decide {
		return nil
	}
	first := choice{Label: "Latest first"}
	if g.place == tracker.PlaceLeads {
		first.Label = "Closing first"
	}
	return []choice{first, {Value: tracker.ColInterest, Label: "Most interest"}, {Value: tracker.ColFit, Label: "Best fit"},
		{Value: sortNewest, Label: "Newest"}, {Value: sortCompany, Label: "Company"}}
}

// The columns that cannot be sorted by.
const (
	colWhat    = "what"
	colResume  = "resume"
	colCover   = "cover"
	colDo      = "do"
	colExcerpt = "excerpt"
	colRule    = "rule" // why a Search rule set it aside
)

var (
	comingCols    = []string{tracker.ColNext, tracker.ColRole, tracker.ColStatus, colWhat, tracker.ColPay, tracker.ColFit, tracker.ColInterest}
	menuAsks      = []string{tracker.AskFit, tracker.AskInterest, tracker.AskPay, tracker.AskArrangement, tracker.AskCloses, tracker.AskSource, askGap}
	preparingRows = register{place: tracker.PlacePreparing, class: keyPreparing, placeholder: findAnything, ticks: true, sort: tracker.ColCloses,
		cols: []string{tracker.ColCloses, tracker.ColRole, tracker.ColStatus, colResume, colCover, colDo}}
	waitingRows = register{place: tracker.PlaceWaiting, class: "waiting", placeholder: findAnything, ticks: true, sort: tracker.ColFollow,
		cols: []string{tracker.ColSilence, tracker.ColRole, tracker.ColFollow, tracker.ColPerson, colDo}, asks: []string{tracker.AskSilent}}
	talkingRows = register{place: tracker.PlaceTalking, class: "talking", placeholder: findAnything, sort: tracker.ColNext, cols: comingCols}
	allRows     = register{place: tracker.PlaceAll, class: "all", placeholder: findAnything, ticks: true, wide: true, sort: tracker.ColNext, cols: comingCols,
		asks: append([]string{tracker.AskStatus}, menuAsks...)}
	closedRows = register{place: tracker.PlaceClosed, class: toneClosed, placeholder: "Filter by anything you noted", ticks: true, sort: "-" + tracker.ColEnded,
		cols: []string{tracker.ColEnded, tracker.ColRole, tracker.ColStatus, tracker.ColGot, tracker.ColReason, colExcerpt}}

	decideRows = register{place: tracker.PlaceLeads, class: "leads", placeholder: findPlace, ticks: true, decide: true, sort: tracker.ColCloses,
		cols: []string{tracker.ColCloses, tracker.ColRole, tracker.ColFit, tracker.ColInterest, tracker.ColPay, colDo}, asks: []string{tracker.AskFit, tracker.AskCloses}}
	dismissedRows = register{place: tracker.PlaceDismissed, class: toneDismissed, placeholder: findPlace, ticks: true, decide: true, sort: "-" + tracker.ColEnded,
		cols: []string{tracker.ColEnded, tracker.ColRole, tracker.ColFit, tracker.ColInterest, tracker.ColPay, colDo}, asks: []string{tracker.AskFit}, when: wordDismissed}
	filteredRows = register{place: tracker.PlaceFiltered, class: "filtered", placeholder: findPlace, ticks: true, decide: true, sort: "-" + tracker.ColEnded,
		cols: []string{tracker.ColEnded, tracker.ColRole, colRule, tracker.ColFit, tracker.ColInterest, tracker.ColPay, colDo}, asks: []string{tracker.AskFit}, when: labelFiltered}

	// extraCols are the columns All applications can add.
	extraCols = []string{tracker.ColTrack, tracker.ColLocation, tracker.ColArrangement, tracker.ColSource, tracker.ColAdded, tracker.ColApplied, tracker.ColCloses, tracker.ColMoved}
)

const (
	findAnything  = "Filter by name, person or note"
	findPlace     = "Filter by name or place"
	wordDismissed = "Dismissed"
)

var colLabels = map[string]string{
	tracker.ColNext: "Next", tracker.ColRole: "Role", tracker.ColStatus: wordStatus, tracker.ColFit: wordFit, tracker.ColInterest: wordInterest,
	tracker.ColPay: wordPay, tracker.ColSilence: "Silent for", tracker.ColFollow: "Follow up", tracker.ColPerson: "Person",
	tracker.ColCloses: "Closes", tracker.ColEnded: "Ended", tracker.ColGot: "Got as far as", tracker.ColReason: "Why",
	tracker.ColTrack: wordTrack, tracker.ColLocation: "Location", tracker.ColArrangement: "Arrangement", tracker.ColSource: "Source",
	tracker.ColAdded: "Saved on", tracker.ColApplied: "Applied on", tracker.ColMoved: "Last change",
	colWhat: nextStepName, colResume: wordResume, colCover: "Cover letter", colExcerpt: "Your note", colRule: "Why",
}

// question is one thing a list can be asked. An empty answer asks nothing.
type question struct {
	label   string
	choices []choice
}

func ratingAnswers(all, none string) []choice {
	out := []choice{{Label: all}}
	for _, r := range []store.Rating{store.RatingHigh, store.RatingMedium, store.RatingLow} {
		out = append(out, choice{Value: string(r), Label: string(r)})
	}
	return append(out, choice{Value: tracker.AnswerNone, Label: none})
}

var questions = map[string]question{
	tracker.AskSilent: {"Silent for", []choice{{Label: "Any silence"}, {Value: tracker.AnswerDue, Label: tracker.WhatFollow},
		{Value: "30", Label: "30 days or more"}, {Value: "45", Label: "45 days or more"}}},
	tracker.AskStatus: {wordStatus, func() []choice {
		out := []choice{{Label: "Every Status"}, {Value: tracker.AnswerActive, Label: "Active only"}}
		for _, s := range store.Statuses {
			out = append(out, choice{Value: s, Label: s})
		}
		return append(out, choice{Value: labelFiltered, Label: labelFiltered})
	}()},
	tracker.AskFit:      {wordFit, ratingAnswers("Any Fit", "Not assessed")},
	tracker.AskInterest: {wordInterest, ratingAnswers("Any Interest", "Not set")},
	tracker.AskPay: {wordPay, []choice{{Label: "Any pay"}, {Value: "120", Label: "$120k a year or more"}, {Value: "150", Label: "$150k a year or more"},
		{Value: "180", Label: "$180k a year or more"}, {Value: tracker.AnswerStated, Label: "Stated"}, {Value: tracker.AnswerNone, Label: notStated}}},
	tracker.AskArrangement: {"Arrangement", []choice{{Label: "Any arrangement"}, {Value: store.WorkOnSite, Label: "On-site"},
		{Value: store.WorkHybrid, Label: "Hybrid"}, {Value: store.WorkRemote, Label: "Remote"}, {Value: tracker.AnswerNone, Label: notRecorded}}},
	tracker.AskCloses: {"Closing date", []choice{{Label: "Any closing date"}, {Value: tracker.AnswerWeek, Label: "Within a week"},
		{Value: tracker.AnswerAhead, Label: "Still ahead"}, {Value: tracker.AnswerGone, Label: "Passed"}, {Value: tracker.AnswerNone, Label: noDate}}},
	tracker.AskSource: {"Found on", []choice{{Label: "Anywhere"}, {Value: tracker.AnswerNone, Label: notRecorded}}},
	askGap:            {"Gap", []choice{{Label: "Any gap"}}},
}

// askGap keeps the records whose fit.md names a gap. internal/store reads it, not internal/tracker.
const askGap = "gap"

// readState reads what only a list of work has from an address, keeping what the list offers.
func (g *register) readState(st *listState, q url.Values) {
	col := strings.TrimPrefix(q.Get(paramSort), "-")
	offered := slices.Contains(g.cols, col) || g.wide && slices.Contains(extraCols, col)
	if sort := q.Get(paramSort); g.decide {
		if slices.ContainsFunc(g.sorts(), func(c choice) bool { return c.Value == sort }) {
			st.sort = sort
		}
	} else if offered && sortable(col) && sort != g.sort {
		st.sort = sort
	}
	for _, ask := range g.asks {
		want := q.Get(ask)
		// A source or a gap is a word from the records; it is only ever compared.
		known := ask == tracker.AskSource || ask == askGap || slices.ContainsFunc(g.question(ask).choices, func(c choice) bool { return c.Value == want })
		if want != "" && known {
			if st.asks == nil {
				st.asks = map[string]string{}
			}
			st.asks[ask] = want
		}
	}
	if g.wide {
		st.grouped = q.Get(paramGroup) != ""
		for _, col := range extraCols {
			if slices.Contains(q[paramColumn], col) {
				st.columns = append(st.columns, col)
			}
		}
	}
	if g.decide {
		st.open = q.Get(paramOpen)
	}
	st.page = readPage(q)
}

// question is what a list asks. On Leads, Fit also finds those most often dismissed, and the only
// closing date asked for is this week's.
func (g *register) question(ask string) question {
	q := questions[ask]
	if !g.decide {
		return q
	}
	switch ask {
	case tracker.AskFit:
		q.choices = append(slices.Clip(q.choices), choice{Value: tracker.AnswerWeak, Label: "Low Fit or Interest"})
	case tracker.AskCloses:
		q.choices = []choice{{Value: tracker.AnswerWeek, Label: "This week"}}
	}
	return q
}

func sortable(col string) bool {
	return !slices.Contains([]string{colRule, colWhat, colResume, colCover, colDo, colExcerpt}, col)
}

// registerPage is a list of work.
type registerPage struct {
	Path, Class, Title string
	View, Sort         string // as the filter form carries them
	Sentence           []phrase
	Tabs               []registerTab
	Aside              *todayAction // beside the title
	Unread             *link        // how many records cannot be read, and the page that names them

	Search  searchField
	Selects []selectBox
	Week    *toggle // narrows to what closes within a week
	Wide    bool
	Grouped bool
	Filters []selectBox
	Asked   int // how many of Filters hold an answer
	Columns []columnChoice
	Count   string

	Table *registerTable
	Pages *pager
	Bulk  *registerBulk
	// Every is the id of each row that can be ticked, on every page, one to a line.
	Every string
	None  bool // the place holds nothing at all
}

type registerTab struct {
	link
	Count   int
	Current bool
}

type columnChoice struct {
	Key, Label string
	On         bool
}

// registerBulk is what the ticked rows can be told to do.
type registerBulk struct {
	Waiting bool
	TickAll bool // offered before anything is ticked, on a list narrowed to what suits one action
	// Decide are the Statuses the ticked Leads can go to at once, in place of a dialog.
	Decide []bulkChoice
	Clear  string // takes the filters off
	Weak   *link  // narrows Leads to those most often dismissed
}

type toggle struct{ On bool }

type bulkChoice struct{ ID, Label, To string }

// registerTable is the page of rows on show.
type registerTable struct {
	Class, Caption string
	Ticks          bool
	Heads          []registerHead
	Extra          int
	Rest           []string // the classes of the columns after the role
	Parts          []registerPart
	OnPage         int
	Paged          bool
}

type registerHead struct {
	Key, Label, Class string
	Href              string // sorts by it, or turns its order round
	Dir               string // aria-sort
}

// registerPart is the rows under one heading, or all of them under none.
type registerPart struct {
	Title string
	Count int
	Rows  []registerRow
}

// pager is the way through a long list.
type pager struct {
	From, To, Of   int
	Previous, Next string
	Numbers        []pageNumber
}

type pageNumber struct {
	N       int // 0 stands for the ones left out
	Href    string
	Current bool
}

// registerDrawing works out one list of work.
type registerDrawing struct {
	todayDrawing
	spec    *listSpec
	reg     *register
	state   listState
	entries []tracker.Entry // everything that can be read
	all     []tracker.Entry // the list before it is filtered
	shown   []tracker.Entry // and after
	words   []string
	longest int // the longest silence, which the lines are drawn to
	same    map[string]store.Application
	now     heldNow
	notes   map[string]string
	usesAI  bool
}

// workEvents is every Application's events by folder, none when they cannot be read.
func (a *app) workEvents() map[string][]store.ApplicationEvent {
	if !a.workspace.Imported() {
		return nil
	}
	events, _ := a.workspace.AllApplicationEvents()
	return events
}

// eventsOf is one Application's events, none when they cannot be read.
func (a *app) eventsOf(r store.Application) []store.ApplicationEvent {
	if !a.workspace.Imported() {
		return nil
	}
	events, _ := a.workspace.ApplicationEvents(a.id(r.Folder))
	return events
}

func (a *app) buildRegister(spec *listSpec, v viewChoice, state listState, apps []store.Application, tracks []string, env tracker.Env, ws workspaceFacts) listPageData {
	d := registerDrawing{todayDrawing: todayDrawing{app: a, env: env, ws: ws}, spec: spec, reg: v.register, state: state, usesAI: a.usesAI(), words: tracker.Words(state.text), notes: map[string]string{}}
	d.entries = tracker.Entries(apps, a.workEvents(), env)
	if spec == waitingList && state.from == "" {
		d.now = a.held.current()
	}
	for _, e := range d.entries {
		if e.On(d.reg.place, env.Now) || d.now.holds(a.id(e.App.Folder)) {
			d.all = append(d.all, e)
		}
	}
	if state.latest != "" {
		d.now.latest = state.latest
	}
	d.filter()
	d.order()
	data := listPageData{}
	for _, e := range d.shown {
		data.ids = append(data.ids, a.id(e.App.Folder))
	}
	if state.app != "" {
		data.URL = a.address(spec.screen, state)
		data.Record = a.recordPage(spec, state, apps, data.ids, env, ws)
		return data
	}
	pages := pagesOf(len(d.shown))
	d.state.page = min(max(d.state.page, 1), pages)
	if at := slices.Index(data.ids, state.latest); at >= 0 {
		d.state.page = at/pageRows + 1
	}
	first := min((d.state.page-1)*pageRows, len(data.ids))
	if !slices.Contains(data.ids[first:min(len(data.ids), first+pageRows)], d.state.open) {
		d.state.open = ""
	}
	data.URL = a.address(spec.screen, d.state)
	data.Register = d.page(tracks, pages)
	data.Register.Unread = a.unreadLink(spec, apps)
	if len(d.shown) == 0 {
		data.Empty = d.empty(len(apps))
	}
	return data
}

// filter keeps what fits the search, the Track and every answer. A row finished on this visit
// stays whatever it was asked.
func (d *registerDrawing) filter() {
	track, onTrack := strings.CutPrefix(d.state.track, trackPrefix)
	for _, e := range d.all {
		if onTrack && e.App.Track != track {
			continue
		}
		if !d.now.holds(d.app.id(e.App.Folder)) && !d.answers(e) {
			continue
		}
		if len(d.words) > 0 && !tracker.Found(textOf(e.Passages(d.notesOf(e))), d.words) {
			continue
		}
		d.shown = append(d.shown, e)
	}
}

func textOf(passages []tracker.Passage) string {
	var b strings.Builder
	for _, p := range passages {
		b.WriteString(p.Text + "\n")
	}
	return b.String()
}

func (d *registerDrawing) answers(e tracker.Entry) bool {
	for ask, want := range d.state.asks {
		if ask == askGap && !slices.Contains(d.app.workspace.GapsOf(e.App), want) || !e.Answers(ask, want, d.env, d.ws.payFX) {
			return false
		}
	}
	return true
}

// notesOf reads notes.md once for a drawing.
func (d *registerDrawing) notesOf(e tracker.Entry) string {
	if !e.App.HasNotes {
		return ""
	}
	text, read := d.notes[e.App.Folder]
	if !read {
		b, _ := d.app.readingText(e.App.Folder, fileNotes)
		text = string(untitled(b))
		d.notes[e.App.Folder] = text
	}
	return text
}

func (d *registerDrawing) sortedBy() (col string, down bool) {
	sort := d.state.sort
	if sort == "" {
		sort = d.reg.sort
	}
	return strings.CutPrefix(sort, "-")
}

func (d *registerDrawing) order() {
	col, down := d.sortedBy()
	switch col {
	case sortNewest:
		col, down = tracker.ColAdded, true
	case sortCompany:
		col = tracker.ColRole
	}
	if d.reg.place == tracker.PlaceLeads {
		tracker.SortLeads(d.shown, d.env)
	}
	if d.reg.place != tracker.PlaceLeads || d.state.sort != "" {
		tracker.SortEntries(d.shown, col, down, d.env, d.ws.payFX)
	}
	// A row finished on this visit holds the order, so the next one never slides under the pointer.
	if d.now.order != nil {
		place := func(e tracker.Entry) int {
			if i := slices.Index(d.now.order, d.app.id(e.App.Folder)); i >= 0 {
				return i
			}
			return math.MaxInt
		}
		slices.SortStableFunc(d.shown, func(a, b tracker.Entry) int {
			at, bt := place(a), place(b)
			switch {
			case at < bt:
				return -1
			case at > bt:
				return 1
			}
			return 0
		})
	}
	if d.reg.place == tracker.PlaceWaiting {
		// Those who have talked to the Owner come first.
		slices.SortStableFunc(d.shown, func(a, b tracker.Entry) int { return boolOrder(b.Spoke) - boolOrder(a.Spoke) })
	}
	if d.state.grouped {
		slices.SortStableFunc(d.shown, func(a, b tracker.Entry) int {
			return slices.Index(store.Statuses, a.App.Status) - slices.Index(store.Statuses, b.App.Status)
		})
	}
	const half = 2
	d.longest = d.env.FollowUpDays + d.env.FollowUpDays/half // room past the day a follow-up falls due
	for _, e := range d.all {
		d.longest = max(d.longest, e.Silent(d.env.Now))
	}
	if d.reg.place != tracker.PlaceClosed {
		d.same = tracker.SameRole(d.entries)
	}
}

func boolOrder(b bool) int {
	if b {
		return 1
	}
	return 0
}

func (d *registerDrawing) page(tracks []string, pages int) *registerPage {
	a := d.app
	p := &registerPage{Path: a.path(d.spec.screen.Path), Class: "v-" + d.reg.class, Title: d.spec.screen.Name, View: d.state.view, Sort: d.state.sort,
		Sentence: d.line(), Wide: d.reg.wide, Grouped: d.state.grouped, None: len(d.all) == 0,
		Search: searchField{Label: "Filter", Name: "Filter by company, title, person or your notes", Value: d.state.text, Placeholder: d.reg.placeholder}}
	if len(d.spec.views) > 1 {
		for _, v := range d.spec.views {
			n := 0
			for _, e := range d.entries {
				if e.On(v.place, d.env.Now) {
					n++
				}
			}
			p.Tabs = append(p.Tabs, registerTab{link: link{Label: v.label, Href: a.address(d.spec.screen, listState{view: v.value})}, Count: n, Current: v.value == d.state.view})
		}
	}
	due := d.due()
	if d.reg.place == tracker.PlaceWaiting && due > 1 {
		p.Aside = &todayAction{ID: "round", Label: "Go through the " + strconv.Itoa(due) + " due", Name: "Go through the " + strconv.Itoa(due) + " follow-ups due", Get: a.path(roundPath)}
	}
	if d.reg.place == tracker.PlaceTalking {
		p.Aside = a.compareLink(appsOf(d.entries))
	}
	d.toolbar(p, tracks)
	p.Count = plural(d.still(d.all), d.reg.noun(), d.reg.noun()+"s")
	if d.filtering() {
		p.Count = strconv.Itoa(d.still(d.shown)) + " of " + p.Count
	}
	if len(d.shown) == 0 {
		return p
	}

	from := (d.state.page - 1) * pageRows
	to := min(len(d.shown), from+pageRows)
	p.Table = d.table(d.shown[from:to], pages > 1)
	if pages > 1 {
		p.Pages = a.pagerOf(d.spec.screen, d.state, len(d.shown))
	}
	if d.reg.ticks {
		var every []string
		for _, e := range d.shown {
			if id := a.id(e.App.Folder); !d.now.holds(id) {
				every = append(every, id)
			}
		}
		p.Every = strings.Join(every, "\n")
		waiting := d.reg.place == tracker.PlaceWaiting
		p.Bulk = &registerBulk{Waiting: waiting, TickAll: waiting && d.state.asks[tracker.AskSilent] != "" && len(every) > 0}
		if d.reg.decide {
			d.decideBulk(p.Bulk)
		}
	}
	return p
}

// decideBulk is what the ticked Leads can be told, and what helps to tick them.
func (d *registerDrawing) decideBulk(b *registerBulk) {
	b.Decide = []bulkChoice{{"bulk-restore", "Restore", store.StatusLead}}
	if d.reg.place == tracker.PlaceLeads {
		b.Decide = []bulkChoice{{"bulk-dismiss", wordDismiss, store.StatusDismissed}, {"bulk-shortlist", wordShortlist, store.StatusShortlisted}}
	}
	if d.filtering() {
		b.TickAll, b.Clear = true, d.app.address(d.spec.screen, listState{view: d.state.view, sort: d.state.sort})
		return
	}
	weak := 0
	for _, e := range d.all {
		if e.Weak() {
			weak++
		}
	}
	if weak > 0 && d.reg.place == tracker.PlaceLeads {
		b.Weak = &link{Label: "Show the " + strconv.Itoa(weak) + " with low Fit or Interest",
			Href: d.app.address(d.spec.screen, listState{sort: d.state.sort, asks: map[string]string{tracker.AskFit: tracker.AnswerWeak}})}
	}
}

// noun is what the list counts.
func (g *register) noun() string {
	if g.decide {
		return store.StatusLead
	}
	return "application"
}

// filtering reports that the list leaves something out.
func (d *registerDrawing) filtering() bool {
	return d.state.text != "" || d.state.track != "" || len(d.state.asks) > 0
}

// still counts those the place holds now, leaving out a row shown only because it has just left.
func (d *registerDrawing) still(entries []tracker.Entry) int {
	n := 0
	for _, e := range entries {
		if e.On(d.reg.place, d.env.Now) {
			n++
		}
	}
	return n
}

// due is how many follow-ups are due, whatever the list is narrowed to.
func (d *registerDrawing) due() int {
	n := 0
	for _, e := range d.entries {
		if e.FollowDue(d.env.Now) {
			n++
		}
	}
	return n
}

func (d *registerDrawing) toolbar(p *registerPage, tracks []string) {
	ask := func(key string) selectBox {
		q := d.reg.question(key)
		box := selectBox{ID: "ask-" + key, Name: key, Label: q.label, Selected: d.state.asks[key], Options: q.choices}
		switch key {
		case tracker.AskSource:
			box.Options = d.sources(box)
		case askGap:
			box.Options = append(box.Options[:1:1], choice{Value: box.Selected, Label: upperFirst(box.Selected)})
		}
		return box
	}
	for _, key := range d.reg.asks {
		if key == askGap && d.state.asks[key] == "" {
			continue // asked from How it's going, and then shown here so that it can be taken off
		}
		if d.reg.decide && key == tracker.AskCloses {
			p.Week = &toggle{On: d.state.asks[key] != ""}
			continue
		}
		if d.reg.wide && slices.Contains(menuAsks, key) {
			p.Filters = append(p.Filters, ask(key))
			if d.state.asks[key] != "" {
				p.Asked++
			}
			continue
		}
		box := ask(key)
		box.Bare = true
		p.Selects = append(p.Selects, box)
	}
	track := selectBox{ID: paramTrack, Name: paramTrack, Label: wordTrack, Bare: true, Selected: d.state.track, Options: []choice{{Label: wordAllTracks}}}
	for _, t := range tracks {
		track.Options = append(track.Options, choice{Value: trackPrefix + t, Label: tracker.TrackLabel(t)})
	}
	p.Selects = append(p.Selects, track)
	if d.reg.decide {
		p.Sort = "" // the select carries it
		p.Selects = append(p.Selects, selectBox{ID: paramSort, Name: paramSort, Label: "Sort", Bare: true, Selected: d.state.sort, Options: d.reg.sorts()})
	}
	if d.reg.wide {
		for _, col := range extraCols {
			p.Columns = append(p.Columns, columnChoice{Key: col, Label: colLabels[col], On: slices.Contains(d.state.columns, col)})
		}
	}
}

// sources are the places the Workspace's ads were found.
func (d *registerDrawing) sources(box selectBox) []choice {
	var found []string
	for _, e := range d.entries {
		if e.App.Source != "" {
			found = append(found, e.App.Source)
		}
	}
	slices.Sort(found)
	out := box.Options[:1:1]
	for _, s := range slices.Compact(found) {
		out = append(out, choice{Value: s, Label: sourceName(s)})
	}
	return append(out, box.Options[1:]...)
}

// sourceName is a source as the Owner reads it.
func sourceName(source string) string {
	switch key := strings.ToLower(source); {
	case sourceNames[key] != "":
		return sourceNames[key]
	case key == "by hand" || key == "manual":
		return "Added by hand"
	}
	return source
}

func (d *registerDrawing) table(rows []tracker.Entry, paged bool) *registerTable {
	cols := slices.Clone(d.reg.cols)
	for _, col := range d.state.columns {
		if !slices.Contains(cols, col) {
			cols = append(cols, col)
		}
	}
	t := &registerTable{Class: "v-" + d.reg.class, Caption: d.spec.screen.Name + ", " + plural(len(d.shown), "row", "rows"), Ticks: d.reg.ticks,
		Rest: restOf(cols), Extra: len(cols) - len(d.reg.cols), Paged: paged}
	sorted, down := d.sortedBy()
	for i, col := range cols {
		h := registerHead{Key: col, Label: colLabels[col], Class: colClass(col, i)}
		if i == 0 && d.reg.when != "" {
			h.Label = d.reg.when
		}
		if sortable(col) && !d.reg.decide {
			st := d.state
			st.page, st.sort, h.Dir = 0, col, toneNone
			if col == sorted {
				h.Dir = "ascending"
				if down {
					h.Dir = "descending"
				} else {
					st.sort = "-" + col
				}
			}
			if st.sort == d.reg.sort {
				st.sort = ""
			}
			h.Href = d.app.address(d.spec.screen, st)
		}
		t.Heads = append(t.Heads, h)
	}

	soonest := d.soonest()
	draw := func(here []tracker.Entry) []registerRow {
		out := make([]registerRow, 0, len(here))
		for _, e := range here {
			row := d.row(e, cols, soonest == e.App.Folder && soonest != "")
			if row.Done == "" {
				t.OnPage++
			}
			out = append(out, row)
		}
		return out
	}
	part := func(title string, in func(tracker.Entry) bool) {
		var here []tracker.Entry
		n := 0
		for _, e := range d.shown {
			if in(e) {
				n++
			}
		}
		for _, e := range rows {
			if in(e) {
				here = append(here, e)
			}
		}
		if len(here) > 0 {
			t.Parts = append(t.Parts, registerPart{Title: title, Count: n, Rows: draw(here)})
		}
	}
	switch {
	case d.state.grouped:
		for _, s := range store.Statuses {
			part(s, func(e tracker.Entry) bool { return e.App.Status == s })
		}
	case d.reg.place == tracker.PlaceWaiting && slices.ContainsFunc(d.shown, func(e tracker.Entry) bool { return e.Spoke }):
		part("Talked, then silent", func(e tracker.Entry) bool { return e.Spoke })
		part("Applied, no answer yet", func(e tracker.Entry) bool { return !e.Spoke })
	default:
		t.Parts = []registerPart{{Rows: draw(rows)}}
	}
	return t
}

func colClass(col string, at int) string {
	if at == 0 {
		return "when c-when"
	}
	if col == colDo {
		return "c-act"
	}
	return "c-" + col
}

// restOf is the classes of the columns after the role. A heading or a finished row fills them with
// blanks, so that a column hidden for want of room is hidden there too.
func restOf(cols []string) []string {
	out := make([]string, 0, len(cols))
	for i, col := range cols {
		if i > 1 {
			out = append(out, colClass(col, i))
		}
	}
	return out
}

// soonest is the one row whose date takes the yellow stroke: the first to come on the whole
// list, and only today or tomorrow.
func (d *registerDrawing) soonest() string {
	if d.reg.place == tracker.PlaceWaiting || d.reg.place == tracker.PlaceClosed {
		return ""
	}
	best, key := "", ""
	for _, e := range d.shown {
		if e.Next == nil || e.Next.Due || e.Next.Late {
			continue
		}
		if schedule.DaysBetween(store.Today(d.env.Now), e.Next.Day) > 1 {
			continue
		}
		at := e.Next.Day.Format("2006-01-02") + orLast(e.Next.Time)
		if key == "" || at < key {
			best, key = e.App.Folder, at
		}
	}
	return best
}

func orLast(clock string) string {
	if clock == "" {
		return "99"
	}
	return clock
}

// pagesOf is how many pages a list of n rows has, an empty one too.
func pagesOf(n int) int { return max(1, (n+pageRows-1)/pageRows) }

// pagerOf offers the first page of a list of so many rows, the last, and those around this one.
func (a *app) pagerOf(s screen, st listState, rows int) *pager {
	at, pages := st.page, pagesOf(rows)
	href := func(n int) string {
		st.page = n
		return a.address(s, st)
	}
	p := &pager{From: (at-1)*pageRows + 1, To: min(rows, at*pageRows), Of: rows}
	if at > 1 {
		p.Previous = href(at - 1)
	}
	if at < pages {
		p.Next = href(at + 1)
	}
	const ends = 4 // near an end, this many are shown in a row
	last := 0
	for n := 1; n <= pages; n++ {
		near := n == 1 || n == pages || n >= at-1 && n <= at+1 || at < ends && n <= ends || at > pages-ends+1 && n > pages-ends
		if !near {
			continue
		}
		if n-last > 1 {
			p.Numbers = append(p.Numbers, pageNumber{})
		}
		p.Numbers = append(p.Numbers, pageNumber{N: n, Href: href(n), Current: n == at})
		last = n
	}
	return p
}

// empty says why there is nothing on the list, and where to go instead.
func (d *registerDrawing) empty(apps int) *emptyState {
	a := d.app
	if apps == 0 {
		e := d.nothingHere()
		e.Primary = a.noneYet().Primary
		return e
	}
	if len(d.all) > 0 {
		e := &emptyState{Heading: "No matches", Text: "Nothing here matches. Try fewer words, or search everything.",
			Clear: a.address(d.spec.screen, listState{view: d.state.view})}
		if d.state.text != "" {
			e.Actions = []link{{Label: "Search everything for “" + d.state.text + "”", Href: a.address(searchScreen, listState{text: d.state.text})}}
		}
		return e
	}
	return d.nothingHere()
}

// nothingHere says what the list is for, when it holds nothing.
func (d *registerDrawing) nothingHere() *emptyState {
	a := d.app
	to := func(heading, text, label string, s screen) *emptyState {
		return &emptyState{Heading: heading, Text: text, Primary: &emptyAction{Label: label, Href: a.path(s.Path)}}
	}
	switch d.reg.place {
	case tracker.PlacePreparing:
		return to("Nothing in preparation", "Shortlist a Lead and it moves here, with its resume and cover letter.", "Go to Leads", leadsScreen)
	case tracker.PlaceWaiting:
		return to("Nothing waiting", "When you record an application as sent, it waits here, and Rolecall tells you when to follow up.", "Go to Preparing", preparingScreen)
	case tracker.PlaceTalking:
		return to("No interviews or offers yet", "When someone asks to talk, change the application’s Status and add the date.", "Go to Waiting to hear", waitingScreen)
	case tracker.PlaceLeads:
		return &emptyState{Heading: "No Leads to decide", Text: "Add an ad you are looking at. If you use an AI client, the Leads it saves land here too.",
			Primary: &emptyAction{Label: wordAddLead, Get: a.path(addPath)}}
	case tracker.PlaceDismissed:
		return &emptyState{Heading: "Nothing dismissed", Text: "Leads you dismiss are kept here, and can be restored."}
	case tracker.PlaceFiltered:
		return &emptyState{Heading: "Nothing filtered", Text: "Ads a Search rule removes are listed here with the reason."}
	case tracker.PlaceClosed:
		return to("Nothing closed", "Rejected and withdrawn applications are kept here with their history.", "All applications", allScreen)
	}
	return a.noneYet() // no record, or only ones that cannot be read
}
