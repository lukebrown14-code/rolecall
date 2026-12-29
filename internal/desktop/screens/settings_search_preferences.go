package screens

import (
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

const (
	labelSalary      = "Salary"
	labelLocation    = "Location"
	labelRemoteRoles = "Remote roles"
	remoteField      = "remote"
)

const searchPreferencesPath = "/settings/search-preferences"

var searchPreferenceCategories = []struct{ Key, Label string }{
	{store.PreferenceThresholds, "Discovery thresholds"},
	{store.PreferenceSalary, labelSalary},
	{store.PreferenceLocation, labelLocation},
	{store.PreferenceArrangement, "Work arrangement"},
	{store.PreferenceSources, "Sources used for search"},
	{store.PreferenceSearch, "Search preferences"},
}

func (a *app) searchPreferenceAction(track, category, label string) rowAction {
	query := url.Values{paramTrack: {track}, "category": {category}}
	return rowAction{Label: label, Href: a.path(searchPreferencesPath) + "?" + query.Encode()}
}

func (a *app) searchPreferencesHandler(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		a.drawSearchPreferenceForm(w, t, query.Get(paramTrack), query.Get("category"), "")
	}
}

func (a *app) drawSearchPreferenceForm(w http.ResponseWriter, t *template.Template, track, category, problem string) {
	i := slices.IndexFunc(searchPreferenceCategories, func(item struct{ Key, Label string }) bool {
		return item.Key == category
	})
	if i < 0 {
		a.formError(w, t, nil, store.ErrSearchPreferencesInvalid)
		return
	}
	prefs, err := a.workspace.SearchPreferences(track)
	if err != nil {
		a.formError(w, t, err, nil)
		return
	}

	title := searchPreferenceCategories[i].Label
	form := settingsForm{Title: title, Action: a.path(searchPreferencesPath),
		Hidden:  []hiddenField{{Name: "category", Value: category}, {Name: paramTrack, Value: track}, {Name: hiddenRevision, Value: string(prefs.Revision)}},
		Actions: dialogActions{Commit: "Save " + strings.ToLower(title)}, Conflict: problem,
	}
	if track == "" {
		form.Title += " · Global default"
	} else {
		form.Title += " · " + track
		form.Note = "Inherited from global defaults"
		if prefs.Origins[category] == "override" {
			form.Note = "Track override"
			form.Reset = true
		}
	}

	effective := prefs.Effective
	add := func(name, label, value, hint string, kind inputKind) {
		form.Fields = append(form.Fields, field{ID: name, Name: name, Label: label, Value: value, Hint: hint, Kind: kind})
	}
	switch category {
	case store.PreferenceThresholds:
		var levels []choice
		for _, rating := range []store.Rating{store.RatingLow, store.RatingMedium, store.RatingHigh} {
			levels = append(levels, choice{Value: rating.String(), Label: rating.String()})
		}
		form.Selects = append(form.Selects, selectBox{ID: "minimum_fit", Name: "minimum_fit", Label: "Minimum Fit", Selected: string(effective.Thresholds.MinimumFit), Options: levels},
			selectBox{ID: "minimum_interest", Name: "minimum_interest", Label: "Minimum Interest", Selected: string(effective.Thresholds.MinimumInterest), Options: append([]choice{{Label: "No minimum"}}, levels...)})
	case store.PreferenceSalary:
		add("salary", "Salary constraint", *effective.Salary, "For example, at least AUD 140,000 per year. Leave blank for no constraint.", "")
	case store.PreferenceLocation:
		add("places", "Places", strings.Join(effective.Location.Places, "\n"), "One place per line", kindTextarea)
		form.Selects = append(form.Selects, selectBox{ID: remoteField, Name: remoteField, Label: labelRemoteRoles, Selected: effective.Location.Remote,
			Options: []choice{{Value: store.RemoteInPlaces, Label: "In these places"}, {Value: store.RemoteInCountry, Label: "In my country"}, {Value: store.RemoteAnywhere, Label: "Anywhere"}, {Value: store.RemoteNo, Label: "Exclude remote roles"}}})
	case store.PreferenceArrangement:
		add("arrangement", "Work arrangement", strings.Join(*effective.Arrangement, "\n"), "Enter on-site, hybrid or remote, one per line. Leave blank for any arrangement.", kindTextarea)
	case store.PreferenceSources:
		add("sources", "Sources used for search", strings.Join(*effective.Sources, "\n"), "Enter one registered name per line. Use Settings › Sources to manage the registry.", kindTextarea)
		if len(prefs.SourceNames) > 0 {
			form.Fields[0].Hint += " Registered: " + strings.Join(prefs.SourceNames, ", ") + "."
		}
	case store.PreferenceSearch:
		add("required", "Required", effective.Search.Required, "A condition every role must meet, such as Australian work rights.", kindTextarea)
		add("prefer", "Prefer", effective.Search.Prefer, "A positive signal, such as a product team with shared on-call.", kindTextarea)
		add("avoid", "Avoid", effective.Search.Avoid, "A reason to rank a role lower, such as frequent travel.", kindTextarea)
		add("deal_breaker", "Deal-breaker", effective.Search.DealBreaker, "A condition that rules out a role, such as mandatory relocation.", kindTextarea)
	}
	draw(w, t, "settings-form", form)
}

func (a *app) saveSearchPreferences(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		track, category := r.FormValue(paramTrack), r.FormValue("category")
		revision := store.Revision(r.FormValue(hiddenRevision))
		if revision == "" {
			a.formError(w, t, nil, store.ErrWorkspaceChanged)
			return
		}
		var patch store.SearchPreferenceValues
		var reset []string
		if r.FormValue("reset") == "true" {
			reset = []string{category}
		} else {
			patch = searchPreferenceFormValues(r, category)
			if (patch == store.SearchPreferenceValues{}) {
				a.formError(w, t, nil, store.ErrSearchPreferencesInvalid)
				return
			}
		}
		if err := a.workspace.SaveSearchPreferences(track, revision, patch, reset); err != nil {
			a.drawSearchPreferenceForm(w, t, track, category, err.Error())
			return
		}
		group := groupSearch
		if track != "" {
			group = groupTracking
		}
		message := "Saved search preferences"
		if len(reset) > 0 {
			message = "Reset to global defaults"
		}
		a.answerSettings(w, t, group, feedback{Message: message})
	}
}

func searchPreferenceFormValues(r *http.Request, category string) store.SearchPreferenceValues {
	value := func(key string) string { return strings.TrimSpace(r.FormValue(key)) }
	list := func(key string) *[]string {
		items := []string{}
		for _, line := range strings.Split(value(key), "\n") {
			if item := strings.TrimSpace(line); item != "" {
				items = append(items, item)
			}
		}
		return &items
	}
	switch category {
	case store.PreferenceThresholds:
		return store.SearchPreferenceValues{Thresholds: &store.DiscoveryThresholds{MinimumFit: store.Rating(value("minimum_fit")), MinimumInterest: store.Rating(value("minimum_interest"))}}
	case store.PreferenceSalary:
		salary := value("salary")
		return store.SearchPreferenceValues{Salary: &salary}
	case store.PreferenceLocation:
		return store.SearchPreferenceValues{Location: &store.SearchArea{Places: *list("places"), Remote: value(remoteField)}}
	case store.PreferenceArrangement:
		return store.SearchPreferenceValues{Arrangement: list("arrangement")}
	case store.PreferenceSources:
		return store.SearchPreferenceValues{Sources: list("sources")}
	case store.PreferenceSearch:
		return store.SearchPreferenceValues{Search: &store.SearchCriteria{
			Required: value("required"), Prefer: value("prefer"), Avoid: value("avoid"), DealBreaker: value("deal_breaker"),
		}}
	default:
		return store.SearchPreferenceValues{}
	}
}
