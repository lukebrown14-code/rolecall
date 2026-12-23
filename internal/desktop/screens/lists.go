package screens

import (
	"html/template"
	"net/http"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// The list screens: Today, Leads, Drafts, Submitted, Pipeline and Search all. All that one shows is
// in its address: view, track, sort, q and app, with packet=1 for a Ready packet on Today,
// list=1 for automatic selection (a narrow window then shows the list) and from on
// Search all. The domain rules in internal/tracker determine membership and order.

// The address parameters.
const (
	paramView   = "view"
	paramTrack  = "track"
	paramSource = "source"
	paramSort   = "sort"
	paramText   = "q"
	paramApp    = "app"
	paramPacket = "packet"
	viewReady   = "ready"
	paramList   = "list"
	paramFrom   = "from"

	// trackPrefix marks a chosen Track, so that none reads as All and "t:" as No track.
	trackPrefix = "t:"
	// maxSearch is the most of a search that is read, in bytes.
	maxSearch = 200

	// followUpDue is what a Follow-up that is due is called.
	followUpDue = string(tracker.ViewFollowUps)
)

// viewChoice is one view of a screen's View select. Value is what the address says, "" for
// the screen's first; the rest is what it asks internal/tracker for.
type viewChoice struct {
	value, label string
	view         tracker.View
	group        tracker.Group     // Search all
	kind         tracker.TodayKind // Today; zero is everything
}

// sortChoice is one order of the Sort select.
type sortChoice struct {
	value, label string
	sort         tracker.Sort
}

// listSpec is what one list screen offers.
type listSpec struct {
	screen screen
	key    string // names it in Search all's from
	list   tracker.Screen
	views  []viewChoice
}

var (
	todayList = &listSpec{screen: todayScreen, key: "today", views: []viewChoice{
		{label: todayScreen.Name},
		{value: "closing", label: "Closing soon", kind: tracker.TodayClosing},
		{value: "appointments", label: "Appointments", kind: tracker.TodayStep},
		{value: "follow-ups", label: followUpDue, kind: tracker.TodayFollowUp},
		{value: viewReady, label: "Ready packets", view: tracker.ViewReady},
	}}
	leadsList = &listSpec{screen: leadsScreen, key: "leads", list: tracker.Leads, views: []viewChoice{
		{label: leadsScreen.Name, view: tracker.ViewLeads},
		{value: "dismissed", label: "Dismissed", view: tracker.ViewDismissed},
		{value: "filtered", label: labelFiltered, view: tracker.ViewFiltered},
	}}
	draftsList = &listSpec{screen: draftsScreen, key: "drafts", list: tracker.Drafts, views: []viewChoice{
		{label: draftsScreen.Name, view: tracker.ViewDrafts},
		{value: "deadlines", label: "Deadlines", view: tracker.ViewDeadlines},
	}}
	submittedList = &listSpec{screen: submittedScreen, key: "submitted", views: []viewChoice{
		{label: "All statuses"},
		{value: "applied", label: store.StatusApplied},
		{value: "interviewing", label: store.StatusInterviewing},
		{value: "offer", label: store.StatusOffer},
		{value: "accepted", label: store.StatusAccepted},
		{value: "rejected", label: store.StatusRejected},
		{value: "withdrawn", label: store.StatusWithdrawn},
	}}
	pipelineList = &listSpec{screen: pipelineScreen, key: "pipeline", list: tracker.Pipeline, views: []viewChoice{
		{label: "Active", view: tracker.ViewCombined},
		{value: "inactive", label: "Include inactive", view: tracker.ViewIncludingInactive},
		{value: "lead", label: "Lead", view: tracker.ViewLead},
		{value: "shortlisted", label: "Shortlisted", view: tracker.ViewShortlisted},
		{value: "preparing", label: "Preparing", view: tracker.ViewPreparing},
		{value: viewReady, label: labelReady, view: tracker.ViewReady},
		{value: "applied", label: "Applied", view: tracker.ViewApplied},
		{value: "interviewing", label: labelInterview, view: tracker.ViewInterviewing},
		{value: "offer", label: "Offer", view: tracker.ViewOffer},
		{value: "accepted", label: "Accepted", view: tracker.ViewAccepted},
		{value: "closed", label: labelClosed, view: tracker.ViewClosed},
		{value: "follow-ups", label: followUpDue, view: tracker.ViewFollowUps},
	}}
	searchList = &listSpec{screen: searchScreen, key: "search", views: searchViews()}

	listSpecs = []*listSpec{todayList, leadsList, draftsList, submittedList, pipelineList, searchList}
)

// supportsBulk reports that a screen takes the bulk selection: the work lists whose rows
// are one kind of work, not Today (several kinds) or Search all.
func (s *listSpec) supportsBulk() bool {
	return s == leadsList || s == draftsList || s == submittedList || s == pipelineList
}

// searchViews is every Status, then each of internal/tracker's groups.
func searchViews() []viewChoice {
	out := []viewChoice{{label: "All applications"}}
	for _, g := range tracker.Groups() {
		out = append(out, viewChoice{value: strings.ToLower(string(g)), label: string(g), group: g})
	}
	return out
}

// sorts is the Sort select of one view. The first is the view's own order; Today's is
// soonest first.
func (s *listSpec) sorts(v viewChoice) []sortChoice {
	rest := []sortChoice{
		{"company", "Company", tracker.SortCompany},
		{"fit", "Best fit", tracker.SortFit},
		{"coverage", "File coverage", tracker.SortCoverage},
	}
	if s == todayList {
		return append([]sortChoice{{"", "Soonest", tracker.SortDeadline}}, rest...)
	}
	if s == submittedList {
		return []sortChoice{{"", nextStepName, tracker.SortSoonest}, {"saved", "Saved order", tracker.SortDeadline}, {"company", "Company", tracker.SortCompany}}
	}
	out := append([]sortChoice{{"", "Saved order", tracker.SortDeadline}, {"soonest", "Soonest", tracker.SortSoonest}}, rest...)
	if s == pipelineList {
		out[1].label = nextStepName
	}
	if s == leadsList && v.view == tracker.ViewLeads {
		out = append(out, sortChoice{"newest", "Newest added", tracker.SortNewest})
	}
	return out
}

// view is the choice value names, else the screen's first.
func (s *listSpec) view(value string) viewChoice {
	for _, v := range s.views {
		if v.value == value {
			return v
		}
	}
	return s.views[0]
}

// listTemplates is everything a list screen draws. The Add dialog redraws the list too, so
// both use the one set.
func (a *app) listTemplates() *template.Template {
	// Parse the frames before the components that fill their blocks.
	return a.parse("templates/split.html", "templates/list.html", "templates/application.html",
		"templates/empty.html", "templates/lists/*.html", "templates/application/*.html")
}

// listRoutes registers the list screens and the masthead's count of what is due.
func (a *app) listRoutes(r router) {
	a.hub.onChange(a.snapshot.drop)
	a.hub.onFoldersChange(a.snapshot.dropFolders)
	t := a.listTemplates()
	a.addRoutes(r, t)
	a.detailRoutes(r, t)
	r.post(applicationEventsPath, a.saveApplicationEvent(t))
	r.post(interviewPreparationPath, a.saveInterviewPreparation(t))
	a.moveRoutes(r, t)
	r.post("/undo", a.undo(t))
	a.editRoutes(r, t)
	a.bulkRoutes(r, t)
	for _, spec := range listSpecs {
		r.get(spec.screen.Path, func(w http.ResponseWriter, q *http.Request) { a.listPage(w, q, t, spec) })
	}
	layout := a.parse()
	r.get("/today/count", func(w http.ResponseWriter, _ *http.Request) { draw(w, layout, "due-count", a.dueToday()) })
}

// dueToday is the count beside Today in the masthead: what is due now, the expired left
// out. A Workspace that cannot be read counts nothing.
func (a *app) dueToday() int {
	return a.cachedDueToday()
}

// headView is the queue's head: the title, if the screen has one, the filter and selects.
type headView struct {
	Filters           []selectBox
	Layout            *selectBox
	ColumnOptions     []pipelineField
	Path, Title, Sub  string
	SubmittedSummary  string
	Back              *link
	Search            searchField
	View, Track, Sort selectBox
	Chosen, From, Tab string
	Auto              bool
	Focus             bool // put the cursor in the search when the page opens
}

// footView is the queue's foot: what is listed, and Clear filters.
type footView struct {
	Count string
	Notes []string
	Clear string // the default list address when filters are active
	// Bulk draws the Select control and its bar, for a work list with rows (bulk.js).
	Bulk bool
}

// listPageData is what a list screen's templates draw.
type listPageData struct {
	Dashboard *todayDashboard
	splitFrame
	Name        string // the chosen Application's, for a narrow window
	Head        headView
	Rows        []queueRow
	TodayGroups []todayQueueGroup
	Board       []pipelineColumn
	Table       *pipelineTable
	Expired     []queueRow
	ExpiredOpen bool
	Closed      []queueRow
	ClosedOpen  bool
	Empty       *emptyState
	Foot        footView
	Pane        recordView
	Parts       listParts
}

// listParts is which of the queue and the record an answer holds. The other stays on the
// page as it is: a long queue is most of a page, and choosing a row changes none of it.
type listParts struct{ Queue, Record bool }

var wholeList = listParts{Queue: true, Record: true}

// recordBodyID is the element holding the open record. It refreshes itself, so it is both
// the target and the trigger of a live refresh.
const recordBodyID = "record-body"

// partsFor is what an htmx request swaps, by its target, or false for a full page. A row
// (its target is the record pane) may still get the queue: see buildList.
func partsFor(r *http.Request) (listParts, bool) {
	if r.Header.Get("HX-Request") == "" {
		return wholeList, false
	}
	switch r.Header.Get("HX-Target") {
	case "rows": // live refresh
		return listParts{Queue: true}, true
	case "record": // a row
		return listParts{Record: true}, true
	case recordBodyID:
		if r.Header.Get("HX-Trigger") == recordBodyID { // live refresh
			return listParts{Record: true}, true
		}
		return wholeList, true // a reading tab, which every row's address carries
	case "row-list": // the filters
		return wholeList, true
	}
	return wholeList, false
}

// listPage draws one list screen. htmx takes the parts it needs from the whole page.
func (a *app) listPage(w http.ResponseWriter, r *http.Request, t *template.Template, spec *listSpec) {
	// A page load reads the Workspace again; htmx's requests use what the watcher vouches for.
	apps, err := a.applications(r.Header.Get("HX-Request") == "")
	if err != nil {
		http.Error(w, "rolecall cannot read the jobs folder in this Workspace.", http.StatusInternalServerError)
		return
	}
	env, ws := a.env()
	state := spec.readState(r.URL.Query())
	if spec == pipelineList {
		state.layout = rememberPipelineLayout(w, r, state.layout)
	}
	parts, fragment := partsFor(r)
	data := a.buildList(spec, state, apps, env, ws, parts, r.Header.Get("HX-Trigger") == recordBodyID)
	if fragment {
		a.renderPart(w, t, "list-parts", spec.screen, data)
		return
	}
	a.render(w, t, spec.screen, data)
}

func (a *app) buildList(spec *listSpec, state listState, apps []store.Application, env tracker.Env, ws workspaceFacts, parts listParts, refreshed bool) listPageData {
	tracks := tracker.Tracks(apps, ws.tracks)
	trackName, onTrack := strings.CutPrefix(state.track, trackPrefix)
	if onTrack && trackName != "" && !slices.Contains(tracks, trackName) {
		state.track, onTrack = "", false // a Track that has gone filters nothing
	}
	v := spec.view(state.view)
	sorts := spec.sorts(v)
	chosenSort := sorts[max(slices.IndexFunc(sorts, func(c sortChoice) bool { return c.value == state.sort }), 0)]
	q := tracker.Query{Env: env, Search: state.text, Sort: chosenSort.sort}
	if onTrack {
		q.Track = tracker.OnTrack(trackName)
	}
	all := apps
	if spec == pipelineList && state.fields != (tracker.PipelineFields{}) {
		apps = nil
		for _, r := range all {
			if state.fields.Matches(r, ws.payFX) {
				apps = append(apps, r)
			}
		}
	}
	x := tracker.NewIndex(apps)
	found := spec.find(x, apps, q, v)

	wanted := a.folderOf(state.app)
	chosen, source := found.selectRecord(wanted, state.packet, state.layout == layoutBoard)
	state.packet = source == selectedPacket
	if !refreshed && (source == selectedDefault || state.packet) {
		// The row that was chosen has gone, or is one of Today's actions, which the script
		// cannot mark by its Application.
		parts.Queue = true
	}
	var notice *paneNotice
	if source == selectedDefault {
		state.auto = true
		if refreshed && wanted != "" {
			notice = a.movedNotice(apps, wanted)
		}
	}
	state.app = ""
	if chosen != nil {
		state.app = a.id(chosen.Folder)
	}
	canonical := a.address(spec.screen, state)

	data := listPageData{
		splitFrame: splitFrame{Record: state.app, ListFirst: state.app == "" || state.auto || state.compare},
		Parts:      parts,
		Name:       spec.screen.Name,
		Head:       a.head(spec, state, env, v, sorts, tracks, found.counts),
	}
	if spec == todayList && v.value == "" && len(apps) > 0 {
		dashboard := a.todayDashboard(apps, x, q, state, found.ready)
		if !state.filtered() || dashboard.HasActions() || len(found.rows)+len(found.expired) > 0 {
			data.Dashboard = &dashboard
		}
	}
	if spec == pipelineList {
		data.Head.Filters = pipelineFilters(all, state.fields)
	}
	if spec == submittedList {
		data.Head.SubmittedSummary = strconv.Itoa(found.sent) + " sent · " +
			strconv.Itoa(found.sent-found.sentClosed) + " active · " +
			strconv.Itoa(found.sentClosed) + " closed"
	}
	rows := func(entries []entry) []queueRow {
		if len(entries) == 0 || !parts.Queue {
			return nil
		}
		out := make([]queueRow, 0, len(entries))
		for _, e := range entries {
			id := a.id(e.app.Folder)
			row := a.row(e, spec, v, env, ws)
			picked := state
			picked.app, picked.auto, picked.packet = id, false, false
			picked.compare = false
			row.App, row.Href, row.Current, row.Pick = id, a.address(spec.screen, picked),
				!state.packet && id == state.app && (spec != pipelineList || !state.auto), spec.supportsBulk()
			out = append(out, row)
		}
		return out
	}
	data.Rows, data.Expired = rows(found.rows), rows(found.expired)
	if spec == todayList && v.value == "" && parts.Queue {
		data.TodayGroups = todayQueueGroups(found.rows, data.Rows, env.Now)
	}
	data.Closed, data.ClosedOpen = rows(found.closed), source == selectedClosed
	if state.layout == layoutBoard {
		data.Board = a.pipelineBoard(data.Rows)
	}
	if spec == pipelineList {
		data.Table = &pipelineTable{Rows: data.Rows, Fields: state.columns}
	}
	data.ExpiredOpen = source == selectedExpired || state.text != ""
	data.Foot = a.foot(spec, state, v, found)
	if len(found.rows)+len(found.closed) == 0 {
		data.Empty = a.emptyList(spec, state, v, x, all, q, found)
	}
	switch {
	case !parts.Record:
		// The page keeps the record it shows.
	case chosen != nil:
		data.Name = name(state.app, *chosen)
		data.Pane = a.record(*chosen, env)
		if spec == pipelineList {
			data.Pane.HideFocus = true
		}
		data.Pane.Detail = a.detail(*chosen, env, ws, spec, state, data.Pane.Timing)
	default:
		empty := data.Empty
		if empty != nil && empty.Clear != "" && len(found.expired) == 0 {
			empty = &emptyState{Heading: "No application selected", Text: "Choose an application from the queue."}
		}
		if data.Dashboard != nil && data.Dashboard.HasActions() {
			empty = &emptyState{Heading: "Choose an application", Text: "Open an item in Today to see its details."}
		}
		if len(found.closed) > 0 {
			empty = &emptyState{Heading: "Choose an application", Text: "Open Closed to review submitted applications."}
		}
		data.Pane = recordView{Empty: empty}
	}
	data.Pane.URL, data.Pane.Notice = canonical, notice

	if spec != todayList && spec != searchList {
		// Navigation restores the browser’s layout preference, even if an old tab refreshed last.
		state.layout = ""
		if spec == pipelineList {
			state.compare = true
		}
		a.lists.set(spec.screen.Path, state.query())
	}
	return data
}

// id is an Application folder as an address names it: its path under jobs/.
func (a *app) id(folder string) string {
	if a.jobsPrefix != "" {
		if rel, ok := strings.CutPrefix(folder, a.jobsPrefix); ok {
			return filepath.ToSlash(rel)
		}
	}
	rel, err := filepath.Rel(filepath.Join(a.workspace.Root(), "jobs"), folder)
	if err != nil {
		return ""
	}
	return filepath.ToSlash(rel)
}

// folderOf is the folder an address's id names, or "" for one that is refused. The id is
// hostile: the store's one check reads it.
func (a *app) folderOf(id string) string {
	if id == "" {
		return ""
	}
	folder, err := a.workspace.ResolveApplicationID(id)
	if err != nil {
		return ""
	}
	return folder
}

// name is what a row calls its Application: its employer, or for one that cannot be read
// its folder.
func name(id string, a store.Application) string {
	if a.Malformed != nil || a.CompanyLabel() == "" {
		return id
	}
	return a.CompanyLabel()
}

func (a *app) head(spec *listSpec, state listState, env tracker.Env, v viewChoice, sorts []sortChoice, tracks []string, counts []int) headView {
	h := headView{
		Path:   a.path(spec.screen.Path),
		Title:  spec.screen.Name,
		Chosen: state.app,
		Auto:   state.auto && state.app != "",
		From:   state.from,
		Tab:    state.tab,
		Search: searchField{Label: "Filter", Name: "Filter " + spec.screen.Name + " by company or title", Value: state.text, Placeholder: "Company or title"},
		View:   selectBox{ID: paramView, Name: paramView, Label: "View", Bare: true, Selected: v.value},
		Track: selectBox{ID: paramTrack, Name: paramTrack, Label: wordTrack, Bare: true, Selected: state.track,
			Options: []choice{{Label: "All Tracks"}}},
		Sort: selectBox{ID: "sort", Name: paramSort, Label: "Sort", Bare: true, Selected: state.sort},
	}
	for i, c := range spec.views {
		label := c.label
		if i < len(counts) {
			label += " · " + strconv.Itoa(counts[i])
		}
		h.View.Options = append(h.View.Options, choice{Value: c.value, Label: label})
	}
	for _, t := range tracks {
		h.Track.Options = append(h.Track.Options, choice{Value: trackPrefix + t, Label: tracker.TrackLabel(t)})
	}
	if state.track == trackPrefix && !slices.Contains(tracks, "") {
		h.Track.Options = append(h.Track.Options, choice{Value: trackPrefix, Label: tracker.NoTrack})
	}
	for _, c := range sorts {
		h.Sort.Options = append(h.Sort.Options, choice{Value: c.value, Label: c.label})
	}
	switch spec {
	case submittedList:
		h.View.Label = "Submitted status"
		h.Search = searchField{Label: "Filter", Name: "Filter Submitted by company, title or person", Value: state.text, Placeholder: "Company, title or person"}
	case pipelineList:
		h.ColumnOptions = pipelineOptional
		h.Layout = &selectBox{ID: paramLayout, Name: paramLayout, Label: "Layout", Bare: true, Selected: orTable(state.layout),
			Options: []choice{{Value: layoutTable, Label: "Table"}, {Value: layoutBoard, Label: "Board"}}}
	case todayList:
		h.Sub = env.Now.Format("Monday, 2 January 2006")
		h.View.Label = "Tasks"
	case searchList:
		h.Search = searchField{Label: "Search", Name: "Search all applications by company, title or person", Value: state.text, Placeholder: "Company, title or person"}
		back := screenKeyed(state.from)
		if back == nil {
			back = &todayScreen
		}
		h.Back = &link{Label: "← Back to " + back.Name, Href: a.href(*back)}
		h.Focus = true
	}
	return h
}

// plural is "1 application", "2 applications".
func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}

func (state listState) filtered() bool {
	return state.view != "" || state.track != "" || state.text != "" || state.sort != "" || state.fields != (tracker.PipelineFields{})
}

func (state listState) cleared() listState {
	return listState{layout: state.layout, columns: state.columns, compare: state.compare, from: state.from}
}

func (a *app) foot(spec *listSpec, state listState, v viewChoice, found listing) footView {
	f := footView{Bulk: spec.supportsBulk() && len(found.rows)+len(found.expired)+len(found.closed) > 0}
	if state.filtered() {
		f.Clear = a.address(spec.screen, state.cleared())
	}
	listed, unreadable, complete := 0, 0, 0
	for _, e := range found.rows {
		if e.app.Malformed != nil {
			unreadable++
			continue
		}
		listed++
		if c := tracker.CoverageOf(e.app); c.Have == c.Need() {
			complete++
		}
	}
	if spec == todayList {
		f.Count = strconv.Itoa(listed) + " active"
		if v.value == "" {
			f.Count += " · " + strconv.Itoa(len(found.expired)) + " expired"
		}
		return f
	}
	if spec == submittedList {
		f.Count = plural(listed+len(found.closed), "application", "applications")
		if v.value != "" {
			f.Count = strconv.Itoa(listed) + " of " + plural(found.sent, "application", "applications")
		}
		return f
	}
	f.Count = plural(listed, "application", "applications")
	if unreadable > 0 {
		f.Notes = append(f.Notes, plural(unreadable, "can’t be read", "can’t be read"))
	}
	if spec == draftsList {
		f.Notes = append(f.Notes, plural(complete, "complete set", "complete sets"))
	}
	return f
}

func pipelineFilters(apps []store.Application, f tracker.PipelineFields) []selectBox {
	var arrangements, deadlines, sources []string
	for _, r := range apps {
		arrangements = append(arrangements, r.WorkArrangement)
		deadlines = append(deadlines, r.Closes)
		sources = append(sources, r.Source)
	}
	var boxes []selectBox
	add := func(label, selected string, values []string) {
		name := strings.ToLower(label)
		box := selectBox{ID: "pipeline-" + name, Name: name, Label: label, Bare: true, Selected: selected, Options: []choice{{Label: label}}}
		if selected != "" && !slices.Contains(values, selected) {
			values = append(values, selected)
		}
		for _, v := range slices.Compact(values) {
			if v != "" {
				text := label + " · " + v
				if label == labelSalary {
					if _, err := strconv.Atoi(v); err == nil {
						text = "A$" + v + "+ / year"
					}
				}
				box.Options = append(box.Options, choice{Value: v, Label: text})
			}
		}
		boxes = append(boxes, box)
	}
	ratings := []string{"High", "Medium", "Low", "Unassessed"}
	add("Fit", f.Fit, ratings)
	add("Interest", f.Interest, ratings)
	add(labelSalary, f.Salary, []string{"Known", "Unknown", "75000", "100000", "125000", "150000", "175000", "200000"})
	slices.Sort(arrangements)
	slices.Sort(deadlines)
	slices.Sort(sources)
	add("Arrangement", f.Arrangement, arrangements)
	add("Deadline", f.Deadline, deadlines)
	add("Source", f.Source, sources)
	return boxes
}
