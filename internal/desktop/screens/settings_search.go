package screens

import (
	"cmp"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// Search (Places and the Remote rule) and Rules (each Search rule and the visa limits).
// Blockers are shown read-only, as design/COVERAGE.md says: the list is edited in
// workspace.json by hand.

// searchRule is one Rules row: its workspace.json key, its label, the unit it counts, and
// the effective value while unset. Visa marks a key of workspace.json's visa rather than
// search_rules.
type searchRule struct {
	Key, Label, Unit string
	Visa             bool
	Default          int
}

// searchRules are the Rules rows in the design's order: the Search rules, then the visa
// limits.
var searchRules = []searchRule{
	{Key: store.RuleMaxPostingAge, Label: "Max posting age", Unit: "days"},
	{Key: store.RuleExpiryWarning, Label: "Expiry warning", Unit: "days", Default: store.DefaultExpiryWarningDays},
	{Key: store.RuleMaxApplicants, Label: "Applicant caps"},
	{Key: store.RuleAmbiguousLabels, Label: "Ambiguous age labels"},
	{Key: store.RuleMaxContract, Label: "Max contract length", Unit: "months"},
	{Key: store.VisaNeedsSponsorship, Label: "Needs sponsorship", Visa: true},
	{Key: store.VisaMaxContract, Label: "Contract cap (visa)", Unit: "months", Visa: true},
}

// searchRows are the Search group's rows: Places, the Remote rule, then the read-only
// Blockers count.
func (a *app) searchRows(ws store.WorkspaceSettings) []settingRow {
	places := strings.Join(ws.Places, ", ")
	if places == "" {
		places = "every location"
	}
	return []settingRow{
		{Label: "Places", Value: places, Origin: originOf(ws.Set["search_area"]),
			Actions: []rowAction{a.editAction(a.path("/settings/search/places"))}},
		{Label: labelPreferredPlace, Value: cmp.Or(ws.PreferredPlace, noPreferredPlace), Origin: originOf(ws.PreferredPlace != ""),
			Actions: []rowAction{a.editAction(a.path("/settings/search/preferred"))}},
		{Label: labelRemoteRoles, Value: store.RemoteLabel(ws.Remote), Origin: originOf(ws.Set["search_area"]),
			Actions: []rowAction{a.editAction(a.path("/settings/search/remote"))}},
		{Label: "Blockers", Value: strconv.Itoa(ws.Blockers), Origin: originOf(ws.Blockers > 0), ReadOnly: true,
			Reason: "read-only · signals that rule a role out"},
	}
}

// globalPreferenceRows shows effective values from the same snapshot as the edit forms.
// Places and Remote roles already have their own rows.
func (a *app) globalPreferenceRows(prefs store.SearchPreferences) []settingRow {
	effective := prefs.Effective
	interest := "any Interest"
	if minimum := effective.Thresholds.MinimumInterest; minimum != "" {
		interest = "minimum Interest " + minimum.String()
	}
	criteria := []string{}
	for _, rule := range []struct{ Value, Label string }{
		{effective.Search.Required, "Required"}, {effective.Search.Prefer, "Prefer"},
		{effective.Search.Avoid, "Avoid"}, {effective.Search.DealBreaker, "Deal-breaker"},
	} {
		if rule.Value != "" {
			criteria = append(criteria, rule.Label)
		}
	}
	values := map[string]string{
		store.PreferenceThresholds:  "Minimum Fit " + effective.Thresholds.MinimumFit.String() + " · " + interest,
		store.PreferenceSalary:      cmp.Or(*effective.Salary, "No salary constraint"),
		store.PreferenceArrangement: cmp.Or(strings.Join(*effective.Arrangement, ", "), "Any arrangement"),
		store.PreferenceSources:     cmp.Or(strings.Join(*effective.Sources, ", "), "No Sources selected"),
		store.PreferenceSearch:      cmp.Or(strings.Join(criteria, ", "), "No criteria set"),
	}
	var rows []settingRow
	for _, category := range searchPreferenceCategories {
		if category.Key != store.PreferenceLocation {
			rows = append(rows, settingRow{Label: category.Label, Value: values[category.Key], Origin: "Workspace default",
				Actions: []rowAction{a.searchPreferenceAction("", category.Key, "Edit")}})
		}
	}
	return rows
}

// ruleRows are the Rules group's rows: each Search rule, then the visa limits.
func (a *app) ruleRows(ws store.WorkspaceSettings) []settingRow {
	rows := make([]settingRow, len(searchRules))
	for i, rl := range searchRules {
		value, origin := ruleDisplay(ws, rl)
		rows[i] = settingRow{Label: rl.Label, Value: value, Unit: unitUnless(origin, rl.Unit), Origin: origin,
			Actions: []rowAction{a.editAction(a.path("/settings/rule") + "?key=" + url.QueryEscape(rl.Key))}}
	}
	return rows
}

// ruleDisplay is a rule as its row reads: the effective value and where it comes from.
func ruleDisplay(ws store.WorkspaceSettings, rl searchRule) (value, origin string) {
	set := ws.Rules.Set
	if rl.Visa {
		// Visa has its own namespace: its contract limit shares a key with the Search rule.
		set = ws.Visa.Set
	}
	if !set[rl.Key] {
		if rl.Default > 0 {
			return strconv.Itoa(rl.Default), originOf(false)
		}
		return notSet, ""
	}
	origin = originOf(true)
	switch {
	case rl.Visa && rl.Key == store.VisaNeedsSponsorship:
		return yesNo(ws.Visa.NeedsSponsorship), origin
	case rl.Visa:
		return strconv.Itoa(ws.Visa.MaxContractMonths), origin
	}
	switch rl.Key {
	case store.RuleMaxApplicants:
		return store.FormatApplicantCaps(ws.Rules.MaxApplicants), origin
	case store.RuleAmbiguousLabels:
		return store.FormatAgeLabels(ws.Rules.AmbiguousAgeLabels), origin
	case store.RuleMaxPostingAge:
		return strconv.Itoa(ws.Rules.MaxPostingAgeDays), origin
	case store.RuleExpiryWarning:
		return strconv.Itoa(ws.Rules.ExpiryWarningDays), origin
	case store.RuleMaxContract:
		return strconv.Itoa(ws.Rules.MaxContractMonths), origin
	}
	return notSet, ""
}

// unitUnless drops the unit while a value reads notSet.
func unitUnless(origin, unit string) string {
	if origin == "" {
		return ""
	}
	return unit
}

// findRule is the Rules row a key names.
func findRule(key string) (searchRule, bool) {
	for _, rl := range searchRules {
		if rl.Key == key {
			return rl, true
		}
	}
	return searchRule{}, false
}

// placesForm is the Places dialog, opening with value and carrying the revision it read.
func (a *app) placesForm(value string, rev store.Revision, errMsg, conflict string) settingsForm {
	f := field{ID: "places", Name: "places", Label: "Places", Value: value, Placeholder: "Australia, APAC",
		Hint: "comma-separated · empty keeps every location", Error: errMsg}
	return settingsForm{
		Title: "Edit Search area", Action: a.path("/settings/search/places"),
		Fields:   []field{f},
		Hidden:   []hiddenField{{Name: hiddenRevision, Value: string(rev)}},
		Actions:  dialogActions{Commit: "Save Search area"},
		Conflict: conflict,
	}
}

// remoteForm is the Remote rule dialog.
func (a *app) remoteForm(remote string, rev store.Revision, errMsg, conflict string) settingsForm {
	options := make([]choice, 0, len(store.RemoteLabels))
	for _, value := range []string{store.RemoteInPlaces, store.RemoteAnywhere, store.RemoteNo} {
		options = append(options, choice{Value: value, Label: store.RemoteLabels[value]})
	}
	if remote != store.RemoteAnywhere && remote != store.RemoteNo {
		remote = store.RemoteInPlaces
	}
	box := selectBox{ID: remoteField, Name: remoteField, Label: labelRemoteRoles, Options: options, Selected: remote, Error: errMsg}
	return settingsForm{
		Title: "Edit Remote roles", Action: a.path("/settings/search/remote"),
		Selects:  []selectBox{box},
		Hidden:   []hiddenField{{Name: hiddenRevision, Value: string(rev)}},
		Actions:  dialogActions{Commit: "Save Remote roles"},
		Conflict: conflict,
	}
}

// The preferred place's row label, form field and empty choice.
const (
	labelPreferredPlace = "Preferred place"
	preferredField      = "preferred_place"
	noPreferredPlace    = "None"
)

// preferredForm is the Preferred place dialog: one of the Places, or none.
func (a *app) preferredForm(places []string, selected string, rev store.Revision, errMsg, conflict string) settingsForm {
	options := []choice{{Value: "", Label: noPreferredPlace}}
	for _, place := range places {
		options = append(options, choice{Value: place, Label: place})
	}
	box := selectBox{ID: preferredField, Name: preferredField, Label: labelPreferredPlace, Options: options, Selected: selected,
		Hint: "only changes the order of roles · matches the place name as the ad writes it", Error: errMsg}
	return settingsForm{
		Title: "Edit Preferred place", Action: a.path("/settings/search/preferred"),
		Selects:  []selectBox{box},
		Hidden:   []hiddenField{{Name: hiddenRevision, Value: string(rev)}},
		Actions:  dialogActions{Commit: "Save Preferred place"},
		Conflict: conflict,
	}
}

// preferredHandler serves GET /settings/search/preferred.
func (a *app) preferredHandler(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ws, rev, err := a.workspace.SettingsRevision()
		if err != nil || ws.Err != nil {
			a.formError(w, t, err, ws.Err)
			return
		}
		draw(w, t, "settings-form", a.preferredForm(ws.Places, ws.PreferredPlace, rev, "", ""))
	}
}

// savePreferred is POST /settings/search/preferred. None clears it.
func (a *app) savePreferred(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ws, err := a.workspace.Settings()
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		rev, err := a.settingsRevision(r)
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		place := r.FormValue(preferredField)
		if err := a.workspace.Expect(rev).SetPreferredPlace(place); err != nil {
			conflict := a.conflictNow(err, labelPreferredPlace, func(now store.WorkspaceSettings) string {
				return cmp.Or(now.PreferredPlace, noPreferredPlace)
			})
			draw(w, t, "settings-form", a.preferredForm(ws.Places, place, rev, err.Error(), conflict))
			return
		}
		msg := "Saved Preferred place: " + place
		if place == "" {
			msg = "Cleared Preferred place"
		}
		a.answerSettings(w, t, groupSearch, feedback{Message: msg,
			Undo: a.undoLog.record("Preferred place back to "+cmp.Or(ws.PreferredPlace, noPreferredPlace), a.undoSearchArea(ws))})
	}
}

// ruleForm is one Rules row's dialog. Needs sponsorship chooses Yes or No; every other
// row takes text, and empty clears it.
func (a *app) ruleForm(rl searchRule, value string, rev store.Revision, errMsg, conflict string) settingsForm {
	form := settingsForm{
		Title: "Edit " + rl.Label, Action: a.path("/settings/rule"),
		Hidden:   []hiddenField{{Name: "key", Value: rl.Key}, {Name: hiddenRevision, Value: string(rev)}},
		Actions:  dialogActions{Commit: "Save " + rl.Label},
		Conflict: conflict,
	}
	if rl.Key == store.VisaNeedsSponsorship {
		// The effective value while unset is No, as the row reads it.
		selected := "false"
		if value == "true" {
			selected = "true"
		}
		form.Selects = []selectBox{{ID: fieldValue, Name: fieldValue, Label: rl.Label,
			Options: []choice{{Value: "true", Label: "Yes"}, {Value: "false", Label: "No"}}, Selected: selected, Error: errMsg}}
		return form
	}
	form.Fields = []field{{ID: fieldValue, Name: fieldValue, Label: rl.Label, Value: value, Placeholder: rl.Unit,
		Hint: "empty clears it", Error: errMsg}}
	return form
}

// placesHandler serves GET /settings/search/places.
func (a *app) placesHandler(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ws, rev, err := a.workspace.SettingsRevision()
		if err != nil || ws.Err != nil {
			a.formError(w, t, err, ws.Err)
			return
		}
		draw(w, t, "settings-form", a.placesForm(strings.Join(ws.Places, ", "), rev, "", ""))
	}
}

// savePlaces is POST /settings/search/places. Empty places clears the Search area; the
// Remote rule it does not change is carried over.
func (a *app) savePlaces(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ws, err := a.workspace.Settings()
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		rev, err := a.settingsRevision(r)
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		typed := r.FormValue("places")
		places := store.SplitPlaces(typed)
		remote := remoteOrDefault(ws.Remote)
		if err := a.workspace.Expect(rev).SetSearchArea(places, remote); err != nil {
			conflict := a.conflictNow(err, "Places", func(now store.WorkspaceSettings) string { return listOrNone(now.Places) })
			draw(w, t, "settings-form", a.placesForm(typed, rev, err.Error(), conflict))
			return
		}
		msg := "Saved Search area"
		if len(places) == 0 {
			msg = "Cleared Search area: every location is kept"
		}
		a.answerSettings(w, t, groupSearch, feedback{Message: msg,
			Undo: a.undoLog.record("Search area as it was", a.undoSearchArea(ws))})
	}
}

// remoteHandler serves GET /settings/search/remote.
func (a *app) remoteHandler(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ws, rev, err := a.workspace.SettingsRevision()
		if err != nil || ws.Err != nil {
			a.formError(w, t, err, ws.Err)
			return
		}
		draw(w, t, "settings-form", a.remoteForm(ws.Remote, rev, "", ""))
	}
}

// saveRemote is POST /settings/search/remote. The Places it does not change are carried
// over.
func (a *app) saveRemote(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ws, err := a.workspace.Settings()
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		rev, err := a.settingsRevision(r)
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		remote := r.FormValue(remoteField)
		if err := a.workspace.Expect(rev).SetSearchArea(ws.Places, remote); err != nil {
			conflict := a.conflictNow(err, labelRemoteRoles, func(now store.WorkspaceSettings) string { return store.RemoteLabel(now.Remote) })
			draw(w, t, "settings-form", a.remoteForm(remote, rev, err.Error(), conflict))
			return
		}
		a.answerSettings(w, t, groupSearch, feedback{Message: "Saved Remote roles: " + store.RemoteLabel(remote),
			Undo: a.undoLog.record("Remote roles as they were", a.undoSearchArea(ws))})
	}
}

// ruleHandler serves GET /settings/rule?key=….
func (a *app) ruleHandler(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rl, ok := findRule(r.URL.Query().Get("key"))
		if !ok {
			http.Error(w, "There is no such Search rule.", http.StatusNotFound)
			return
		}
		ws, rev, err := a.workspace.SettingsRevision()
		if err != nil || ws.Err != nil {
			a.formError(w, t, err, ws.Err)
			return
		}
		draw(w, t, "settings-form", a.ruleForm(rl, ruleText(ws, rl), rev, "", ""))
	}
}

// saveRule is POST /settings/rule: one Search rule or visa key, from its typed text. Empty
// text clears it; a refused value writes nothing.
func (a *app) saveRule(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rl, ok := findRule(r.FormValue("key"))
		if !ok {
			draw(w, t, "feedback", feedback{Message: "There is no such Search rule."})
			return
		}
		ws, err := a.workspace.Settings()
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		rev, err := a.settingsRevision(r)
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		value := r.FormValue(fieldValue)
		was := ruleText(ws, rl)
		expected := a.workspace.Expect(rev)
		if err := writeRule(expected, rl, value); err != nil {
			conflict := a.conflictNow(err, rl.Label, func(now store.WorkspaceSettings) string { return displayOrNotSet(rl, ruleText(now, rl)) })
			draw(w, t, "settings-form", a.ruleForm(rl, value, rev, err.Error(), conflict))
			return
		}
		a.answerSettings(w, t, groupRules, feedback{Message: ruleSaved(rl, value),
			Undo: a.undoLog.record(rl.Label+" back to "+displayOrNotSet(rl, was), a.undoSettings(func(s *store.Store) error { return writeRule(s, rl, was) }))})
	}
}

// writeRule applies one Rules write through the store, so the value is validated by the
// core rules.
func writeRule(s *store.Store, rl searchRule, value string) error {
	if rl.Visa {
		return s.SetVisa(rl.Key, value)
	}
	return s.SetSearchRule(rl.Key, value)
}

// undoSearchArea puts the Search area back as it was.
func (a *app) undoSearchArea(was store.WorkspaceSettings) func() error {
	return a.undoSettings(func(s *store.Store) error {
		return s.RestoreSearchArea(was.Places, remoteOrDefault(was.Remote), was.PreferredPlace)
	})
}

// ruleSaved is a Rules save's message, naming the value as typed.
func ruleSaved(rl searchRule, value string) string {
	if strings.TrimSpace(value) == "" {
		return "Cleared " + rl.Label
	}
	shown := value
	if rl.Key == store.VisaNeedsSponsorship {
		shown = yesNo(value == "true")
	}
	msg := "Saved " + rl.Label + ": " + shown
	if rl.Unit != "" {
		msg += " " + rl.Unit
	}
	return msg
}

// displayOrNotSet is a rule's typed text for an undo's name, or notSet when it was
// empty.
func displayOrNotSet(rl searchRule, value string) string {
	if strings.TrimSpace(value) == "" {
		return notSet
	}
	if rl.Key == store.VisaNeedsSponsorship {
		return yesNo(value == "true")
	}
	if rl.Unit != "" {
		return value + " " + rl.Unit
	}
	return value
}

// ruleText is a Rules row as its form opens: the typed value, empty while unset.
func ruleText(ws store.WorkspaceSettings, rl searchRule) string {
	if rl.Visa {
		return store.VisaText(ws.Visa, rl.Key)
	}
	return store.RuleText(ws.Rules, rl.Key)
}

// remoteOrDefault is a written Remote rule, or the default when the key is unset.
func remoteOrDefault(remote string) string {
	switch remote {
	case store.RemoteInPlaces, store.RemoteAnywhere, store.RemoteNo:
		return remote
	}
	return store.RemoteInPlaces
}

// formError answers a form request for a workspace.json that cannot be read or parsed,
// naming the file and line and never its contents.
func (a *app) formError(w http.ResponseWriter, t *template.Template, ioErr, parseErr error) {
	problem := parseErr
	if ioErr != nil {
		problem = ioErr
	}
	message := "rolecall could not read workspace.json."
	if problem != nil {
		message = problem.Error()
	}
	draw(w, t, "feedback", feedback{Message: message})
}
