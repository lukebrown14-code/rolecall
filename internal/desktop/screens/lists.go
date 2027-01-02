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

// The list screens: Leads, the lists of work (register.go) and Search all. All that one shows is
// in its address. With app, the address is that Application's own page (record.go), and the rest
// says which list it was opened from. The domain rules in internal/tracker determine membership
// and order.

// The address parameters.
const (
	paramView  = "view"
	paramTrack = "track"
	paramSort  = "sort"
	paramText  = "q"
	paramApp   = "app"
	paramFrom  = "from"
	// fromToday marks a record opened from Today, which Back then goes to.
	fromToday = "today"

	// trackPrefix marks a chosen Track, so that none reads as All and "t:" as No track.
	trackPrefix = "t:"
	// maxSearch is the most of a search that is read, in bytes.
	maxSearch = 200
)

// viewChoice is one view of a screen: an option of its View select, or a tab. Value is what the
// address says, "" for the screen's first. register is set for a list of work.
type viewChoice struct {
	value, label string
	place        tracker.Place
	register     *register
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
	views  []viewChoice
}

const keyPreparing = "preparing"

var (
	leadsList = &listSpec{screen: leadsScreen, key: "leads", views: []viewChoice{
		{label: leadsScreen.Name, place: tracker.PlaceLeads},
		{value: "dismissed", label: "Dismissed", place: tracker.PlaceDismissed},
		{value: "filtered", label: labelFiltered, place: tracker.PlaceFiltered},
	}}
	preparingList = &listSpec{screen: preparingScreen, key: keyPreparing, views: []viewChoice{{place: tracker.PlacePreparing, register: &preparingRows}}}
	waitingList   = &listSpec{screen: waitingScreen, key: "waiting", views: []viewChoice{{place: tracker.PlaceWaiting, register: &waitingRows}}}
	talkingList   = &listSpec{screen: talkingScreen, key: "interviews", views: []viewChoice{{place: tracker.PlaceTalking, register: &talkingRows}}}
	allList       = &listSpec{screen: allScreen, key: "applications", views: []viewChoice{
		{label: "Everything", place: tracker.PlaceAll, register: &allRows},
		{value: toneClosed, label: labelClosed, place: tracker.PlaceClosed, register: &closedRows},
	}}
	searchList = &listSpec{screen: searchScreen, key: "search", views: searchViews()}

	listSpecs = []*listSpec{leadsList, preparingList, waitingList, talkingList, allList, searchList}
)

// searchViews is every Application, then each of internal/tracker's places.
func searchViews() []viewChoice {
	out := []viewChoice{{label: "All applications"}}
	for _, p := range tracker.Places() {
		out = append(out, viewChoice{value: strings.ToLower(string(p)), label: string(p), place: p})
	}
	return out
}

// sorts is the Sort select of one view. The first is the view's own order.
func (s *listSpec) sorts(v viewChoice) []sortChoice {
	out := []sortChoice{
		{"", "Saved order", tracker.SortDeadline},
		{"soonest", "Soonest", tracker.SortSoonest},
		{"company", "Company", tracker.SortCompany},
		{"fit", "Best fit", tracker.SortFit},
		{"coverage", "File coverage", tracker.SortCoverage},
	}
	if s == leadsList && v.place == tracker.PlaceLeads {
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
	a.registerRoutes(r, t)
	for _, spec := range listSpecs {
		r.get(spec.screen.Path, func(w http.ResponseWriter, q *http.Request) { a.listPage(w, q, t, spec) })
	}
}

// headView is the queue's head: the title, if the screen has one, the filter and selects.
type headView struct {
	Path, Title, Sub  string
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
	// Register is a list of work, drawn in place of Head, Rows and Foot.
	Register *registerPage
	Empty    *emptyState
	Foot     footView

	ids []string // every Application listed, in order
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
	if spec == waitingList && state.app == "" {
		a.held.arrive(r.Header.Get("HX-Request") == "", state.sort)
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
	if spec != searchList {
		a.remember(spec, state)
	}
	v := spec.view(state.view)
	if v.register != nil {
		return a.buildRegister(spec, v, state, apps, tracks, env, ws)
	}
	sorts := spec.sorts(v)
	chosenSort := sorts[max(slices.IndexFunc(sorts, func(c sortChoice) bool { return c.value == state.sort }), 0)]
	q := tracker.Query{Env: env, Search: state.text, Sort: chosenSort.sort, Place: v.place, People: spec == searchList}
	if onTrack {
		q.Track = tracker.OnTrack(trackName)
	}
	x := tracker.NewIndex(apps)
	found := x.Rows(q)
	data := listPageData{URL: a.address(spec.screen, state)}
	for _, r := range found {
		data.ids = append(data.ids, a.id(r.Folder))
	}
	if state.app != "" {
		data.Record = a.recordPage(spec, state, apps, data.ids, env, ws)
		return data
	}
	counts := make([]int, 0, len(spec.views))
	if spec != searchList { // with a count, the longest of Search all's is cut off
		for _, c := range spec.views {
			at := q
			at.Place = c.place
			counts = append(counts, x.Count(at))
		}
	}
	data.Head = a.head(spec, state, v, sorts, tracks, counts)
	for i, r := range found {
		row := a.row(r, spec, env, ws)
		picked := state
		picked.app = data.ids[i]
		row.App, row.Href, row.Pick = picked.app, a.address(spec.screen, picked), spec == leadsList
		data.Rows = append(data.Rows, row)
	}
	data.Foot = a.foot(spec, state, found)
	if len(found) == 0 {
		data.Empty = a.emptyList(spec, state, v, x, apps, q)
	}
	return data
}

// remember keeps the list as the Owner has it, for when they come back.
func (a *app) remember(spec *listSpec, state listState) {
	if state.from == fromToday {
		return // the address holds no list they chose
	}
	state.app, state.brief = "", ""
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
			Options: []choice{{Label: wordAllTracks}}},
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
	if spec == searchList {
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
	return state.view != "" || state.track != "" || state.text != "" || state.sort != ""
}

func (a *app) foot(spec *listSpec, state listState, found []store.Application) footView {
	f := footView{Bulk: spec == leadsList && len(found) > 0}
	if state.filtered() {
		f.Clear = a.address(spec.screen, listState{from: state.from})
	}
	unreadable := 0
	for _, r := range found {
		if r.Malformed != nil {
			unreadable++
		}
	}
	f.Count = plural(len(found)-unreadable, "application", "applications")
	if unreadable > 0 {
		f.Notes = append(f.Notes, plural(unreadable, "can’t be read", "can’t be read"))
	}
	return f
}
