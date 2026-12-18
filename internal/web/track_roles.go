package web

import (
	"html/template"
	"net/http"
	"slices"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func (a *app) trackRoleHandler(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name, id := r.URL.Query().Get(fieldName), r.URL.Query().Get("role_id")
		tracks, err := a.workspace.Tracks()
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		if !a.workspace.ManagesTrackDiscovery() || !slices.Contains(tracks, name) {
			http.NotFound(w, r)
			return
		}
		role := store.TargetRole{Track: name, Priority: "primary"}
		if id != "" {
			roles, err := a.workspace.TargetRoles()
			if err != nil {
				a.formError(w, t, err, nil)
				return
			}
			i := slices.IndexFunc(roles, func(role store.TargetRole) bool { return role.Track == name && role.ID == id })
			if i == -1 {
				http.NotFound(w, r)
				return
			}
			role = roles[i]
		}
		draw(w, t, "settings-form", a.trackRoleForm(role, ""))
	}
}

func (a *app) trackRoleForm(role store.TargetRole, problem string) settingsForm {
	form := settingsForm{Title: "Add role to " + role.Track, Action: a.path("/settings/track/role"),
		Actions: dialogActions{Commit: "Save role"}, Conflict: problem,
		Hidden: []hiddenField{{Name: fieldName, Value: role.Track}}}
	if role.Revision == "" {
		form.Fields = append(form.Fields, field{ID: "role_id", Name: "role_id", Label: "Role ID", Required: true,
			Value: role.ID, Hint: "A unique identifier, such as data-engineer"})
	} else {
		form.Title = "Edit role in " + role.Track
		form.Hidden = append(form.Hidden, hiddenField{Name: "role_id", Value: role.ID},
			hiddenField{Name: "revision", Value: string(role.Revision)})
	}
	form.Fields = append(form.Fields,
		field{ID: "category", Name: "category", Label: "Category", Value: role.Category, Required: true},
		field{ID: "titles", Name: "titles", Label: "Title and aliases", Value: strings.Join(role.Titles, "\n"), Kind: "textarea", Required: true,
			Hint: "One per line, with the primary title first"},
		field{ID: "terms", Name: "terms", Label: "Search terms", Value: strings.Join(role.SearchTerms, "\n"), Kind: "textarea", Required: true,
			Hint: "One per line. The Sweep matches these phrases in job titles."},
		field{ID: "evidence", Name: "evidence", Label: "Evidence", Value: role.Evidence, Required: true},
		field{ID: "gaps", Name: "gaps", Label: "Gaps", Value: role.Gaps, Required: true},
	)
	form.Selects = []selectBox{{ID: "priority", Name: "priority", Label: "Priority", Selected: role.Priority,
		Options: []choice{{Value: "primary", Label: "Primary"}, {Value: "secondary", Label: "Secondary"}, {Value: "stretch", Label: "Stretch"}}}}
	return form
}

func (a *app) saveTrackRole(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		lines := func(name string) []string {
			return slices.DeleteFunc(strings.Split(r.FormValue(name), "\n"), func(line string) bool {
				return strings.TrimSpace(line) == ""
			})
		}
		role := store.TargetRole{ID: r.FormValue("role_id"), Track: r.FormValue(fieldName),
			Category: r.FormValue("category"), Priority: r.FormValue("priority"),
			Titles: lines("titles"), SearchTerms: lines("terms"),
			Evidence: r.FormValue("evidence"), Gaps: r.FormValue("gaps"), Revision: store.Revision(r.FormValue("revision"))}
		if err := a.workspace.SaveTargetRole(role); err != nil {
			draw(w, t, "settings-form", a.trackRoleForm(role, err.Error()))
			return
		}
		a.answerSettings(w, t, groupTracking, feedback{Message: "Saved role " + strings.TrimSpace(role.ID)})
	}
}
