package screens

import (
	"bytes"
	"embed"
	"html/template"
	"net/http"
	"sync"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// releasenotes holds one Markdown file of Release notes per version. The GitHub release shows the
// same file (scripts/check-release-notes.sh).
//
//go:embed templates releasenotes
var templateFiles embed.FS

const (
	htmlType   = "text/html; charset=utf-8"
	cannotDraw = "rolecall could not draw this page."
)

// parse reads the layout and the shared parts together with a screen's own files, which
// define "content", or a frame such as templates/desk.html and what it asks for. All of
// them have path, which builds addresses (routes.go), and hasHost, which reports whether
// a native Desktop host is present (host.go). With no files it is the shell alone. Call it once, when the route is registered: templates are
// embedded, so one that fails to parse is a bug.
func (a *app) parse(files ...string) *template.Template {
	files = append([]string{"templates/layout.html", "templates/parts.html", "templates/shared/*.html", "templates/handoff-status.html"}, files...)
	return template.Must(template.New("layout.html").Funcs(template.FuncMap{
		"path":    a.path,
		"hasHost": a.hasHost,
	}).ParseFS(templateFiles, files...))
}

// page is what the layout draws. Data is the screen's own, for its "content".
type page struct {
	Screen    screen
	Work      []screen // the lists
	Second    []screen // everything else the spine links to
	Search    screen
	DueToday  int // beside Today in the spine; 0 shows nothing
	Leads     int // beside Leads, the same
	Handoff   handoffStatus
	Undo      *undoAction // at the foot of the spine; nil keeps its place hidden
	Workspace string
	PostToken string
	Updates   *updateView
	// FirstBackup is where the backup taken before the first open is, until the Owner
	// dismisses the notice that says so.
	FirstBackup *store.FirstOpen
	// PrivacyNotes say who else can read the Workspace, until the Owner dismisses them.
	PrivacyNotes []string
	// DatabaseReplaced is true once another program replaced the open database.
	DatabaseReplaced bool
	// OldRecords are the files from before the import that changed since or cannot be read, until
	// the Owner dismisses them.
	OldRecords oldRecordsNotice
	Version    string // what live refresh's stream takes as already shown (versionHeader)
	// RootClass is the theme and text size the root element carries, from
	// config.toml: "dark" or "light", "large" for 120%. Empty
	// draws the defaults. The server sets it, so no page flashes the wrong theme.
	RootClass string
	Data      any
	// OOB marks a list screen's parts for the out-of-band swap a POST answers with.
	OOB bool

	hrefs map[string]string // where each screen's spine link goes, by its path
}

// Title is the page in the window's title: what it is about, or its screen.
func (p page) Title() string {
	if d, ok := p.Data.(interface{ PageTitle() string }); ok && d.PageTitle() != "" {
		return d.PageTitle()
	}
	return p.Screen.Name
}

// Href is where the spine's link for a screen goes.
func (p page) Href(s screen) string { return p.hrefs[s.Path] }

// AsksInPage reports that the page itself asks whether to look for updates, so no band does.
func (p page) AsksInPage() bool {
	today, ok := p.Data.(todayPage)
	return ok && today.Welcome != nil
}

// DueCount is DueToday for the "due-count" template.
func (p page) DueCount() int { return p.DueToday }

// render writes one full page.
func (a *app) render(w http.ResponseWriter, t *template.Template, s screen, data any) {
	a.renderPart(w, t, "layout.html", s, data)
}

// renderPart writes one template of a screen, drawn with what its full page is drawn with.
func (a *app) renderPart(w http.ResponseWriter, t *template.Template, name string, s screen, data any) {
	// The last undoable change, shared across tabs; nil keeps the slot hidden.
	var undo *undoAction
	if a.undoLog != nil {
		undo = a.undoLog.current()
	}
	var handoff handoffStatus
	if a.handoffs != nil {
		handoff = a.handoffStatus()
	}
	draw(w, t, name, page{
		Screen: s, Work: workScreens, Second: secondScreens, Search: searchScreen,
		Undo: undo, Handoff: handoff, Workspace: a.workspace.Root(), PostToken: a.postToken, Data: data,
		Version:   w.Header().Get(versionHeader),
		RootClass: a.rootClass(),
		Updates:   a.updateView(), FirstBackup: a.firstBackupNotice(), PrivacyNotes: a.workspace.NewPrivacyNotes(),
		DatabaseReplaced: a.workspace.DatabaseReplaced(), OldRecords: a.oldRecordsNotice(),
		DueToday: a.cachedDueToday(), Leads: a.leadCount(), hrefs: a.spineLinks(s, data),
	})
}

// spineLinks is where each spine link goes from the current screen. A list comes
// back as it was left, and Today starts fresh. The open list's own link is empty, which a
// browser reads as the address it is on, filters changed since the page loaded and all.
// Search starts fresh too. From a record, its list's link goes back to the list.
func (a *app) spineLinks(current screen, data any) map[string]string {
	links := map[string]string{}
	list, _ := data.(listPageData)
	for _, s := range workScreens {
		links[s.Path] = a.href(s)
		if s == current && s != todayScreen && list.Record == nil {
			links[s.Path] = ""
		}
	}
	links[todayScreen.Path] = a.path(todayScreen.Path)
	links[searchScreen.Path] = a.path(searchScreen.Path)
	if current == searchScreen {
		links[searchScreen.Path] = ""
	}
	return links
}

// maxPooledBuffer caps pooled HTML render buffers so one unusually large page does not
// stay pinned in memory.
const maxPooledBuffer = 512 << 10

var htmlBufPool = sync.Pool{
	New: func() any { return new(bytes.Buffer) },
}

// draw writes one template of t: a whole page, or a fragment htmx swaps in, such as a
// dialog's form or "feedback". It draws into memory first, so a template that fails gives
// an error rather than half of one.
func draw(w http.ResponseWriter, t *template.Template, name string, data any) {
	body := htmlBufPool.Get().(*bytes.Buffer)
	body.Reset()
	defer func() {
		if body.Cap() <= maxPooledBuffer {
			body.Reset()
			htmlBufPool.Put(body)
		}
	}()
	if err := t.ExecuteTemplate(body, name, data); err != nil {
		http.Error(w, cannotDraw, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", htmlType)
	_, _ = body.WriteTo(w) // an error here means the browser has gone
}
