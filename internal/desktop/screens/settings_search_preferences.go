package screens

import (
	"cmp"
	"errors"
	"html/template"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// Search preferences are what a search looks for. Job search holds the ones every Track
// uses; a Track can hold its own for a whole category (settings_track_details.go). Both draw
// the same settings from here and save through one address.

const (
	labelPlaces      = "Places"
	labelRemoteRoles = "Remote roles"
	labelArrangement = "Work arrangement"
	labelSalary      = "Salary you want"
	labelBoards      = "Boards to search"

	preferencePath = "/settings/preference"
	fieldCategory  = "category"
	fieldMode      = "mode"
	fieldRow       = "row" // the row to answer on, when it is not the preference's own
	modeSame       = "same"
	modeDifferent  = "different"
)

// The settings within a category. A category with one setting has no name of its own here:
// the setting uses the category's.
const (
	prefFit      = "fit"
	prefInterest = "interest"
	prefPlaces   = "places"
	prefRemote   = "remote"
	prefRequired = "required"
	prefPrefer   = "prefer"
	prefAvoid    = "avoid"
	prefRulesOut = "deal_breaker"
)

// remoteChoices are the Remote rules as buttons.
var remoteChoices = []choice{{Value: store.RemoteInPlaces, Label: "In my places"}, {Value: store.RemoteInCountry, Label: "In my country"},
	{Value: store.RemoteAnywhere, Label: "Anywhere"}, {Value: store.RemoteNo, Label: "None"}}

var arrangementChoices = []choice{{Value: store.WorkOnSite, Label: "On-site"}, {Value: store.WorkHybrid, Label: "Hybrid"}, {Value: store.WorkRemote, Label: "Remote"}}

var ratingChoices = []choice{{Value: string(store.RatingLow), Label: "Low"}, {Value: string(store.RatingMedium), Label: "Medium"}, {Value: string(store.RatingHigh), Label: "High"}}

// preference is one saved search preference: its label, the category it is stored in, and
// how a request changes it. Typed ones also say what they hold now.
type preference struct {
	Key, Category, Label, Why, Placeholder string
	Text                                   func(*store.SearchPreferenceValues) *string
	Change                                 func(*store.SearchPreferenceValues, *http.Request)
}

// preferences are all of them, in the order Job search shows them.
var preferences = []preference{
	{Key: prefPlaces, Category: store.PreferenceLocation, Label: labelPlaces, Why: "Only roles in these places count. Leave empty for everywhere.",
		Change: func(v *store.SearchPreferenceValues, r *http.Request) {
			v.Location.Places = changeList(v.Location.Places, store.SplitPlaces(r.FormValue(fieldAdd)), r.FormValue(fieldRemove))
		}},
	{Key: prefRemote, Category: store.PreferenceLocation, Label: labelRemoteRoles, Why: "Which remote roles count as a match.",
		Change: func(v *store.SearchPreferenceValues, r *http.Request) {
			v.Location.Remote = r.FormValue(fieldValue)
		}},
	{Key: store.PreferenceArrangement, Category: store.PreferenceArrangement, Label: labelArrangement, Why: "Choose any that suit you. None chosen means any.",
		Change: func(v *store.SearchPreferenceValues, r *http.Request) {
			*v.Arrangement = changeList(*v.Arrangement, listOf(r.FormValue(fieldAdd)), r.FormValue(fieldRemove))
		}},
	{Key: store.PreferenceSalary, Category: store.PreferenceSalary, Label: labelSalary, Why: "In your own words. Leave empty for no limit.",
		Placeholder: "For example, at least AUD 140,000 per year",
		Text:        func(v *store.SearchPreferenceValues) *string { return v.Salary }},
	{Key: store.PreferenceSources, Category: store.PreferenceSources, Label: labelBoards, Why: "Turn a board on under Job boards to see it here.",
		Change: func(v *store.SearchPreferenceValues, r *http.Request) {
			*v.Sources = changeList(*v.Sources, listOf(r.FormValue(fieldAdd)), r.FormValue(fieldRemove))
		}},
	{Key: prefFit, Category: store.PreferenceThresholds, Label: "Lowest Fit to keep", Why: "Fit is how well a role matches your Profile.",
		Change: func(v *store.SearchPreferenceValues, r *http.Request) {
			v.Thresholds.MinimumFit = store.Rating(r.FormValue(fieldValue))
		}},
	{Key: prefInterest, Category: store.PreferenceThresholds, Label: "Lowest Interest to keep", Why: "Interest is how much you want the role.",
		Change: func(v *store.SearchPreferenceValues, r *http.Request) {
			v.Thresholds.MinimumInterest = store.Rating(r.FormValue(fieldValue))
		}},
	{Key: prefRequired, Category: store.PreferenceSearch, Label: "Must have", Why: "Every role has to meet this.", Placeholder: "For example: Australian work rights",
		Text: func(v *store.SearchPreferenceValues) *string { return &v.Search.Required }},
	{Key: prefPrefer, Category: store.PreferenceSearch, Label: "Nice to have", Why: "Ranks a role higher.", Placeholder: "For example: a product team with shared on-call",
		Text: func(v *store.SearchPreferenceValues) *string { return &v.Search.Prefer }},
	{Key: prefAvoid, Category: store.PreferenceSearch, Label: "Avoid", Why: "Ranks a role lower.", Placeholder: "For example: frequent travel",
		Text: func(v *store.SearchPreferenceValues) *string { return &v.Search.Avoid }},
	{Key: prefRulesOut, Category: store.PreferenceSearch, Label: "Rules a role out", Why: "The role is dropped.", Placeholder: "For example: mandatory relocation",
		Text: func(v *store.SearchPreferenceValues) *string { return &v.Search.DealBreaker }},
}

// preferenceID is a preference's row id: its key, after the Track's when it is a Track's own.
func preferenceID(track, key string) string {
	if track == "" {
		return "pref-" + key
	}
	return cssID(track) + "-" + key
}

// preferenceSettings are one category's settings, for every Track or for one.
func (a *app) preferenceSettings(prefs store.SearchPreferences, category string) []setting {
	var rows []setting
	for _, pref := range preferences {
		if pref.Category == category {
			rows = append(rows, a.preferenceSetting(prefs, pref))
		}
	}
	return rows
}

func (a *app) preferenceSetting(prefs store.SearchPreferences, pref preference) setting {
	id := preferenceID(prefs.Track, pref.Key)
	p := post{ID: id, Action: a.path(preferencePath), Hidden: []hiddenField{{Name: paramTrack, Value: prefs.Track}, {Name: fieldKey, Value: pref.Key}}}
	row := setting{ID: id, Label: pref.Label, Why: pref.Why}
	v := prefs.Effective
	switch pref.Key {
	case prefPlaces:
		chips := &chipsControl{post: p, Label: labelPlaces, Empty: everywhere, Add: "Add a place"}
		for _, place := range v.Location.Places {
			chips.Items = append(chips.Items, chip{Value: place, Label: place})
		}
		row.Controls = []control{{Chips: chips}}
	case prefRemote:
		row.Controls = []control{choices(p, pref.Label, fieldValue, remoteChoices, v.Location.Remote)}
	case store.PreferenceArrangement:
		row.Controls = []control{toggles(p, pref.Label, arrangementChoices, func(x string) bool { return slices.Contains(*v.Arrangement, x) })}
	case store.PreferenceSources:
		boards := make([]choice, len(prefs.SourceNames))
		for i, name := range prefs.SourceNames {
			boards[i] = choice{Value: name, Label: name}
		}
		row.Controls = []control{toggles(p, pref.Label, boards, func(x string) bool { return slices.Contains(*v.Sources, x) })}
	case prefFit:
		row.Controls = []control{choices(p, pref.Label, fieldValue, ratingChoices, string(v.Thresholds.MinimumFit))}
	case prefInterest:
		row.Controls = []control{choices(p, pref.Label, fieldValue, append([]choice{{Value: "", Label: "Any"}}, ratingChoices...), string(v.Thresholds.MinimumInterest))}
	default:
		row.Controls = []control{typed(p, typedInput{Value: *pref.Text(&v), Label: pref.Label, Placeholder: pref.Placeholder, Area: pref.Category == store.PreferenceSearch})}
	}
	return row
}

// preferenceWords is a whole category in a few words, as a Track that shares it shows it.
func preferenceWords(v store.SearchPreferenceValues, category string) string {
	switch category {
	case store.PreferenceThresholds:
		return "Fit " + string(v.Thresholds.MinimumFit) + ", Interest " + cmp.Or(string(v.Thresholds.MinimumInterest), "Any")
	case store.PreferenceLocation:
		return cmp.Or(strings.Join(v.Location.Places, ", "), everywhere) + ". Remote: " + labelOf(remoteChoices, v.Location.Remote)
	case store.PreferenceArrangement:
		var chosen []string
		for _, value := range *v.Arrangement {
			chosen = append(chosen, labelOf(arrangementChoices, value))
		}
		return cmp.Or(strings.Join(chosen, ", "), "Any")
	case store.PreferenceSalary:
		return cmp.Or(*v.Salary, "No limit")
	case store.PreferenceSources:
		return cmp.Or(strings.Join(*v.Sources, ", "), "None")
	}
	filled := 0
	for _, text := range []string{v.Search.Required, v.Search.Prefer, v.Search.Avoid, v.Search.DealBreaker} {
		if text != "" {
			filled++
		}
	}
	return strconv.Itoa(filled) + " of 4 filled in"
}

// labelOf is a choice's label by its value.
func labelOf(options []choice, value string) string {
	for _, o := range options {
		if o.Value == value {
			return o.Label
		}
	}
	return value
}

// changeList is a list with some entries added, unless they are there, and one removed.
func changeList(list, add []string, remove string) []string {
	out := slices.DeleteFunc(slices.Clone(list), func(x string) bool { return remove != "" && x == remove })
	for _, x := range add {
		if !slices.Contains(out, x) {
			out = append(out, x)
		}
	}
	return slices.Clip(out)
}

// listOf is one entry, or none for "".
func listOf(value string) []string {
	if value == "" {
		return nil
	}
	return []string{value}
}

// cloneValues is a copy a change can be made to, its lists included.
func cloneValues(v store.SearchPreferenceValues) store.SearchPreferenceValues {
	thresholds, salary, search := *v.Thresholds, *v.Salary, *v.Search
	location := store.SearchArea{Places: slices.Clone(v.Location.Places), Remote: v.Location.Remote}
	arrangement, sources := slices.Clone(*v.Arrangement), slices.Clone(*v.Sources)
	return store.SearchPreferenceValues{Thresholds: &thresholds, Salary: &salary, Location: &location, Arrangement: &arrangement, Sources: &sources, Search: &search}
}

// preferenceValue is one category of v.
func preferenceValue(v store.SearchPreferenceValues, category string) any {
	switch category {
	case store.PreferenceThresholds:
		return v.Thresholds
	case store.PreferenceSalary:
		return v.Salary
	case store.PreferenceLocation:
		return v.Location
	case store.PreferenceArrangement:
		return v.Arrangement
	case store.PreferenceSources:
		return v.Sources
	}
	return v.Search
}

// onlyCategory is the patch that saves one category of v.
func onlyCategory(v store.SearchPreferenceValues, category string) store.SearchPreferenceValues {
	switch category {
	case store.PreferenceThresholds:
		return store.SearchPreferenceValues{Thresholds: v.Thresholds}
	case store.PreferenceSalary:
		return store.SearchPreferenceValues{Salary: v.Salary}
	case store.PreferenceLocation:
		return store.SearchPreferenceValues{Location: v.Location}
	case store.PreferenceArrangement:
		return store.SearchPreferenceValues{Arrangement: v.Arrangement}
	case store.PreferenceSources:
		return store.SearchPreferenceValues{Sources: v.Sources}
	case store.PreferenceSearch:
		return store.SearchPreferenceValues{Search: v.Search}
	}
	return store.SearchPreferenceValues{}
}

// savePreference is POST /settings/preference: one search preference, for every Track or for
// one. It starts from what is saved now, so it changes nothing else in its category.
func (a *app) savePreference(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		track := r.FormValue(paramTrack)
		i := slices.IndexFunc(preferences, func(p preference) bool { return p.Key == r.FormValue(fieldKey) })
		if i < 0 {
			draw(w, t, "feedback", feedback{Message: noSuchSetting})
			return
		}
		pref := preferences[i]
		id := cmp.Or(r.FormValue(fieldRow), preferenceID(track, pref.Key))
		prefs, err := a.workspace.SearchPreferences(track)
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		next := cloneValues(prefs.Effective)
		if pref.Text != nil {
			if now := *pref.Text(&prefs.Effective); overtaken(r, now) {
				refuseOvertaken(w, t, post{ID: id}, now, now)
				return
			}
			*pref.Text(&next) = strings.TrimSpace(r.FormValue(fieldValue))
		} else {
			pref.Change(&next, r)
		}
		a.writePreference(w, r, t, prefs, pref.Category, saved{ID: id, Message: "Saved · " + forTrack(track, pref.Label),
			Undo: forTrack(track, pref.Label) + " as it was"}, onlyCategory(next, pref.Category), nil)
	}
}

// forTrack names a setting that belongs to one Track.
func forTrack(track, label string) string {
	if track == "" {
		return label
	}
	return track + " · " + label
}

// writePreference saves or resets one category and answers with its Undo.
func (a *app) writePreference(w http.ResponseWriter, r *http.Request, t *template.Template, was store.SearchPreferences, category string,
	done saved, patch store.SearchPreferenceValues, reset []string) {
	home := settingsView{Page: pageJobSearch}
	if was.Track != "" {
		home = settingsView{Page: pageTracks, Track: was.Track}
	}
	save := func(s *store.Store) error { return s.SaveSearchPreferences(was.Track, was.Revision, patch, reset) }
	var err error
	if was.Track == "" && category == store.PreferenceLocation {
		// The shared Places live in the Search area, with the preferred place among them.
		done.Back, err = a.undoable(a.workspace, searchAreaRead, save, restoreSearchArea, staleSetting)
	} else {
		done.Back, err = a.undoable(a.workspace, preferenceRead(was.Track, category), save,
			func(s *store.Store, _ map[string]any) error { return s.RestoreSearchPreference(was, category) },
			forTrack(was.Track, "That search preference")+" has changed since, or its Track was renamed or removed, so it was left as it is. Change it again if you want the old value.")
	}
	if err != nil {
		refuse(w, t, done.ID, preferenceProblem(err))
		return
	}
	a.answerSaved(w, r, t, home, done)
}

// preferenceRead is one category as saved for a Track, or for all of them.
func preferenceRead(track, category string) func(*store.Store) (store.Held, error) {
	return func(s *store.Store) (held store.Held, err error) {
		if track != "" {
			if held.ID, err = s.TrackID(track); err != nil || held.ID == "" {
				return held, err
			}
		}
		now, err := s.SearchPreferences(track)
		held.Fields = map[string]any{"saved": now.Saved[category], "value": nil}
		if now.Saved[category] {
			held.Fields["value"] = preferenceValue(now.Effective, category)
		}
		return held, err
	}
}

// preferenceProblem drops the store's own prefix from a refusal the Owner reads.
func preferenceProblem(err error) error {
	if errors.Is(err, store.ErrSearchPreferencesInvalid) {
		return errors.New(strings.TrimPrefix(err.Error(), store.ErrSearchPreferencesInvalid.Error()+": "))
	}
	return err
}
