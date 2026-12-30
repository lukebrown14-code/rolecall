package screens

import (
	"cmp"
	"errors"
	"html/template"
	"maps"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/sweep"
)

// Job search is what the Owner is looking for: where, how, for how much and what to keep.
// Listing limits are the rules an ad is skipped by.

// everywhere is what no Places means.
const everywhere = "Everywhere"

// jobSearchValue is Job search in the directory: the first place and how many more.
func (a *app) jobSearchValue(read *settingsRead) string {
	if len(read.ws.Places) == 0 {
		return everywhere
	}
	first := read.ws.Places[0]
	if more := len(read.ws.Places) - 1; more > 0 {
		first += " +" + strconv.Itoa(more)
	}
	return first
}

// jobSearchPage is what every Track searches by unless it says otherwise.
func (a *app) jobSearchPage(page *settingsPage, read *settingsRead) error {
	page.Intro = searchSentence(read.prefs.Effective)
	add := func(rows ...setting) { page.Settings = append(page.Settings, rows...) }

	area := a.preferenceSettings(read.prefs, store.PreferenceLocation)
	add(area[0], a.preferredSetting(read.ws))
	add(area[1:]...)
	add(a.preferenceSettings(read.prefs, store.PreferenceArrangement)...)
	add(a.preferenceSettings(read.prefs, store.PreferenceSalary)...)
	for _, rule := range searchRules {
		if rule.Visa {
			add(a.ruleSetting(read.ws, rule))
		}
	}
	keep := a.preferenceSettings(read.prefs, store.PreferenceThresholds)
	keep[0].Heading = "What to keep"
	add(keep...)
	add(a.preferenceSettings(read.prefs, store.PreferenceSearch)...)
	add(a.blockerSetting())
	return nil
}

// searchSentence says in one line what the whole page adds up to.
func searchSentence(v store.SearchPreferenceValues) string {
	where := "every location"
	if len(v.Location.Places) > 0 {
		where = joinWords(v.Location.Places)
	}
	arrangement := "any arrangement"
	if chosen := *v.Arrangement; len(chosen) > 0 {
		arrangement = strings.Join(chosen, " or ") + " only"
	}
	fit := "Fit " + string(v.Thresholds.MinimumFit) + " or higher"
	if v.Thresholds.MinimumFit == store.RatingHigh {
		fit = "High Fit only"
	}
	salary := "No salary limit."
	if *v.Salary != "" {
		salary = "Salary: " + strings.TrimSuffix(*v.Salary, ".") + "."
	}
	return "Looking in " + where + ", " + arrangement + ", " + fit + ". " + salary
}

// The preferred place's label, form field and empty choice.
const (
	labelPreferredPlace = "Preferred place"
	preferredField      = "preferred_place"
	noPreferredPlace    = "None"
	idPreferred         = "preferred"
	preferredPath       = "/settings/search/preferred"
)

func (a *app) preferredSetting(ws store.WorkspaceSettings) setting {
	options := []choice{{Value: "", Label: noPreferredPlace}}
	for _, place := range ws.Places {
		options = append(options, choice{Value: place, Label: place})
	}
	return setting{ID: idPreferred, Label: labelPreferredPlace, Why: "Its roles are listed first. It never hides a role.",
		Controls: []control{choices(post{ID: idPreferred, Action: a.path(preferredPath)}, labelPreferredPlace, preferredField, options, ws.PreferredPlace)}}
}

// savePreferred is POST /settings/search/preferred. None clears it.
func (a *app) savePreferred(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ws, expected, err := a.currentSettings()
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		place := r.FormValue(preferredField)
		back, err := a.undoable(expected, searchAreaRead,
			func(s *store.Store) error { return s.SetPreferredPlace(place) },
			func(s *store.Store, was map[string]any) error { return s.SetPreferredPlace(was["preferred"].(string)) }, staleSetting)
		if err != nil {
			refuse(w, t, idPreferred, err)
			return
		}
		a.answerSaved(w, r, t, settingsView{Page: pageJobSearch}, saved{ID: idPreferred,
			Message: "Saved · " + labelPreferredPlace + ": " + cmp.Or(place, noPreferredPlace),
			Undo:    labelPreferredPlace + " back to " + cmp.Or(ws.PreferredPlace, noPreferredPlace),
			Back:    back})
	}
}

// searchAreaRead reads the Search area, to compare before and after a change.
var searchAreaRead = settingValue(func(ws store.WorkspaceSettings) map[string]any {
	return map[string]any{"places": ws.Places, "remote": ws.Remote, "preferred": ws.PreferredPlace}
})

// restoreSearchArea writes a Search area as searchAreaRead read it.
func restoreSearchArea(s *store.Store, was map[string]any) error {
	return s.RestoreSearchArea(was["places"].([]string), remoteOrDefault(was["remote"].(string)), was["preferred"].(string))
}

// remoteOrDefault is a written Remote rule, or the default when the key is unset.
func remoteOrDefault(remote string) string {
	if slices.Contains(store.RemoteRules, remote) {
		return remote
	}
	return store.RemoteInPlaces
}

// blockerSetting lists what rules an ad out by itself. The list can be read here but not
// changed: your AI client applies it, and there is no editor for it yet.
func (a *app) blockerSetting() setting {
	row := setting{ID: "blockers", Label: "Automatic rule-outs", Why: "Rolecall drops an ad that says any of these. View only for now."}
	labels, err := a.workspace.BlockerLabels(sweep.BlockerLabels)
	switch {
	case err != nil:
		row.Warning = store.DisplayText(err.Error())
	case len(labels) == 0:
		row.Controls = []control{{Note: "None. No ad is dropped by itself."}}
	default:
		items := make([]string, len(labels))
		for i, label := range labels {
			items[i] = strings.TrimSuffix(sentence(label), ".")
		}
		row.Controls = []control{{Items: items}}
	}
	return row
}

// searchRule is one typed number an ad is judged by: its key, its label, the unit it counts
// and the value in effect while unset. Visa marks a visa limit rather than a Search rule.
type searchRule struct {
	Key, Label, Why, Unit string
	Visa                  bool
	Default               int
}

var searchRules = []searchRule{
	{Key: store.VisaNeedsSponsorship, Label: "I need visa sponsorship", Visa: true},
	{Key: store.VisaMaxContract, Label: "Longest contract my visa allows", Why: "Leave empty if there is no limit.", Unit: "months", Visa: true},
	{Key: store.RuleMaxPostingAge, Label: "Skip ads older than", Why: "Leave empty for no limit.", Unit: "days"},
	{Key: store.RuleExpiryWarning, Label: "Warn before an ad expires", Why: "Shown on Leads.", Unit: "days before", Default: store.DefaultExpiryWarningDays},
	{Key: store.RuleMaxContract, Label: "Longest contract", Why: "Longer contracts are filtered out. Leave empty for no limit.", Unit: "months"},
}

// ID is the rule's row. Visa has its own namespace: its contract limit shares a key with the
// Search rule.
func (rl searchRule) ID() string {
	if rl.Visa {
		return "visa-" + rl.Key
	}
	return "rule-" + rl.Key
}

// findRule is the rule a row's id names.
func findRule(id string) (searchRule, bool) {
	i := slices.IndexFunc(searchRules, func(rl searchRule) bool { return rl.ID() == id })
	if i < 0 {
		return searchRule{}, false
	}
	return searchRules[i], true
}

const rulePath = "/settings/rule"

func (a *app) ruleSetting(ws store.WorkspaceSettings, rl searchRule) setting {
	row := setting{ID: rl.ID(), Label: rl.Label, Why: rl.Why}
	p := post{ID: rl.ID(), Action: a.path(rulePath), Hidden: []hiddenField{{Name: fieldKey, Value: rl.ID()}}}
	if rl.Key == store.VisaNeedsSponsorship {
		value := ruleText(ws, rl)
		if value == "" {
			row.Why = "Not answered yet."
		}
		row.Controls = []control{choices(p, rl.Label, fieldValue, []choice{{Value: "true", Label: "Yes"}, {Value: "false", Label: "No"}}, value)}
		return row
	}
	row.Controls = []control{typed(p, typedInput{Value: ruleShown(ws, rl), Label: rl.Label, Unit: rl.Unit, Number: true})}
	return row
}

// saveRule is POST /settings/rule: one rule from its typed text. Empty text clears it; a
// refused value writes nothing.
func (a *app) saveRule(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		rl, ok := findRule(r.FormValue(fieldKey))
		if !ok {
			draw(w, t, "feedback", feedback{Message: noSuchSetting})
			return
		}
		ws, expected, err := a.currentSettings()
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		if now := ruleShown(ws, rl); overtaken(r, now) {
			refuseOvertaken(w, t, post{ID: rl.ID()}, now, now)
			return
		}
		value, was := strings.TrimSpace(r.FormValue(fieldValue)), ruleText(ws, rl)
		back, err := a.undoable(expected, settingValue(func(ws store.WorkspaceSettings) map[string]any { return map[string]any{"rule": ruleText(ws, rl)} }),
			func(s *store.Store) error { return writeRule(s, rl, value) },
			func(s *store.Store, _ map[string]any) error { return writeRule(s, rl, was) }, staleSetting)
		if err != nil {
			refuse(w, t, rl.ID(), err)
			return
		}
		home := settingsView{Page: pageLimits}
		if rl.Visa {
			home.Page = pageJobSearch
		}
		a.answerSaved(w, r, t, home, saved{ID: rl.ID(), Message: "Saved · " + rl.Label + ": " + ruleWords(rl, value),
			Undo: rl.Label + " back to " + ruleWords(rl, was),
			Back: back})
	}
}

// writeRule applies one rule through the store, so the value is checked by the core rules.
func writeRule(s *store.Store, rl searchRule, value string) error {
	if rl.Visa {
		return s.SetVisa(rl.Key, value)
	}
	return s.SetSearchRule(rl.Key, value)
}

// ruleText is a rule as typed, empty while unset; ruleShown is the value in effect.
func ruleText(ws store.WorkspaceSettings, rl searchRule) string {
	if rl.Visa {
		return store.VisaText(ws.Visa, rl.Key)
	}
	return store.RuleText(ws.Rules, rl.Key)
}

func ruleShown(ws store.WorkspaceSettings, rl searchRule) string {
	if text := ruleText(ws, rl); text != "" || rl.Default == 0 {
		return text
	}
	return strconv.Itoa(rl.Default)
}

// ruleWords is a rule's typed text in a message.
func ruleWords(rl searchRule, value string) string {
	switch {
	case value == "" && rl.Key == store.VisaNeedsSponsorship:
		return "not answered"
	case value == "" && rl.Default > 0:
		return strconv.Itoa(rl.Default) + " " + rl.Unit
	case value == "":
		return "no limit"
	case rl.Key == store.VisaNeedsSponsorship:
		return yesNo(value == "true")
	}
	return value + " " + rl.Unit
}

// Listing limits

func (a *app) limitsValue(read *settingsRead) string {
	if days := read.ws.Rules.MaxPostingAgeDays; days > 0 {
		return "Up to " + strconv.Itoa(days) + " " + daysUnit(days) + " old"
	}
	return "No age limit"
}

func (a *app) limitsPage(page *settingsPage, read *settingsRead) error {
	for _, rule := range searchRules {
		if !rule.Visa {
			page.Settings = append(page.Settings, a.ruleSetting(read.ws, rule))
		}
	}
	page.Settings = append(page.Settings, a.agesSetting(read.ws))
	return nil
}

const (
	idAges     = "ages"
	labelAges  = "Unclear ad ages"
	agePath    = "/settings/age"
	fieldLabel = "label"
)

// ageActions are what can be done with an ad of an unclear age, as buttons.
var ageActions = []choice{{Value: store.LabelKeep, Label: "Keep"}, {Value: store.LabelDiscard, Label: labelSkip}}

// agesSetting is one line per vague age: what to do with it, and a way to forget it.
func (a *app) agesSetting(ws store.WorkspaceSettings) setting {
	row := setting{ID: idAges, Label: labelAges, Why: "Some job boards give only a vague age. Choose what to do with each one."}
	for _, label := range slices.Sorted(maps.Keys(ws.Rules.AmbiguousAgeLabels)) {
		p := post{ID: idAges + "-" + cssID(label), Action: a.path(agePath), Hidden: []hiddenField{{Name: fieldLabel, Value: label}}}
		line := setting{ID: p.ID, Label: "“" + label + "”",
			Controls: []control{choices(p, label, fieldValue, ageActions, ws.Rules.AmbiguousAgeLabels[label])}}
		line.Controls[0].Actions = []rowAction{{Label: labelRemove, AccessibleName: "Remove " + label, Href: a.path(agePath) + "?" + fieldRemove + "=1",
			Post: true, Quiet: true, Field: fieldLabel, Value: label}}
		row.Inside = append(row.Inside, line)
	}
	add := typed(post{ID: idAges, Action: a.path(agePath)}, typedInput{Label: "Add an age", Placeholder: "Add an age, like 1mo ago"})
	add.Typed.Inputs[0].Name, add.Typed.Was = fieldLabel, ""
	add.Typed.Commit = []choiceOption{{ID: idAges + "-keep", Name: fieldValue, Value: store.LabelKeep, Label: "Add and keep these ads"},
		{ID: idAges + "-skip", Name: fieldValue, Value: store.LabelDiscard, Label: "Add and skip these ads"}}
	row.Controls = []control{add}
	return row
}

// saveAge is POST /settings/age: what to do with one vague age, or remove=1 to forget it.
func (a *app) saveAge(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ws, expected, err := a.currentSettings()
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		label := strings.Join(strings.Fields(r.FormValue(fieldLabel)), " ")
		id, action := idAges, r.FormValue(fieldValue)
		was, known := ws.Rules.AmbiguousAgeLabels[label]
		message := "Saved “" + label + "”"
		if r.FormValue(fieldRemove) != "" {
			action, message = "", "Removed “"+label+"”"
		} else if known {
			id = idAges + "-" + cssID(label)
		}
		var back func() error
		if action == "" && r.FormValue(fieldRemove) == "" {
			err = errors.New("choose Keep or Skip")
		} else {
			back, err = a.undoable(expected, settingValue(func(ws store.WorkspaceSettings) map[string]any {
				return map[string]any{"action": ws.Rules.AmbiguousAgeLabels[label]}
			}),
				func(s *store.Store) error { return s.SetAgeLabel(label, action) },
				func(s *store.Store, _ map[string]any) error { return s.SetAgeLabel(label, was) }, staleSetting)
		}
		if err != nil {
			refuse(w, t, id, err)
			return
		}
		a.answerSaved(w, r, t, settingsView{Page: pageLimits}, saved{ID: id, Message: message, Undo: "“" + label + "” as it was",
			Back: back})
	}
}
