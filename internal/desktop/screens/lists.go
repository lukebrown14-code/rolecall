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

// The list screens: Leads, Drafts, Submitted, Pipeline and Search all. All that one shows is
// in its address: view, track, sort and q. With app, the address is that Application's own page
// (record.go), and the rest says which list it was opened from. The domain rules in
// internal/tracker determine membership and order.

// The address parameters.
const (
	paramView   = "view"
	paramTrack  = "track"
	paramSource = "source"
	paramSalary = "salary"
	paramSort   = "sort"
	paramText   = "q"
	paramApp    = "app"
	viewReady   = "ready"
	paramFrom   = "from"
	// fromToday marks a record opened from Today, which Back then goes to.
	fromToday = "today"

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
	group        tracker.Group // Search all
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
		{value: toneOffer, label: store.StatusOffer},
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
		{value: toneOffer, label: "Offer", view: tracker.ViewOffer},
		{value: "accepted", label: "Accepted", view: tracker.ViewAccepted},
		{value: toneClosed, label: labelClosed, view: tracker.ViewClosed},
		{value: "follow-ups", label: followUpDue, view: tracker.ViewFollowUps},
	}}
	searchList = &listSpec{screen: searchScreen, key: "search", views: searchViews()}

	listSpecs = []*listSpec{leadsList, draftsList, submittedList, pipelineList, searchList}
)

// supportsBulk reports that a screen takes the bulk selection: the work lists whose rows
// are one kind of work, not Search all.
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

// sorts is the Sort select of one view. The first is the view's own order.
func (s *listSpec) sorts(v viewChoice) []sortChoice {
	rest := []sortChoice{
		{"company", "Company", tracker.SortCompany},
		{"fit", "Best fit", tracker.SortFit},
		{"coverage", "File coverage", tracker.SortCoverage},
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
	return a.parse("templates/split.html", "templates/list.html", "templates/record.html", "templates/empty.html",
		"templates/lists/*.html", "templates/record/*.html", "templates/application/*.html", "templates/today/*.html")
}

// listRoutes registers the list screens.
func (a *app) listRoutes(r router, settingsT *template.Template) {
	a.hub.onChange(a.snapshot.drop)
	a.hub.onFoldersChange(a.snapshot.dropFolders)
	t := a.listTemplates()
	a.addRoutes(r, t)
	a.recordRoutes(r, t)
	a.fileRoutes(r, t)
	a.moveRoutes(r, t)
	r.post("/undo", a.undo(t, settingsT))
	a.editRoutes(r, t)
	a.bulkRoutes(r, t)
	for _, spec := range listSpecs {
		r.get(spec.screen.Path, func(w http.ResponseWriter, q *http.Request) { a.listPage(w, q, t, spec) })
	}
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
	From              string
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

// listPageData is what a list screen's templates draw: a list, or the one Application its
// address names.
type listPageData struct {
	URL    string // the address of what the page shows, for the location bar
	Record *recordPage
	Head   headView
	Rows   []queueRow
	Board  []pipelineColumn
	Table  *pipelineTable
	Closed []queueRow
	Empty  *emptyState
	Foot   footView
}

// PageTitle names the page in the window's title. A list goes by its screen.
func (d listPageData) PageTitle() string {
	if d.Record == nil || d.Record.Company == "" {
		return ""
	}
	if d.Record.Brief != nil {
		return "Briefing, " + d.Record.Company
	}
	return d.Record.Company
}

// recordBodyID is the element holding the open record. It refreshes itself, so it is both
// the target and the trigger of a live refresh.
const recordBodyID = "record-body"

// fragment is the template an htmx request swaps, by its target, or "" for a full page.
func fragment(r *http.Request, data listPageData) string {
	if r.Header.Get("HX-Request") == "" {
		return ""
	}
	switch r.Header.Get("HX-Target") {
	case recordBodyID:
		if data.Record != nil {
			return recordBodyID
		}
	case "rows", "row-list": // a live refresh, or the filters
		if data.Record == nil {
			return "list-parts"
		}
	}
	return ""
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
	data := a.buildList(spec, state, apps, env, ws)
	if part := fragment(r, data); part != "" {
		a.renderPart(w, t, part, spec.screen, data)
		return
	}
	a.render(w, t, spec.screen, data)
}

func (a *app) buildList(spec *listSpec, state listState, apps []store.Application, env tracker.Env, ws workspaceFacts) listPageData {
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

	if spec != searchList {
		a.remember(spec, state)
	}
	data := listPageData{URL: a.address(spec.screen, state)}
	if state.app != "" {
		ids := make([]string, 0, len(found.rows)+len(found.closed))
		for _, e := range slices.Concat(found.rows, found.closed) {
			ids = append(ids, a.id(e.app.Folder))
		}
		data.Record = a.recordPage(spec, state, all, ids, env, ws)
		return data
	}

	data.Head = a.head(spec, state, v, sorts, tracks, found.counts)
	if spec == pipelineList {
		data.Head.Filters = pipelineFilters(all, state.fields)
	}
	if spec == submittedList {
		data.Head.SubmittedSummary = strconv.Itoa(found.sent) + " sent · " +
			strconv.Itoa(found.sent-found.sentClosed) + " active · " +
			strconv.Itoa(found.sentClosed) + " closed"
	}
	rows := func(entries []entry) []queueRow {
		if len(entries) == 0 {
			return nil
		}
		out := make([]queueRow, 0, len(entries))
		for _, e := range entries {
			row := a.row(e, spec, v, env, ws)
			picked := state
			picked.app = a.id(e.app.Folder)
			row.App, row.Href, row.Pick = picked.app, a.address(spec.screen, picked), spec.supportsBulk()
			out = append(out, row)
		}
		return out
	}
	data.Rows, data.Closed = rows(found.rows), rows(found.closed)
	if state.layout == layoutBoard {
		data.Board = a.pipelineBoard(data.Rows)
	}
	if spec == pipelineList {
		data.Table = &pipelineTable{Rows: data.Rows, Fields: state.columns}
	}
	data.Foot = a.foot(spec, state, v, found)
	if len(found.rows)+len(found.closed) == 0 {
		data.Empty = a.emptyList(spec, state, v, x, all, q)
	}
	return data
}

// remember keeps the list as the Owner has it, for when they come back. The layout is the
// browser's to keep: an old tab that refreshed last must not change it.
func (a *app) remember(spec *listSpec, state listState) {
	if state.from == fromToday {
		return // the address holds no list they chose
	}
	state.layout, state.app, state.brief = "", "", ""
	a.lists.set(spec.screen.Path, state.query())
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

func (a *app) head(spec *listSpec, state listState, v viewChoice, sorts []sortChoice, tracks []string, counts []int) headView {
	h := headView{
		Path:   a.path(spec.screen.Path),
		Title:  spec.screen.Name,
		From:   state.from,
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
	return listState{layout: state.layout, columns: state.columns, from: state.from}
}

func (a *app) foot(spec *listSpec, state listState, v viewChoice, found listing) footView {
	f := footView{Bulk: spec.supportsBulk() && len(found.rows)+len(found.closed) > 0}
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
