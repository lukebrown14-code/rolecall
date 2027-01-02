package screens

import (
	"bytes"
	"embed"
	"hash/fnv"
	"html/template"
	"net/http"
	"slices"
	"strings"
	"sync"
	"unicode"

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
// define "content", or a frame such as templates/split.html and what it asks for. All of
// them have path, which builds addresses (routes.go), and hasHost, which reports whether
// a native Desktop host is present (host.go). With no files it is the shell alone, with
// its placeholder content. Call it once, when the route is registered: templates are
// embedded, so one that fails to parse is a bug.
func (a *app) parse(files ...string) *template.Template {
	files = append([]string{"templates/layout.html", "templates/parts.html", "templates/shared/*.html", "templates/handoff-status.html"}, files...)
	return template.Must(template.New("layout.html").Funcs(template.FuncMap{
		"path":         a.path,
		"companyMark":  companyMark,
		"companyMotif": companyMotif,
		"hasHost":      a.hasHost,
	}).ParseFS(templateFiles, files...))
}

// Derive a decorative mark locally so sorting, filtering and recruiter changes
// never alter an employer's appearance or require a network lookup.
func companyMotif(company string) string {
	name, _, _ := strings.Cut(company, " via ")
	h := fnv.New32a()
	_, _ = h.Write([]byte(strings.ToLower(strings.TrimSpace(name))))
	motifs := [...]string{"ink", "sand", "iris", "peak", "leaf", "sand", "sky", "arc"}
	return motifs[h.Sum32()%uint32(len(motifs))]
}

const maxInitials = 2

// companyMark gives an employer the same monogram across views, without a logo lookup.
func companyMark(company string) string {
	name, _, _ := strings.Cut(company, " via ")
	var letters [maxInitials]rune
	count := 0
	gotWord := false
	for _, r := range name {
		if unicode.IsSpace(r) {
			gotWord = false
			continue
		}
		if !gotWord && (unicode.IsLetter(r) || unicode.IsNumber(r)) {
			letters[count] = unicode.ToUpper(r)
			count++
			gotWord = true
			if count == maxInitials {
				break
			}
		}
	}
	if count == 0 {
		return "·"
	}
	return string(letters[:count])
}

// page is what the layout draws. Data is the screen's own, for its "content".
type page struct {
	Screen     screen
	Work, More []screen
	Search     screen
	Profile    screen
	Theme      *choiceControl // the theme buttons under More; nil leaves them out
	InMore     bool           // Screen is under More
	DueToday   int            // beside Today in the masthead; 0 shows nothing
	Handoff    handoffStatus
	Undo       *undoAction // under More; nil keeps its place hidden
	Workspace  string
	PostToken  string
	Updates    *updateView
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
	// RootClass is the theme, text size and density the root element carries, from
	// config.toml: "dark" or "light", "large" for 120%, "dense" for compact rows. Empty
	// draws the defaults. The server sets it, so no page flashes the wrong theme.
	RootClass string
	Data      any
	// OOB marks a list screen's parts for the out-of-band swap a POST answers with.
	OOB bool

	hrefs map[string]string // where each screen's masthead link goes, by its path
}

// Href is where the masthead's link for a screen goes.
func (p page) Href(s screen) string { return p.hrefs[s.Path] }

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
		Screen: s, Work: workScreens, Search: searchScreen, Profile: profileScreen, Theme: a.themeChoice(), More: moreScreens, InMore: slices.Contains(moreScreens, s),
		Undo: undo, Handoff: handoff, Workspace: a.workspace.Root(), PostToken: a.postToken, Data: data,
		Version:   w.Header().Get(versionHeader),
		RootClass: a.rootClass(),
		Updates:   a.updateView(), FirstBackup: a.firstBackupNotice(), PrivacyNotes: a.workspace.NewPrivacyNotes(),
		DatabaseReplaced: a.workspace.DatabaseReplaced(), OldRecords: a.oldRecordsNotice(),
		DueToday: a.cachedDueToday(), hrefs: a.mastheadLinks(s),
	})
}

// mastheadLinks is where each masthead link goes from the current screen. A list comes
// back as it was left, and Today starts fresh. The open list's own link is empty, which a
// browser reads as the address it is on, filters changed since the page loaded and all.
// Search all is told where the Owner was.
func (a *app) mastheadLinks(current screen) map[string]string {
	links := map[string]string{}
	for _, s := range workScreens {
		links[s.Path] = a.href(s)
		if s == current && s != todayScreen {
			links[s.Path] = ""
		}
	}
	links[todayScreen.Path] = a.path(todayScreen.Path)
	switch current {
	case searchScreen:
		links[searchScreen.Path] = ""
	case todayScreen:
		links[searchScreen.Path] = a.path(searchScreen.Path) // back to Today is its default
	default:
		links[searchScreen.Path] = a.address(searchScreen, listState{from: strings.TrimPrefix(current.Path, "/")})
	}
	return links
}

// maxPooledBuffer caps pooled HTML render buffers so one unusually large page does not
// stay pinned in memory.
const maxPooledBuffer = 512 << 10

var htmlBufPool = sync.Pool{
	New: func() any { return new(bytes.Buffer) },
}

// keepForm refuses a form without drawing it again, so that the page leaves every field as it
// was typed and says message beside it (sayFailure in shell.js).
func keepForm(w http.ResponseWriter, message string) {
	http.Error(w, message, http.StatusConflict)
}

// tooMuchText answers a form that is too large to read, or cannot be. Its fields would all read
// as empty, so it must not be drawn again.
func tooMuchText(w http.ResponseWriter, r *http.Request) bool {
	if r.ParseForm() == nil {
		return false
	}
	http.Error(w, "That is too much text to save at once.", http.StatusRequestEntityTooLarge)
	return true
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
