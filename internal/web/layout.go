package web

import (
	"bytes"
	"embed"
	"html/template"
	"net/http"
)

//go:embed templates
var templateFiles embed.FS

const (
	htmlType   = "text/html; charset=utf-8"
	cannotDraw = "rolecall could not draw this page."
)

// parse reads the layout together with a screen's own files, which define "content" and
// the screen's fragments. All of them have path, which builds addresses (routes.go). With
// no files it is the frame alone, with its placeholder content. Call it once, when the
// route is registered: templates are embedded, so one that fails to parse is a bug.
func (a *app) parse(files ...string) *template.Template {
	files = append([]string{"templates/layout.html"}, files...)
	return template.Must(template.New("layout.html").Funcs(template.FuncMap{"path": a.path}).ParseFS(templateFiles, files...))
}

// page is what the layout draws. Data is the screen's own, for its "content".
type page struct {
	Screen    screen
	Nav       []screen
	Workspace string
	PostToken string
	Data      any
}

// render writes one full page. It draws into memory first, so a template that fails
// gives an error rather than half a page.
func (a *app) render(w http.ResponseWriter, t *template.Template, s screen, data any) {
	var body bytes.Buffer
	err := t.ExecuteTemplate(&body, "layout.html", page{
		Screen: s, Nav: nav, Workspace: a.workspace.Root(), PostToken: a.postToken, Data: data,
	})
	if err != nil {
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
