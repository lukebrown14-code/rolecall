package web

import (
	"bytes"
	"embed"
	"html/template"
	"net/http"
)

//go:embed templates
var templateFiles embed.FS

// layoutPage is the frame alone, with its placeholder content. A screen parses the
// layout together with its own file, which defines "content".
var layoutPage = template.Must(template.ParseFS(templateFiles, "templates/layout.html"))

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
		http.Error(w, "rolecall could not draw this page.", http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	_, _ = body.WriteTo(w) // an error here means the browser has gone
}

// placeholder is a screen that is not built yet.
func (a *app) placeholder(s screen) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) { a.render(w, layoutPage, s, nil) }
}
