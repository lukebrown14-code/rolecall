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

// The list screens (register.go). All that one shows is in its address. With app, the address is that Application's own page (record.go), and the rest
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
	// What a record was opened from, when it was no list: Back then goes there.
	fromToday  = "today"
	fromSearch = "search"

	// trackPrefix marks a chosen Track, so that none reads as All and "t:" as No track.
	trackPrefix = "t:"
	// maxSearch is the most of a search that is read, in bytes.
	maxSearch = 200
)

// viewChoice is one view of a screen, a tab when there are several. value is what the address says,
// "" for the screen's first.
type viewChoice struct {
	value, label string
	place        tracker.Place
	register     *register
}

// listSpec is what one list screen offers.
type listSpec struct {
	screen screen
	views  []viewChoice
}

const keyPreparing = "preparing"

var (
	leadsList = &listSpec{screen: leadsScreen, views: []viewChoice{
		{label: "To decide", place: tracker.PlaceLeads, register: &decideRows},
		{value: toneDismissed, label: wordDismissed, place: tracker.PlaceDismissed, register: &dismissedRows},
		{value: "filtered", label: labelFiltered, place: tracker.PlaceFiltered, register: &filteredRows},
	}}
	preparingList = &listSpec{screen: preparingScreen, views: []viewChoice{{place: tracker.PlacePreparing, register: &preparingRows}}}
	waitingList   = &listSpec{screen: waitingScreen, views: []viewChoice{{place: tracker.PlaceWaiting, register: &waitingRows}}}
	talkingList   = &listSpec{screen: talkingScreen, views: []viewChoice{{place: tracker.PlaceTalking, register: &talkingRows}}}
	allList       = &listSpec{screen: allScreen, views: []viewChoice{
		{label: "Everything", place: tracker.PlaceAll, register: &allRows},
		{value: toneClosed, label: labelClosed, place: tracker.PlaceClosed, register: &closedRows},
	}}

	listSpecs = []*listSpec{leadsList, preparingList, waitingList, talkingList, allList}
)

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
	return a.parse("templates/list.html", "templates/record.html", "templates/empty.html",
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
	a.searchRoutes(r)
	for _, spec := range listSpecs {
		r.get(spec.screen.Path, func(w http.ResponseWriter, q *http.Request) { a.listPage(w, q, t, spec) })
	}
}

// listPageData is what a list screen's templates draw: a list, or the one Application its
// address names.
type listPageData struct {
	URL      string // the address of what the page shows, for the location bar
	Record   *recordPage
	Register *registerPage
	Empty    *emptyState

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
	a.remember(spec, state)
	return a.buildRegister(spec, spec.view(state.view), state, apps, tracks, env, ws)
}

// remember keeps the list as the Owner has it, for when they come back.
func (a *app) remember(spec *listSpec, state listState) {
	if state.from != "" {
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

// plural is "1 application", "2 applications".
func plural(n int, one, many string) string {
	if n == 1 {
		return "1 " + one
	}
	return strconv.Itoa(n) + " " + many
}
