package screens

import (
	"embed"
	"net/http"
	"net/url"
	"sync"
	"sync/atomic"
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
	backupPicks sync.Map // field ID to last native selection for this Workspace session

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
	visit    todayVisit
	held     heldRows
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
	machine           *Machine
	machineCache      machineConfigCache
	whatsNewMu        sync.Mutex
	whatsNewPending   string
	whatsNewPendingAt time.Time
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
	// saves counts the POSTs being answered from this Workspace, but not one that switches to
	// another, and saving is the same count, to read. The Workspace closes only once they end.
	saves  sync.WaitGroup
	saving atomic.Int64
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

// applicationHref is a saved Application as the pages name it, on the list that holds it.
func (a *app) applicationHref(x store.Application) string { return a.home(x).Href }

// screen is one entry in the spine. Path is what path takes, not a whole address.
type screen struct {
	Name, Path string
	// Short is the name in the spine of a narrow window, when Name is too long for it.
	Short string
	// Rescan is the label of the button that re-reads the Workspace, on the screens that
	// carry it.
	Rescan string
}

// The screens, named as in GLOSSARY.md and DESIGN.md.
var (
	todayScreen     = screen{Name: "Today", Path: "/today"}
	leadsScreen     = screen{Name: "Leads", Path: "/leads"}
	preparingScreen = screen{Name: string(tracker.PlacePreparing), Path: "/preparing"}
	waitingScreen   = screen{Name: string(tracker.PlaceWaiting), Short: "Waiting", Path: "/waiting"}
	talkingScreen   = screen{Name: string(tracker.PlaceTalking), Short: "Interviews", Path: "/interviews"}
	allScreen       = screen{Name: "All applications", Short: "All", Path: "/applications"}
	searchScreen    = screen{Name: "Search", Path: "/search"}
	statsScreen     = screen{Name: "How it’s going", Short: "Going", Path: "/stats"}
	profileScreen   = screen{Name: "Profile", Path: "/profile", Rescan: "Refresh"}
	settingsScreen  = screen{Name: "Settings", Path: "/settings"}
	helpScreen      = screen{Name: "Help", Path: "/help"}

	// The spine's two groups. Search stands above them, beside Add a Lead.
	workScreens   = []screen{todayScreen, leadsScreen, preparingScreen, waitingScreen, talkingScreen, allScreen}
	secondScreens = []screen{statsScreen, profileScreen, settingsScreen, helpScreen}
)

// router registers routes by method. A pattern without a method would also answer GET,
// which skips the Origin and token checks a POST passes, so there is no way to add one.
type router struct {
	app *app
	mux *http.ServeMux
}

// get registers a page or a file. A GET changes nothing the Owner decides, though opening a
// Document's history records an edit made outside Rolecall.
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

	// Undo, which every page has, redraws Settings when that is the page open.
	settingsT := a.parse("templates/desk.html", "templates/settings.html", "templates/settings/*.html")

	a.reminderRoutes(r)
	a.handoffRoutes(r)
	a.todayRoutes(r)
	a.listRoutes(r, settingsT) // Leads, the lists of work and Search
	a.compareRoutes(r)
	stats := a.parse("templates/stats.html", "templates/empty.html")
	r.get(statsScreen.Path, func(w http.ResponseWriter, q *http.Request) { a.statsPage(w, q, stats) })

	// Profile shares the desk frame with Settings.
	// It draws "state" for a missing Profile, so it parses empty.html too.
	profileT := a.parse("templates/desk.html", "templates/profile.html", "templates/profile-page/*.html", "templates/settings/controls.html", "templates/empty.html")
	a.profileRoutes(r, profileT)

	// Settings: a directory of pages and one page of settings changed in place. Adding or
	// editing something with several fields opens a dialog; everything else is one POST.
	partsT := a.parse()
	a.updateRoutes(r, partsT)
	r.get(settingsScreen.Path, a.settingsPageHandler(settingsT))
	r.post(preferencePath, a.savePreference(settingsT))
	r.post(preferredPath, a.savePreferred(settingsT))
	r.post(rulePath, a.saveRule(settingsT))
	r.post(agePath, a.saveAge(settingsT))
	r.post(gatePath, a.saveGate(settingsT))
	r.post(guardrailPath, a.saveGuardrail(settingsT))
	r.post(guardrailAllPath, a.saveAllGuardrails(settingsT))
	r.get(sourceNewPath, a.sourceNewHandler(settingsT))
	r.get(sourceEditPath, a.sourceEditHandler(settingsT))
	r.post("/settings/source/save", a.saveSource(settingsT))
	r.post(sourceTogglePath, a.toggleSource(settingsT))
	r.post(sourceCapPath, a.saveSourceCap(settingsT))
	r.post(sourceRemovePath, a.removeSource(settingsT))
	r.post(sourceCheckPath, a.checkSource(settingsT))
	r.get(sourceComparePath, a.sourceCompareHandler(settingsT))
	r.post(sourceConfirmPath, a.confirmSource(settingsT))
	r.get(trackNewPath, a.trackNewHandler(settingsT))
	r.post("/settings/track/add", a.addTrack(settingsT))
	r.post(trackStatePath, a.setTrackState(settingsT))
	r.post(saveSkippedPath, a.saveSkippedAd(settingsT))
	r.post(trackOverridePath, a.saveTrackOverride(settingsT))
	r.get(trackRolePath, a.trackRoleHandler(settingsT))
	r.post(trackRolePath, a.saveTrackRole(settingsT))
	r.get(trackPositioningPath, a.trackPositioningHandler(settingsT))
	r.post(trackPositioningPath, a.saveTrackPositioning(settingsT))
	r.get(trackRenamePath, a.trackRenameHandler(settingsT))
	r.post(trackRenamePath, a.renameTrack(settingsT))
	r.post(trackAdoptPath, a.adoptTrack(settingsT))
	r.post(trackMovePath, a.moveTrack(settingsT))
	r.get(trackInUsePath, a.trackInUseHandler(settingsT))
	r.post(trackRemovePath, a.removeTrack(settingsT))
	r.post(configPath, a.saveConfig(settingsT))
	r.post("/settings/backup", a.saveBackup(settingsT))
	r.post("/backup-notice/dismiss", a.dismissFirstBackup)
	r.post("/privacy-notice/dismiss", a.dismissPrivacyNotes)
	r.post("/old-records-notice/dismiss", a.dismissOldRecords)
	r.post("/settings/backup/migrate", a.copyToDefault(settingsT))
	r.post("/settings/restore", a.restoreBackup(settingsT))
	r.post(backupPickPath, a.pickBackupFolder(settingsT))
	r.post(settingsWorkspaceSwitchPath, a.switchWorkspace(settingsT))

	a.helpRoutes(r, a.parse("templates/help.html"))

	a.editorRoutes(r, partsT) // open one file of an Application in the Owner's Editor
	downloadsT := a.parse("templates/downloads.html")
	a.downloadRoutes(r, settingsT, downloadsT)
	return recordFailures(mux, a.workspace, a.base)
}
