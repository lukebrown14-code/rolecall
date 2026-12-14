package web

import (
	"bytes"
	"embed"
	"html/template"
	"net/http"
	"slices"
)

//go:embed templates
var templateFiles embed.FS

const (
	htmlType   = "text/html; charset=utf-8"
	cannotDraw = "rolecall could not draw this page."
)

// parse reads the layout and the shared parts together with a screen's own files, which
// define "content", or a frame such as templates/split.html and what it asks for. All of
// them have path, which builds addresses (routes.go). With no files it is the shell alone,
// with its placeholder content. Call it once, when the route is registered: templates are
// embedded, so one that fails to parse is a bug.
func (a *app) parse(files ...string) *template.Template {
	files = append([]string{"templates/layout.html", "templates/parts.html"}, files...)
	return template.Must(template.New("layout.html").Funcs(template.FuncMap{"path": a.path}).ParseFS(templateFiles, files...))
}

// page is what the layout draws. Data is the screen's own, for its "content".
type page struct {
	Screen     screen
	Work, More []screen
	Search     screen
	InMore     bool        // Screen is under More
	DueToday   int         // beside Today in the masthead; 0 shows nothing
	Undo       *undoAction // under More; nil keeps its place hidden
	Workspace  string
	PostToken  string
	Data       any
}

// render writes one full page.
func (a *app) render(w http.ResponseWriter, t *template.Template, s screen, data any) {
	// The last undoable change, shared across tabs; nil keeps the slot hidden.
	var undo *undoAction
	if a.undoLog != nil {
		undo = a.undoLog.current()
	}
	draw(w, t, "layout.html", page{
		Screen: s, Work: workScreens, Search: searchScreen, More: moreScreens, InMore: slices.Contains(moreScreens, s),
		Undo: undo, Workspace: a.workspace.Root(), PostToken: a.postToken, Data: data,
	})
}

// draw writes one template of t: a whole page, or a fragment htmx swaps in, such as a
// dialog's form or "feedback". It draws into memory first, so a template that fails gives
// an error rather than half of one.
func draw(w http.ResponseWriter, t *template.Template, name string, data any) {
	var body bytes.Buffer
	if err := t.ExecuteTemplate(&body, name, data); err != nil {
		http.Error(w, cannotDraw, http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", htmlType)
	_, _ = body.WriteTo(w) // an error here means the browser has gone
}

// placeholder is a screen that is not built yet.
func (a *app) placeholder(s screen) http.HandlerFunc {
	layout := a.parse()
	return func(w http.ResponseWriter, _ *http.Request) { a.render(w, layout, s, nil) }
}
