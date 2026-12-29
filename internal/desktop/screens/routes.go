package screens

import (
	"embed"
	"net/http"
	"net/url"
	"sync"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/doctor"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/sweep"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

//go:embed static
var staticFiles embed.FS

// app is what every page needs.
type app struct {
	reminders  reminderList
	workspace  *store.Store
	jobsPrefix string // filepath.Join(workspace.Root(), "jobs") + separator, for fast id()
	base       string // this run's random path; only path reads it
	postToken  string
	hub        *hub
	keepAlive  time.Duration
	// followUpDays is the Owner's Follow-up period (config.toml's follow_up_days), which
	// Stats counts Responses against. Zero means reporting's own default.
	followUpDays int
	// now is the clock, so a test can fix the day the reports are read for; nil is
	// time.Now. Its zone is the Owner's.
	now      func() time.Time
	snapshot snapshot
	lists    listMemory
	// setup and lookup are what the first-run summary checks (internal/doctor): the
	// Workspace's Plugin, Harness and Editor settings, and how a command is resolved.
	setup  doctor.Setup
	lookup doctor.LookupPath
	// setupOnce guards the first-run summary, so doctor runs at most once per run.
	setupOnce sync.Once
	firstRun  *setupSummary
	// undoLog is the last undoable change, shared across every tab of this run.
	undoLog  *undoHolder
	handoffs *handoffs
	// session makes the changes to Applications that can be undone, for every tab.
	session *tracker.Session
	// machine is this computer's settings (config.toml), read afresh so a change in
	// Settings takes effect without a restart. nil when serve was given none.
	machine      *Machine
	machineCache machineConfigCache
	// external is the process boundary the Editor is opened through (external.go). nil
	// uses internal/process; a test passes its own and starts no program.
	external *External
	// fetcher is how adding from a link and checking a Source reach the web.
	fetcher sweep.Fetcher
	// host is the native Desktop shell (host.go). nil in browser mode, which hides
	// host-only actions.
	host Host
	// reveals tracks opaque tokens for files downloaded into the Downloads folder during
	// this server run so Reveal never accepts arbitrary paths from HTTP requests.
	reveals *tokenStore[[]string]
	// server is the owning loopback Server, used to rebind the active Workspace live.
	server *Server
	// batches tracks in-progress "Download all PDFs" clash state machines keyed by opaque
	// random tokens so HTTP requests never supply paths or file lists.
	batches *tokenStore[*downloadBatch]
}

// clock is the moment a page is drawn for, in the Owner's time zone.
func (a *app) clock() time.Time {
	if a.now != nil {
		return a.now()
	}
	return time.Now()
}

// path is the one way to build an address. Every page, file and action is under this run's
// random path, so an address written out by hand, such as "/leads", answers 404. Go code
// calls a.path("/leads"), and a template writes {{path "/leads"}}.
func (a *app) path(p string) string { return a.base + p }

// addressOf builds an address under this run's path with query values.
func (a *app) addressOf(path string, more ...string) string {
	q := url.Values{}
	for i := 0; i+1 < len(more); i += 2 {
		q.Set(more[i], more[i+1])
	}
	if len(q) == 0 {
		return a.path(path)
	}
	return a.path(path) + "?" + q.Encode()
}

// applicationHref is a saved Application as the pages name it, on the screen that lists
// its Status: the README's /<screen>?app=<id>.
func (a *app) applicationHref(x store.Application) string {
	screen := pipelineScreen.Path
	switch x.Status {
	case store.StatusLead:
		screen = leadsScreen.Path
	case store.StatusDraft:
		screen = draftsScreen.Path
	}
	return a.path(screen) + "?app=" + url.QueryEscape(a.id(x.Folder))
}

// screen is one entry in the masthead. Path is what path takes, not a whole address.
type screen struct {
	Name, Path string
	// Rescan is the label of the button that re-reads the Workspace, on the screens that
	// carry it.
	Rescan string
}

// The screens, named as in GLOSSARY.md and DESIGN.md.
var (
	todayScreen     = screen{Name: "Today", Path: "/today"}
	leadsScreen     = screen{Name: "Leads", Path: "/leads"}
	draftsScreen    = screen{Name: "Drafts", Path: "/drafts"}
	submittedScreen = screen{Name: "Submitted", Path: "/submitted"}
	pipelineScreen  = screen{Name: "Pipeline", Path: "/pipeline"}
	searchScreen    = screen{Name: "Search all", Path: "/search"}
	statsScreen     = screen{Name: "Stats", Path: "/stats"}
	profileScreen   = screen{Name: "Profile", Path: "/profile", Rescan: "Refresh"}
	settingsScreen  = screen{Name: "Settings", Path: "/settings", Rescan: "Rescan"}

	// The masthead's two groups; Search all stands between them.
	workScreens = []screen{todayScreen, leadsScreen, draftsScreen, submittedScreen, pipelineScreen}
	moreScreens = []screen{statsScreen, profileScreen, settingsScreen}
)

// router registers routes by method. A pattern without a method would also answer GET,
// which skips the Origin and token checks a POST passes, so there is no way to add one.
type router struct {
	app *app
	mux *http.ServeMux
}

// get registers a page or a file. A GET never changes anything.
func (r router) get(pattern string, h http.HandlerFunc) {
	r.mux.HandleFunc("GET "+r.app.path(pattern), func(w http.ResponseWriter, q *http.Request) {
		if r.app.hub != nil {
			w.Header().Set(versionHeader, r.app.hub.version())
		}
		h(w, q)
	})
}

// post registers a change. It has already passed the checks in security.go, so it must be
// sent by htmx from a rolecall page.
func (r router) post(pattern string, h http.HandlerFunc) {
	r.mux.HandleFunc("POST "+r.app.path(pattern), func(w http.ResponseWriter, q *http.Request) {
		if r.app.hub != nil {
			defer r.app.hub.touch() // not every change is broadcast
		}
		h(w, q)
	})
}

// routes lists every address the Desktop app answers. Each screen's task swaps its own
// placeholder line for the real handler and adds its other routes below. Patterns here are
// written without the random path, which get and post add; everywhere else path adds it.
//
// Two rules for a screen:
//   - Escape an id with url.PathEscape before it goes in an address:
//     a.path("/leads/" + url.PathEscape(id)). An id holds a slash, and its folder's name
//     can hold "?" or "#".
//   - Wrap rendered Workspace Markdown in an element with hx-disable. Otherwise an hx- or
//     data-hx- attribute in a saved job ad could send a POST with this page's token.
func (a *app) routes() http.Handler {
	mux := http.NewServeMux()
	r := router{app: a, mux: mux}
	r.get("/static/", http.StripPrefix(a.path(""), http.FileServerFS(staticFiles)).ServeHTTP)
	r.get("/{$}", http.RedirectHandler(a.path(todayScreen.Path), http.StatusSeeOther).ServeHTTP)
	r.get("/events", a.events)
	r.post("/rescan", a.rescan)

	a.reminderRoutes(r)
	a.handoffRoutes(r)
	a.listRoutes(r) // Today, Leads, Drafts, Submitted, Pipeline and Search all
	stats := a.parse("templates/stats.html", "templates/stats/*.html")
	r.get(statsScreen.Path, func(w http.ResponseWriter, q *http.Request) { a.statsPage(w, q, stats) })

	// Profile shares the desk frame with Settings.
	// It draws "state" for a missing Profile, so it parses empty.html too.
	profileT := a.parse("templates/desk.html", "templates/profile.html", "templates/profile-page/*.html", "templates/empty.html")
	a.profileRoutes(r, profileT)

	// Settings (W13a): the desk frame, its directory, and the Search, Rules and Sources
	// groups. The frame is parsed once; every group's form is one of its templates.
	settingsT := a.parse("templates/desk.html", "templates/settings.html", "templates/settings/*.html")
	partsT := a.parse()
	r.get(settingsScreen.Path, a.settingsPageHandler(settingsT))
	r.get(searchPreferencesPath, a.searchPreferencesHandler(settingsT))
	r.post(searchPreferencesPath, a.saveSearchPreferences(settingsT))
	r.get("/settings/search/places", a.placesHandler(settingsT))
	r.post("/settings/search/places", a.savePlaces(settingsT))
	r.get("/settings/search/preferred", a.preferredHandler(settingsT))
	r.post("/settings/search/preferred", a.savePreferred(settingsT))
	r.get("/settings/search/remote", a.remoteHandler(settingsT))
	r.post("/settings/search/remote", a.saveRemote(settingsT))
	r.get("/settings/rule", a.ruleHandler(settingsT))
	r.post("/settings/rule", a.saveRule(settingsT))
	r.get("/settings/source/new", a.sourceNewHandler(settingsT))
	r.get("/settings/source/edit", a.sourceEditHandler(settingsT))
	r.post("/settings/source/save", a.saveSource(settingsT))
	r.post("/settings/source/toggle", a.toggleSource(settingsT))
	r.post("/settings/source/remove", a.removeSource(settingsT))
	r.post("/settings/source/check", a.checkSource(settingsT))
	// Settings (W13b): Documents (the Build gates), Tracking (Tracks and Follow-up days),
	// This machine (config.toml) and Appearance (theme, text size, density).
	r.get("/settings/gate", a.gateHandler(settingsT))
	r.post("/settings/gate", a.saveGate(settingsT))
	r.get("/settings/track/new", a.trackNewHandler(settingsT))
	r.post("/settings/track/add", a.addTrack(settingsT))
	r.post("/settings/track/state", a.setTrackState(settingsT))
	r.get(trackRolePath, a.trackRoleHandler(settingsT))
	r.post(trackRolePath, a.saveTrackRole(settingsT))
	r.get(trackPositioningPath, a.trackPositioningHandler(settingsT))
	r.post(trackPositioningPath, a.saveTrackPositioning(settingsT))
	r.get("/settings/track/rename", a.trackRenameHandler(settingsT))
	r.post("/settings/track/rename", a.renameTrack(settingsT))
	r.post("/settings/track/adopt", a.adoptTrack(settingsT))
	r.post("/settings/track/move", a.moveTrack(settingsT))
	r.get("/settings/track/in-use", a.trackInUseHandler(settingsT))
	r.post("/settings/track/remove", a.removeTrack(settingsT))
	r.get("/settings/config", a.configHandler(settingsT))
	r.post("/settings/config", a.saveConfig(settingsT))
	r.post("/settings/backup", a.saveBackup)
	r.post("/settings/restore", a.restoreBackup)
	r.post(backupPickPath, a.pickBackupFolder(settingsT))
	r.post(settingsWorkspaceSwitchPath, a.switchWorkspace(settingsT))

	// Help (W14): the Settings frame's own page, reached from its directory.
	helpT := a.parse("templates/desk.html", "templates/help.html")
	a.helpRoutes(r, helpT)

	a.editorRoutes(r, partsT) // open one file of an Application in the Owner's Editor
	downloadsT := a.parse("templates/downloads.html")
	a.downloadRoutes(r, settingsT, downloadsT)
	return recordFailures(mux, a.workspace, a.base)
}
