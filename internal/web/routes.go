package web

import (
	"embed"
	"net/http"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

//go:embed static
var staticFiles embed.FS

// app is what every page needs.
type app struct {
	workspace *store.Store
	postToken string
	hub       *hub
	keepAlive time.Duration
}

// screen is one entry in the nav.
type screen struct{ Name, Path string }

// The screens, named as in GLOSSARY.md.
var (
	leadsScreen    = screen{"Leads", "/leads"}
	draftsScreen   = screen{"Drafts", "/drafts"}
	pipelineScreen = screen{"Pipeline", "/pipeline"}
	statsScreen    = screen{"Stats", "/stats"}
	profileScreen  = screen{"Profile", "/profile"}
	settingsScreen = screen{"Settings", "/settings"}

	nav = []screen{leadsScreen, draftsScreen, pipelineScreen, statsScreen, profileScreen, settingsScreen}
)

// routes lists every address the Desktop app answers. Each screen's task swaps its own
// placeholder line for the real handler and adds its other routes below. Start every
// pattern with "GET " or "POST ": a GET never changes anything, and a POST has already
// passed the checks in security.go, so it must be sent by htmx from a rolecall page.
func (a *app) routes() http.Handler {
	mux := http.NewServeMux()
	mux.Handle("GET /static/", http.FileServerFS(staticFiles))
	mux.Handle("GET /{$}", http.RedirectHandler(leadsScreen.Path, http.StatusSeeOther))
	mux.HandleFunc("GET /events", a.events)
	mux.HandleFunc("POST /rescan", a.rescan)

	mux.HandleFunc("GET /leads", a.placeholder(leadsScreen))
	mux.HandleFunc("GET /drafts", a.placeholder(draftsScreen))
	mux.HandleFunc("GET /pipeline", a.placeholder(pipelineScreen))
	mux.HandleFunc("GET /stats", a.placeholder(statsScreen))
	mux.HandleFunc("GET /profile", a.placeholder(profileScreen))
	mux.HandleFunc("GET /settings", a.placeholder(settingsScreen))
	return mux
}
