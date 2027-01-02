package screens

import (
	"database/sql"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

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

const saveSkippedPath = "/settings/track/save-skipped"
const trackOverridePath = "/settings/track/override"

// trackCategories are what a Track can search differently by, as its page lists them.
var trackCategories = []struct{ Key, Label string }{
	{store.PreferenceThresholds, "Lowest Fit and Interest"},
	{store.PreferenceLocation, "Places and remote roles"},
	{store.PreferenceArrangement, labelArrangement},
	{store.PreferenceSalary, labelSalary},
	{store.PreferenceSources, labelBoards},
	{store.PreferenceSearch, "What to look for"},
}

// trackPage is one Track: what it searches differently, the roles it aims for and how it
// presents the Owner.
func (a *app) trackPage(page *settingsPage, read *settingsRead, name, uses string, inUse bool) error {
	prefs, err := a.workspace.SearchPreferences(name)
	if err != nil {
		return err
	}
	roles, err := a.workspace.TargetRoles()
	if err != nil {
		return err
	}
	positioning, err := a.workspace.TrackPositioning(name)
	if err != nil {
		return err
	}
	page.Title, page.Back = name, &link{Label: "Back to Tracks", Href: a.settingsHref(settingsView{Page: pageTracks})}
	page.Intro = sentence(uses) + " It uses your Job search settings unless you change them here."
	for _, category := range trackCategories {
		id := cssID(name) + "-own-" + category.Key
		mode := modeSame
		if prefs.Origins[category.Key] == "override" {
			mode = modeDifferent
		}
		row := setting{ID: id, Label: category.Label, Controls: []control{choices(
			post{ID: id, Action: a.path(trackOverridePath), Hidden: []hiddenField{{Name: paramTrack, Value: name}, {Name: fieldCategory, Value: category.Key}}},
			category.Label, fieldMode, []choice{{Value: modeSame, Label: "Same as Job search"}, {Value: modeDifferent, Label: "Different for " + name}}, mode)}}
		if mode == modeSame {
			row.Controls = append(row.Controls, control{Note: "Now: " + preferenceWords(read.prefs.Effective, category.Key)})
		} else {
			row.Inside = a.preferenceSettings(prefs, category.Key)
			if len(row.Inside) == 1 {
				row.Inside[0].Label = "" // the row above already names it
			}
		}
		page.Settings = append(page.Settings, row)
	}

	roleURL := a.path(trackRolePath) + "?name=" + url.QueryEscape(name)
	add := setting{ID: trackID(name) + "-roles", Heading: "Roles and pitch", Label: "Target roles", Why: "The job titles this Track looks for."}
	for _, role := range roles {
		if role.Track == name && len(role.Titles) > 0 {
			line := setting{ID: trackID(name) + "-role-" + cssID(role.ID), Label: role.Titles[0], Why: strings.Join(role.Titles[1:], ", ")}
			line.Controls = []control{{Actions: []rowAction{{Label: "Edit role", AccessibleName: "Edit role " + role.Titles[0],
				Href: roleURL + "&" + roleIDField + "=" + url.QueryEscape(role.ID), Quiet: true}}}}
			add.Inside = append(add.Inside, line)
		}
	}
	add.Controls = []control{{Actions: []rowAction{{Label: "Add a role", Href: roleURL}}}}
	pitch := setting{ID: trackID(name) + "-pitch", Label: "How to present you", Why: "Emphasis, tone and what to leave out.",
		Controls: []control{{Actions: []rowAction{{Label: "Edit", AccessibleName: "Edit how to present you for " + name, Href: a.path(trackPositioningPath) + "?name=" + url.QueryEscape(name)}}}}}
	if positioning.Emphasis+positioning.Tone+positioning.Restrictions == "" {
		pitch.Why += " Nothing written yet."
		pitch.Controls[0].Actions[0].Label, pitch.Controls[0].Actions[0].AccessibleName = "Write", "Write how to present you for "+name
	}
	own := setting{ID: trackID(name), Label: "This Track", Why: "You can remove a Track once no application uses it.",
		Controls: []control{{Actions: []rowAction{
			{Label: "Rename", AccessibleName: "Rename " + name, Href: a.path(trackRenamePath) + "?" + fieldName + "=" + url.QueryEscape(name), Quiet: true},
			a.trackRemoveAction(name, inUse)}}}}
	page.Settings = append(page.Settings, add, pitch)
	ads, err := a.workspace.SkippedAds(name)
	if err != nil {
		return err
	}
	skipped := setting{ID: trackID(name) + "-skipped", Label: "Skipped ads", Why: "Save an ad as a Lead to keep it even if a Search rule excludes it."}
	for _, ad := range ads {
		row := setting{ID: "skip-" + ad.AdKey, Label: "Job details weren’t kept", Why: ad.Reason}
		if ad.Title != "" && ad.Company != "" {
			row.Label = ad.Title + " · " + ad.Company
			row.Why = ad.Date + " · " + ad.Reason
			row.Controls = []control{{Note: ad.URL, Actions: []rowAction{{Label: "Save as Lead", AccessibleName: "Save as Lead " + row.Label, Post: true, Href: a.path(saveSkippedPath) + "?track=" + url.QueryEscape(name), Field: "ad_key", Value: ad.AdKey}}}}
		}
		skipped.Inside = append(skipped.Inside, row)
	}
	page.Settings = append(page.Settings, skipped, own)
	return nil
}

// saveTrackOverride is POST /settings/track/override: whether a Track shares one category
// with Job search. A category made different starts as a copy, so nothing changes until the
// Owner changes it.
func (a *app) saveTrackOverride(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		track, category, mode := r.FormValue(paramTrack), r.FormValue(fieldCategory), r.FormValue(fieldMode)
		i := slices.IndexFunc(trackCategories, func(c struct{ Key, Label string }) bool { return c.Key == category })
		if i < 0 || track == "" || (mode != modeSame && mode != modeDifferent) {
			draw(w, t, "feedback", feedback{Message: noSuchSetting})
			return
		}
		prefs, err := a.workspace.SearchPreferences(track)
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		label := forTrack(track, trackCategories[i].Label)
		done := saved{ID: cssID(track) + "-own-" + category, Message: label + ": same as Job search", Undo: label + " as it was"}
		if mode == modeSame {
			a.writePreference(w, r, t, prefs, category, done, store.SearchPreferenceValues{}, []string{category})
			return
		}
		done.Message = label + ": different for " + track
		a.writePreference(w, r, t, prefs, category, done, onlyCategory(cloneValues(prefs.Effective), category), nil)
	}
}

func (a *app) trackRoleHandler(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name, id := r.URL.Query().Get(fieldName), r.URL.Query().Get(roleIDField)
		tracks, err := a.workspace.Tracks()
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		if !a.workspace.Imported() || !slices.Contains(tracks, name) {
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
		if tooMuchText(w, r) {
			return
		}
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
			draw(w, t, "settings-form", asTyped(a.trackRoleForm(role, err.Error()), r))
			return
		}
		a.answerSettings(w, r, t, settingsView{Page: pageTracks, Track: role.Track}, feedback{Message: "Saved role " + strings.TrimSpace(role.ID)})
	}
}

const trackPositioningPath = "/settings/track/positioning"

func (a *app) trackPositioningHandler(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Query().Get(fieldName)
		p, err := a.workspace.TrackPositioning(name)
		if errors.Is(err, sql.ErrNoRows) || !a.workspace.Imported() {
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
	return settingsForm{Title: "How to present you for " + name, Action: a.path(trackPositioningPath),
		Actions: dialogActions{Commit: "Save"}, Conflict: problem,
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
		if tooMuchText(w, r) {
			return
		}
		name := r.FormValue(fieldName)
		revision, err := strconv.ParseInt(r.FormValue(hiddenRevision), 10, 64)
		if err != nil {
			http.Error(w, "Invalid positioning revision", http.StatusBadRequest)
			return
		}
		p := store.TrackPositioning{Emphasis: r.FormValue("emphasis"), Tone: r.FormValue("tone"), Restrictions: r.FormValue("restrictions"), Revision: revision}
		if err := a.workspace.SaveTrackPositioning(name, p); err != nil {
			draw(w, t, "settings-form", asTyped(a.positioningForm(name, p, err.Error()), r))
			return
		}
		a.answerSettings(w, r, t, settingsView{Page: pageTracks, Track: name}, feedback{Message: "Saved how to present you for " + name})
	}
}

func (a *app) saveSkippedAd(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.FormValue(paramTrack)
		if err := a.workspace.SaveSkippedAd(name, r.FormValue("ad_key"), time.Now()); err != nil {
			a.formError(w, t, err, nil)
			return
		}
		a.answerSettings(w, r, t, settingsView{Page: pageTracks, Track: name}, feedback{Message: "Saved as Lead"})
	}
}
