package web

import (
	"database/sql"
	"errors"
	"html/template"
	"net/http"
	"strconv"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

const trackPositioningPath = "/settings/track/positioning"

func (a *app) trackPositioningHandler(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Query().Get(fieldName)
		p, err := a.workspace.TrackPositioning(name)
		if errors.Is(err, sql.ErrNoRows) || !a.workspace.ManagesTrackDiscovery() {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		draw(w, t, "settings-form", a.positioningForm(name, p, ""))
	}
}

func (a *app) positioningForm(name string, p store.TrackPositioning, problem string) settingsForm {
	return settingsForm{Title: "Edit positioning for " + name, Action: a.path(trackPositioningPath),
		Actions: dialogActions{Commit: "Save positioning"}, Conflict: problem,
		Hidden: []hiddenField{{Name: fieldName, Value: name}, {Name: hiddenRevision, Value: strconv.FormatInt(p.Revision, 10)}},
		Fields: []field{
			{ID: "emphasis", Name: "emphasis", Label: "Emphasis", Kind: kindTextarea, Value: p.Emphasis},
			{ID: "tone", Name: "tone", Label: "Tone", Kind: kindTextarea, Value: p.Tone},
			{ID: "restrictions", Name: "restrictions", Label: "Restrictions", Kind: kindTextarea, Value: p.Restrictions},
		},
	}
}

func (a *app) saveTrackPositioning(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.FormValue(fieldName)
		revision, err := strconv.ParseInt(r.FormValue(hiddenRevision), 10, 64)
		if err != nil {
			http.Error(w, "Invalid positioning revision", http.StatusBadRequest)
			return
		}
		p := store.TrackPositioning{Emphasis: r.FormValue("emphasis"), Tone: r.FormValue("tone"), Restrictions: r.FormValue("restrictions"), Revision: revision}
		if err := a.workspace.SaveTrackPositioning(name, p); err != nil {
			draw(w, t, "settings-form", a.positioningForm(name, p, err.Error()))
			return
		}
		a.answerSettings(w, t, groupTracking, feedback{Message: "Saved positioning for " + name})
	}
}
