package web

import (
	"html/template"
	"net/http"
	"net/url"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"unicode/utf8"

	core "github.com/lukebrown14-code/rolecall/internal/app"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// The list screens: Today, Leads, Drafts, Pipeline and Search all. All that one shows is
// in its address: view, track, sort, q and app, with packet=1 for a Ready packet on Today,
// list=1 for automatic selection (a narrow window then shows the list) and from on
// Search all. The domain rules in internal/app determine membership and order.

// The address parameters.
const (
	paramView   = "view"
	paramTrack  = "track"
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
	followUpDue = string(core.ViewFollowUps)
)

// viewChoice is one view of a screen's View select. Value is what the address says, "" for
// the screen's first; the rest is what it asks internal/app for.
type viewChoice struct {
	value, label string
	view         core.View
	group        core.Group     // Search all
	kind         core.TodayKind // Today; zero is everything
}

// sortChoice is one order of the Sort select.
type sortChoice struct {
	value, label string
	sort         core.Sort
}

// listSpec is what one list screen offers.
type listSpec struct {
	screen screen
	key    string // names it in Search all's from
	list   core.Screen
	views  []viewChoice
}

var (
	todayList = &listSpec{screen: todayScreen, key: "today", views: []viewChoice{
		{label: todayScreen.Name},
		{value: "closing", label: "Closing soon", kind: core.TodayClosing},
		{value: "appointments", label: "Appointments", kind: core.TodayStep},
		{value: "follow-ups", label: followUpDue, kind: core.TodayFollowUp},
		{value: viewReady, label: "Ready packets", view: core.ViewReady},
	}}
	leadsList = &listSpec{screen: leadsScreen, key: "leads", list: core.Leads, views: []viewChoice{
		{label: leadsScreen.Name, view: core.ViewLeads},
		{value: "dismissed", label: "Dismissed", view: core.ViewDismissed},
		{value: "filtered", label: labelFiltered, view: core.ViewFiltered},
	}}
	draftsList = &listSpec{screen: draftsScreen, key: "drafts", list: core.Drafts, views: []viewChoice{
		{label: draftsScreen.Name, view: core.ViewDrafts},
		{value: "deadlines", label: "Deadlines", view: core.ViewDeadlines},
	}}
	pipelineList = &listSpec{screen: pipelineScreen, key: "pipeline", list: core.Pipeline, views: []viewChoice{
		{label: "Active", view: core.ViewCombined},
		{value: "inactive", label: "Include inactive", view: core.ViewIncludingInactive},
		{value: "lead", label: "Lead", view: core.ViewLead},
		{value: "shortlisted", label: "Shortlisted", view: core.ViewShortlisted},
		{value: "preparing", label: "Preparing", view: core.ViewPreparing},
		{value: viewReady, label: labelReady, view: core.ViewReady},
		{value: "applied", label: "Applied", view: core.ViewApplied},
		{value: "interviewing", label: labelInterview, view: core.ViewInterviewing},
		{value: "offer", label: "Offer", view: core.ViewOffer},
		{value: "accepted", label: "Accepted", view: core.ViewAccepted},
		{value: "closed", label: labelClosed, view: core.ViewClosed},
		{value: "follow-ups", label: followUpDue, view: core.ViewFollowUps},
	}}
	searchList = &listSpec{screen: searchScreen, key: "search", views: searchViews()}

	listSpecs = []*listSpec{todayList, leadsList, draftsList, pipelineList, searchList}
)

// supportsBulk reports that a screen takes the bulk selection: the work lists whose rows
// are one kind of work, not Today (several kinds) or Search all.
func (s *listSpec) supportsBulk() bool {
	return s == leadsList || s == draftsList || s == pipelineList
}

// searchViews is every Status, then each of internal/app's groups.
func searchViews() []viewChoice {
	out := []viewChoice{{label: "All applications"}}
	for _, g := range core.Groups() {
		out = append(out, viewChoice{value: strings.ToLower(string(g)), label: string(g), group: g})
	}
	return out
}

// sorts is the Sort select of one view. The first is the view's own order; Today's is
// soonest first.
func (s *listSpec) sorts(v viewChoice) []sortChoice {
	rest := []sortChoice{
		{"company", "Company", core.SortCompany},
		{"fit", "Best fit", core.SortFit},
		{"coverage", "File coverage", core.SortCoverage},
	}
	if s == todayList {
		return append([]sortChoice{{"", "Soonest", core.SortDeadline}}, rest...)
	}
	out := append([]sortChoice{{"", "Saved order", core.SortDeadline}, {"soonest", "Soonest", core.SortSoonest}}, rest...)
	if s == leadsList && v.view == core.ViewLeads {
		out = append(out, sortChoice{"newest", "Newest added", core.SortNewest})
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

// listState is what a list screen's address holds.
type listState struct {
	layout                  string // Pipeline presentation
	fields                  core.PipelineFields
	view, track, sort, text string
	app                     string // an Application id
	packet                  bool   // selected from Ready packets, even if also listed by deadline
	tab                     string // the record's reading tab, "" for the first
	auto                    bool   // app was not picked by the Owner
	from                    string // Search all: the screen to go back to
}

// readState reads an address, keeping only what the screen offers.
func (s *listSpec) readState(q url.Values) listState {
	v := s.view(q.Get(paramView))
	st := listState{view: v.value, text: q.Get(paramText), app: q.Get(paramApp), auto: q.Get(paramList) == "1"}
	for len(st.text) > maxSearch || !utf8.ValidString(st.text) {
		_, size := utf8.DecodeLastRuneInString(st.text)
		st.text = strings.ToValidUTF8(st.text[:len(st.text)-size], "")
	}
	if t := q.Get(paramTrack); strings.HasPrefix(t, trackPrefix) {
		st.track = t
	}
	if s == pipelineList {
		st.layout = pipelineLayout(q.Get(paramLayout))
		st.fields = core.PipelineFields{Fit: q.Get("fit"), Interest: q.Get("interest"), Salary: q.Get("salary"), Arrangement: q.Get("arrangement"), Deadline: q.Get("deadline"), Source: q.Get("source")}
	}
	st.packet = s == todayList && v.value == "" && q.Get(paramPacket) == "1"
	st.tab = readTab(q.Get(paramTab))
	if i := slices.IndexFunc(s.sorts(v), func(c sortChoice) bool { return c.value == q.Get(paramSort) }); i >= 0 {
		st.sort = s.sorts(v)[i].value
	}
	if s == searchList {
		if from := q.Get(paramFrom); from != "" && from != todayList.key && screenKeyed(from) != nil {
			st.from = from
		}
	}
	return st
}

// query is the state as an address's query, leaving out what is as it starts.
func (st listState) query() string {
	q := url.Values{}
	set := func(k, v string) {
		if v != "" {
			q.Set(k, v)
		}
	}
	set("fit", st.fields.Fit)
	set("interest", st.fields.Interest)
	set("salary", st.fields.Salary)
	set("arrangement", st.fields.Arrangement)
	set("deadline", st.fields.Deadline)
	set("source", st.fields.Source)
	set(paramLayout, st.layout)
	set(paramView, st.view)
	set(paramTrack, st.track)
	set(paramSort, st.sort)
	set(paramText, st.text)
	set(paramApp, st.app)
	if st.packet {
		set(paramPacket, "1")
	}
	set(paramTab, st.tab)
	set(paramFrom, st.from)
	if st.auto && st.app != "" {
		q.Set(paramList, "1")
	}
	return q.Encode()
}

// address is the screen's full address for a state.
func (a *app) address(s screen, st listState) string {
	if q := st.query(); q != "" {
		return a.path(s.Path) + "?" + q
	}
	return a.path(s.Path)
}

// home is where an Application is listed now: its screen and view in words, and the address
// that opens it there, chosen and with no filter that could hide it.
func (a *app) home(r store.Application) link {
	where, view := core.Location(r)
	for _, spec := range listSpecs {
		if spec.list != where || spec.list == "" {
			continue
		}
		for _, v := range spec.views {
			if v.view != view {
				continue
			}
			label := spec.screen.Name
			if v.label != label {
				label += " › " + v.label
			}
			return link{Label: label, Href: a.address(spec.screen, listState{view: v.value, app: a.id(r.Folder)})}
		}
	}
	return link{Label: searchScreen.Name, Href: a.address(searchScreen, listState{app: a.id(r.Folder)})}
}

// screenKeyed is the screen Search all can go back to by that name, or nil.
func screenKeyed(key string) *screen {
	for _, s := range []screen{todayScreen, leadsScreen, draftsScreen, pipelineScreen, statsScreen, profileScreen, settingsScreen} {
		if strings.TrimPrefix(s.Path, "/") == key {
			return &s
		}
	}
	return nil
}

// listMemory keeps each list's last filters and chosen Application for this run, so that
// moving between screens does not lose them. Today and Search all start fresh.
type listMemory struct {
	mu      sync.Mutex
	queries map[string]string // by screen path
}

func (m *listMemory) set(path, query string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.queries == nil {
		m.queries = map[string]string{}
	}
	m.queries[path] = query
}

func (m *listMemory) get(path string) string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.queries[path]
}

// href is where the masthead, or a way back, sends the Owner for a screen: a list comes
// back as it was left.
func (a *app) href(s screen) string {
	if q := a.lists.get(s.Path); q != "" {
		return a.path(s.Path) + "?" + q
	}
	return a.path(s.Path)
}

// listTemplates is everything a list screen draws. The Add dialog redraws the list too, so
// both use the one set.
func (a *app) listTemplates() *template.Template {
	// Parse the frames before the components that fill their blocks.
	return a.parse("templates/split.html", "templates/list.html", "templates/lists/*.html",
		"templates/today-dashboard.html", "templates/record.html", "templates/detail.html",
		"templates/record/*.html", "templates/empty.html", "templates/add.html",
		"templates/move-dialog.html", "templates/edit.html", "templates/external.html",
		"templates/bulk.html", "templates/application-events.html")
}

// listRoutes registers the list screens and the masthead's count of what is due.
func (a *app) listRoutes(r router) {
	a.hub.onChange(a.snapshot.drop)
	t := a.listTemplates()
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
	apps, err := a.applications(false)
	if err != nil {
		return 0
	}
	env, _ := a.env()
	return len(core.TodayFor(apps, env).Due)
}

// entry is one row to draw: an Application and, on Today, why it is there.
type entry struct {
	app   store.Application
	today *core.TodayItem
}

// listing is what a list screen finds for a state.
type listing struct {
	rows, expired, ready []entry
	counts               []int // per view of the screen; Search all has none
}

// find lists the state's rows and counts every view under the same filters. A count leaves
// out the rows that cannot be read. Search all's View select names its groups only, as the
// design has it: with a count, the longest is cut off.
func (s *listSpec) find(x *core.Index, apps []store.Application, q core.Query, v viewChoice) listing {
	var out listing
	switch s {
	case todayList:
		var matched []store.Application
		for _, a := range apps {
			if q.Matches(a) {
				matched = append(matched, a)
				if a.Malformed == nil && core.Stage(a) == string(core.ViewReady) {
					out.ready = append(out.ready, entry{app: a})
				}
			}
		}
		today := core.TodayFor(matched, q.Env)
		entries := func(items []core.TodayItem, kind core.TodayKind) []entry {
			var out []entry
			for _, item := range items {
				if kind == 0 || item.Kind == kind {
					out = append(out, entry{app: item.App, today: &item})
				}
			}
			core.Reorder(out, func(e entry) store.Application { return e.app }, q.Sort, q.Env)
			return out
		}
		for _, c := range s.views {
			if c.view == core.ViewReady {
				out.counts = append(out.counts, len(out.ready))
			} else {
				out.counts = append(out.counts, len(entries(today.Due, c.kind)))
			}
		}
		core.Reorder(out.ready, func(e entry) store.Application { return e.app }, q.Sort, q.Env)
		if v.view == core.ViewReady {
			out.rows = out.ready
			break
		}
		out.rows = entries(today.Due, v.kind)
		if v.value == "" {
			out.expired = entries(today.Expired, 0)
		}
	case searchList:
		for _, a := range x.SearchAll(q, v.group) {
			out.rows = append(out.rows, entry{app: a})
		}
	default:
		q.Screen = s.list
		for _, c := range s.views {
			q.View = c.view
			out.counts = append(out.counts, x.Count(q)-x.Unreadable(q))
		}
		q.View = v.view
		for _, a := range x.Rows(q) {
			out.rows = append(out.rows, entry{app: a})
		}
	}
	return out
}

// headView is the queue's head: the title, if the screen has one, the filter and selects.
type headView struct {
	Filters           []selectBox
	Layout            *selectBox
	Path, Title, Sub  string
	Heading           string // the screen's name, where no visible title says it
	Back              *link
	Search            searchField
	View, Track, Sort selectBox
	Chosen, From, Tab string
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
	Board       []pipelineColumn
	Expired     []queueRow
	ExpiredOpen bool
	Empty       *emptyState
	Foot        footView
	Pane        recordView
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
	data := a.buildList(spec, state, apps, env, ws, r.Header.Get("HX-Trigger") == "record-body")
	a.render(w, t, spec.screen, data)
}

func (a *app) buildList(spec *listSpec, state listState, apps []store.Application, env core.Env, ws workspaceFacts, refreshed bool) listPageData {
	tracks := core.Tracks(apps, ws.tracks)
	trackName, onTrack := strings.CutPrefix(state.track, trackPrefix)
	if onTrack && trackName != "" && !slices.Contains(tracks, trackName) {
		state.track, onTrack = "", false // a Track that has gone filters nothing
	}
	v := spec.view(state.view)
	sorts := spec.sorts(v)
	chosenSort := sorts[max(slices.IndexFunc(sorts, func(c sortChoice) bool { return c.value == state.sort }), 0)]
	q := core.Query{Env: env, Search: state.text, Sort: chosenSort.sort}
	if onTrack {
		q.Track = core.OnTrack(trackName)
	}
	all := apps
	if spec == pipelineList && state.fields != (core.PipelineFields{}) {
		apps = nil
		for _, r := range all {
			if state.fields.Matches(r, ws.payFX) {
				apps = append(apps, r)
			}
		}
	}
	x := core.NewIndex(apps)
	found := spec.find(x, apps, q, v)

	// The chosen Application: the address's, while the list holds it, else the first.
	wanted := a.folderOf(state.app)
	at := func(rows []entry, folder string) *store.Application {
		for i := range rows {
			if rows[i].app.Folder == folder {
				return &rows[i].app
			}
		}
		return nil
	}
	var chosen *store.Application
	inExpired := false
	if state.packet {
		chosen = at(found.ready, wanted)
		state.packet = chosen != nil
	}
	if wanted != "" && chosen == nil {
		if chosen = at(found.rows, wanted); chosen == nil {
			chosen = at(found.expired, wanted)
			inExpired = chosen != nil
		}
	}
	var notice *paneNotice
	if chosen == nil {
		if wanted != "" && refreshed {
			if i := slices.IndexFunc(apps, func(x store.Application) bool { return x.Folder == wanted }); i >= 0 {
				where := a.home(apps[i])
				notice = &paneNotice{Text: name(a.id(wanted), apps[i]) + " is no longer in this list · now in", Where: &where}
			}
		}
		state.auto = true
		if len(found.rows) > 0 {
			chosen = &found.rows[0].app
			if state.layout == layoutBoard {
				chosen = firstBoardCard(found.rows)
			}
		}
	}
	state.app = ""
	if chosen != nil {
		state.app = a.id(chosen.Folder)
	}
	canonical := a.address(spec.screen, state)

	data := listPageData{
		splitFrame: splitFrame{Record: state.app, ListFirst: state.app == "" || state.auto},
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
	rows := func(entries []entry) []queueRow {
		var out []queueRow
		for _, e := range entries {
			id := a.id(e.app.Folder)
			row := a.row(e, spec, v, env, ws)
			picked := state
			picked.app, picked.auto, picked.packet = id, false, false
			row.App, row.Href, row.Current, row.Pick = id, a.address(spec.screen, picked), !state.packet && id == state.app, spec.supportsBulk()
			out = append(out, row)
		}
		return out
	}
	data.Rows, data.Expired = rows(found.rows), rows(found.expired)
	if state.layout == layoutBoard {
		data.Board = a.pipelineBoard(data.Rows)
	}
	data.ExpiredOpen = inExpired || state.text != ""
	data.Foot = a.foot(spec, state, v, found)
	if len(found.rows) == 0 {
		data.Empty = a.emptyList(spec, state, v, x, all, q, found)
	}
	if chosen != nil {
		data.Name = name(state.app, *chosen)
		data.Pane = a.record(*chosen, env)
		if spec == pipelineList {
			data.Pane.Status = core.Stage(*chosen)
		}
		data.Pane.Detail = a.detail(*chosen, env, ws, spec, state, data.Pane.Timing)
	} else {
		empty := data.Empty
		if empty != nil && empty.Clear != "" && len(found.expired) == 0 {
			empty = &emptyState{Heading: "No application selected", Text: "Choose an application from the queue."}
		}
		if data.Dashboard != nil && data.Dashboard.HasActions() {
			empty = &emptyState{Heading: "Choose an application", Text: "Open an item in Today to see its details."}
		}
		data.Pane = recordView{Empty: empty}
	}
	data.Pane.URL, data.Pane.Notice = canonical, notice

	if spec != todayList && spec != searchList {
		// Navigation restores the browser’s layout preference, even if an old tab refreshed last.
		state.layout = ""
		a.lists.set(spec.screen.Path, state.query())
	}
	return data
}

// id is an Application folder as an address names it: its path under jobs/.
func (a *app) id(folder string) string {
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

func (a *app) head(spec *listSpec, state listState, env core.Env, v viewChoice, sorts []sortChoice, tracks []string, counts []int) headView {
	h := headView{
		Path:    a.path(spec.screen.Path),
		Heading: spec.screen.Name,
		Chosen:  state.app,
		From:    state.from,
		Tab:     state.tab,
		Search:  searchField{Label: "Filter", Name: "Filter " + spec.screen.Name + " by company or title", Value: state.text, Placeholder: "Company or title"},
		View:    selectBox{ID: paramView, Name: paramView, Label: "View", Bare: true, Selected: v.value},
		Track: selectBox{ID: paramTrack, Name: paramTrack, Label: "Track", Bare: true, Selected: state.track,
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
		h.Track.Options = append(h.Track.Options, choice{Value: trackPrefix + t, Label: core.TrackLabel(t)})
	}
	if state.track == trackPrefix && !slices.Contains(tracks, "") {
		h.Track.Options = append(h.Track.Options, choice{Value: trackPrefix, Label: core.NoTrack})
	}
	for _, c := range sorts {
		h.Sort.Options = append(h.Sort.Options, choice{Value: c.value, Label: c.label})
	}
	switch spec {
	case pipelineList:
		h.Layout = &selectBox{ID: paramLayout, Name: paramLayout, Label: "Layout", Bare: true, Selected: orTable(state.layout),
			Options: []choice{{Value: layoutTable, Label: "Table"}, {Value: layoutBoard, Label: "Board"}}}
	case todayList:
		h.Title, h.Sub = env.Now.Format("Monday, 2 Jan"), "Follow-ups due and the next seven days"
	case searchList:
		h.Heading, h.Title = "", searchScreen.Name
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
	return state.view != "" || state.track != "" || state.text != "" || state.sort != "" || state.fields != (core.PipelineFields{})
}

func (state listState) cleared() listState {
	return listState{layout: state.layout, from: state.from}
}

func (a *app) foot(spec *listSpec, state listState, v viewChoice, found listing) footView {
	f := footView{Bulk: spec.supportsBulk() && len(found.rows)+len(found.expired) > 0}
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
		if c := core.CoverageOf(e.app); c.Have == c.Need() {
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
	f.Count = plural(listed, "application", "applications")
	if unreadable > 0 {
		f.Notes = append(f.Notes, plural(unreadable, "can’t be read", "can’t be read"))
	}
	if spec == draftsList {
		f.Notes = append(f.Notes, plural(complete, "complete set", "complete sets"))
	}
	return f
}

func pipelineFilters(apps []store.Application, f core.PipelineFields) []selectBox {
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
