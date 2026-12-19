package web

import (
	"html/template"
	"net/http"
	"slices"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

const (
	trackRolePath     = "/settings/track/role"
	roleIDField       = "role_id"
	roleCategoryField = "category"
	rolePriorityField = "priority"
	roleTitlesField   = "titles"
	roleTermsField    = "terms"
	roleEvidenceField = "evidence"
	roleGapsField     = "gaps"
)

func (a *app) trackRoleHandler(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name, id := r.URL.Query().Get(fieldName), r.URL.Query().Get(roleIDField)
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
	form := settingsForm{Title: "Add role to " + role.Track, Action: a.path(trackRolePath),
		Actions: dialogActions{Commit: "Save role"}, Conflict: problem,
		Hidden: []hiddenField{{Name: fieldName, Value: role.Track}}}
	if role.Revision == "" {
		form.Fields = append(form.Fields, field{ID: roleIDField, Name: roleIDField, Label: "Role ID", Required: true,
			Value: role.ID, Hint: "A unique identifier, such as data-engineer"})
	} else {
		form.Title = "Edit role in " + role.Track
		form.Hidden = append(form.Hidden, hiddenField{Name: roleIDField, Value: role.ID},
			hiddenField{Name: hiddenRevision, Value: string(role.Revision)})
	}
	form.Fields = append(form.Fields,
		field{ID: roleCategoryField, Name: roleCategoryField, Label: "Category", Value: role.Category, Required: true},
		field{ID: roleTitlesField, Name: roleTitlesField, Label: "Title and aliases", Value: strings.Join(role.Titles, "\n"), Kind: kindTextarea, Required: true,
			Hint: "One per line, with the primary title first"},
		field{ID: roleTermsField, Name: roleTermsField, Label: "Search terms", Value: strings.Join(role.SearchTerms, "\n"), Kind: kindTextarea, Required: true,
			Hint: "One per line. The Sweep matches these phrases in job titles."},
		field{ID: roleEvidenceField, Name: roleEvidenceField, Label: "Evidence", Value: role.Evidence, Required: true},
		field{ID: roleGapsField, Name: roleGapsField, Label: "Gaps", Value: role.Gaps, Required: true},
	)
	form.Selects = []selectBox{{ID: rolePriorityField, Name: rolePriorityField, Label: "Priority", Selected: role.Priority,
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
		role := store.TargetRole{ID: r.FormValue(roleIDField), Track: r.FormValue(fieldName),
			Category: r.FormValue(roleCategoryField), Priority: r.FormValue(rolePriorityField),
			Titles: lines(roleTitlesField), SearchTerms: lines(roleTermsField),
			Evidence: r.FormValue(roleEvidenceField), Gaps: r.FormValue(roleGapsField), Revision: store.Revision(r.FormValue(hiddenRevision))}
		if err := a.workspace.SaveTargetRole(role); err != nil {
			draw(w, t, "settings-form", a.trackRoleForm(role, err.Error()))
			return
		}
		a.answerSettings(w, t, groupTracking, feedback{Message: "Saved role " + strings.TrimSpace(role.ID)})
	}
}
