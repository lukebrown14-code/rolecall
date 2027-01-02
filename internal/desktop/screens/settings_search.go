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
// Ads to skip are the rules an ad is skipped by.

// everywhere is what no Places means.
const everywhere = "Everywhere"

// jobSearchValue is Job search in the directory: the first place and how many more.
func (a *app) jobSearchValue(read *settingsRead) string {
	if len(read.ws.Places) == 0 {
		return everywhere
	}
	first := read.ws.Places[0]
	if more := len(read.ws.Places) - 1; more > 0 {
		first += " and " + strconv.Itoa(more) + " more"
	}
	return first
}

// jobSearchPage is what every Track searches by unless it says otherwise.
func (a *app) jobSearchPage(page *settingsPage, read *settingsRead) error {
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
	add(a.preferenceSettings(read.prefs, store.PreferenceThresholds)...)
	add(a.preferenceSettings(read.prefs, store.PreferenceSearch)...)
	add(a.blockerSetting())
	return nil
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
	return setting{ID: idPreferred, Label: labelPreferredPlace, Why: "Listed first. It never hides a role.",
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
		back, err := expected.Undoable(func(s *store.Store) error { return s.SetPreferredPlace(place) }, staleSetting)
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

// blockerSetting lists what rules an ad out by itself. The list can be read here but not
// changed: your AI client applies it, and there is no editor for it yet.
func (a *app) blockerSetting() setting {
	row := setting{ID: "blockers", Label: "Automatic rule-outs", Why: "An ad that says any of these is dropped. View only here."}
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

// searchRule is one typed rule an ad is judged by: its key, its label, the unit it counts
// and the value in effect while unset. Text marks a rule typed as words rather than a
// number. Visa marks a visa limit rather than a Search rule.
type searchRule struct {
	Key, Label, Why, Unit string
	Visa, Text            bool
	Default               int
}

var searchRules = []searchRule{
	{Key: store.VisaNeedsSponsorship, Label: "I need visa sponsorship", Visa: true},
	{Key: store.VisaMaxContract, Label: "Longest contract my visa allows", Why: "Leave empty if there is no limit.", Unit: "months", Visa: true},
	{Key: store.RuleMaxPostingAge, Label: "Skip ads older than", Why: "Leave empty for no limit. This one works without AI too: a Lead shows a warning as its ad nears the limit, set under Reminders.", Unit: "days"},
	{Key: store.RuleExpiryWarning, Label: "Warn before an ad expires", Why: "Marks a Lead as its ad nears the age limit you set under Ads to skip.", Unit: "days before", Default: store.DefaultExpiryWarningDays},
	{Key: store.RuleMaxContract, Label: "Longest contract", Why: "Longer contracts are filtered out. Leave empty for no limit.", Unit: "months"},
	{Key: store.RuleExcludeTitles, Label: "Skip titles with these words", Why: "Separate words or phrases with commas. Leave empty to clear.", Text: true},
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
		row.Controls = []control{choices(p, rl.Label, fieldValue, []choice{{Value: "true", Label: labelYes}, {Value: "false", Label: "No"}}, value)}
		return row
	}
	input := typedInput{Value: ruleShown(ws, rl), Label: rl.Label, Unit: rl.Unit, Number: !rl.Text}
	if rl.Text {
		input.Placeholder = "Lead, Staff, Principal"
	}
	row.Controls = []control{typed(p, input)}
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
		back, err := expected.Undoable(func(s *store.Store) error { return writeRule(s, rl, value) }, staleSetting)
		if err != nil {
			refuse(w, t, rl.ID(), err)
			return
		}
		home := settingsView{Page: pageLimits}
		switch {
		case rl.Visa:
			home.Page = pageJobSearch
		case rl.Key == store.RuleExpiryWarning:
			home.Page = pageReminders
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
	case rl.Text:
		return value
	}
	return value + " " + rl.Unit
}

// Ads to skip

func (a *app) limitsValue(read *settingsRead) string {
	if days := read.ws.Rules.MaxPostingAgeDays; days > 0 {
		return "Older than " + strconv.Itoa(days) + " " + daysUnit(days)
	}
	return "No age limit"
}

func (a *app) limitsPage(page *settingsPage, read *settingsRead) error {
	for _, rule := range searchRules {
		if !rule.Visa && rule.Key != store.RuleExpiryWarning {
			page.Settings = append(page.Settings, a.ruleSetting(read.ws, rule))
		}
	}
	page.Settings = append(page.Settings, a.agesSetting(read.ws))
	return nil
}

const (
	idAges     = "ages"
	labelAges  = "Vague ad ages"
	agePath    = "/settings/age"
	fieldLabel = "label"
)

// ageActions are what can be done with an ad of an unclear age, as buttons.
var ageActions = []choice{{Value: store.LabelKeep, Label: "Keep"}, {Value: store.LabelDiscard, Label: labelSkip}}

// agesSetting is one line per vague age: what to do with it, and a way to forget it.
func (a *app) agesSetting(ws store.WorkspaceSettings) setting {
	row := setting{ID: idAges, Label: labelAges, Why: "Some boards only say “30+ days ago”. Choose what to do with each wording."}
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
		_, known := ws.Rules.AmbiguousAgeLabels[label]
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
			back, err = expected.Undoable(func(s *store.Store) error { return s.SetAgeLabel(label, action) }, staleSetting)
		}
		if err != nil {
			refuse(w, t, id, err)
			return
		}
		a.answerSaved(w, r, t, settingsView{Page: pageLimits}, saved{ID: id, Message: message, Undo: "“" + label + "” as it was",
			Back: back})
	}
}
