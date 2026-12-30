package screens

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"maps"
	"net/http"
	"reflect"
	"slices"
	"strconv"
	"strings"

	configfile "github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// configSetting is one config.toml setting: its key, its label, the page it is on, and how it
// is changed: buttons or a select when it has Choices, else a typed field.
type configSetting struct {
	alert                func(configfile.Config) string
	Key, Label, Page     string
	Why, Unit            string
	Choices              []choice
	Number               bool
	Placeholder, Heading string
}

const (
	labelOff = "Off"
	valueOff = "off"
)

var alertChoices = []choice{
	{Value: valueOff, Label: labelOff}, {Value: "0", Label: "At the time"}, {Value: "15", Label: "15 minutes before"}, {Value: "60", Label: "1 hour before"}, {Value: "1440", Label: "1 day before"},
}
var configSettings = []configSetting{
	{Key: cfgKeyTheme, Label: labelTheme, Page: pageAppearance, Why: "System follows your computer.", Choices: []choice{
		{Value: configfile.ThemeSystem, Label: "System"},
		{Value: configfile.ThemeLight, Label: "Light"},
		{Value: configfile.ThemeDark, Label: "Dark"},
	}},
	{Key: cfgKeyTextSize, Label: labelTextSize, Page: pageAppearance, Choices: []choice{
		{Value: strconv.Itoa(configfile.TextSizeNormal), Label: "100%"},
		{Value: strconv.Itoa(configfile.TextSizeLarge), Label: "120%"},
	}},
	{Key: cfgKeyDensity, Label: labelDensity, Page: pageAppearance, Why: "Compact fits more applications on the screen.", Choices: []choice{
		{Value: "false", Label: "Comfortable"},
		{Value: "true", Label: "Compact"},
	}},
	{Key: cfgKeyFollowUp, Label: labelFollowUp, Page: pageReminders, Number: true, Unit: unitDays, Placeholder: "14",
		Why: fmt.Sprintf("How long to wait after you apply, from %d to %d days.", configfile.MinFollowUpDays, configfile.MaxFollowUpDays)},
	{Key: "deadline_alert", Heading: "Alerts", Label: "Deadlines", Page: pageReminders, Choices: alertChoices, alert: func(c configfile.Config) string { return c.DeadlineAlert }},
	{Key: "follow_up_alert", Label: "Follow-ups", Page: pageReminders, Choices: alertChoices, alert: func(c configfile.Config) string { return c.FollowUpAlert }},
	{Key: "interview_alert", Label: "Interviews", Page: pageReminders, Choices: alertChoices, alert: func(c configfile.Config) string { return c.InterviewAlert }},
	{Key: "assessment_alert", Label: "Assessments", Page: pageReminders, Choices: alertChoices, alert: func(c configfile.Config) string { return c.AssessmentAlert }},
	{Key: cfgKeyEditor, Label: labelEditor, Page: pageFiles, Why: "A command that starts your text editor.", Placeholder: "code --wait"},
}

// configSettingByKey is the editable setting a config.toml key names.
func configSettingByKey(key string) (configSetting, bool) {
	for _, s := range configSettings {
		if s.Key == key {
			return s, true
		}
	}
	return configSetting{}, false
}

const configPath = "/settings/config"

// configID is a config.toml setting's row.
func configID(key string) string { return "config-" + key }

// configFile is where config.toml is, as far as this run knows.
func (a *app) configFile() string {
	if a.machine != nil && a.machine.Path != "" {
		return a.machine.Path
	}
	return configFileName
}

// configRow is one config.toml setting with its control and, when the file held a value that
// could not be used, what happened to it.
func (a *app) configRow(set configSetting, cfg configfile.Config) setting {
	p := post{ID: configID(set.Key), Action: a.path(configPath), Hidden: []hiddenField{{Name: fieldKey, Value: set.Key}}}
	row := setting{ID: p.ID, Heading: set.Heading, Label: set.Label, Why: set.Why, Warning: configWarning(cfg, set.Key)}
	value := configText(set, cfg)
	switch {
	case set.alert != nil:
		row.Controls = []control{{Select: &selectControl{post: p, Name: fieldValue, Label: set.Label, Selected: value, Options: set.Choices}}}
	case len(set.Choices) > 0:
		row.Controls = []control{choices(p, set.Label, fieldValue, set.Choices, value)}
	default:
		row.Controls = []control{typed(p, typedInput{Value: value, Label: set.Label, Unit: set.Unit, Placeholder: set.Placeholder, Number: set.Number})}
	}
	return row
}

// configRows are a page's config.toml settings, in order.
func (a *app) configRows(page string, cfg configfile.Config) []setting {
	var rows []setting
	for _, set := range configSettings {
		if set.Page == page {
			rows = append(rows, a.configRow(set, cfg))
		}
	}
	return rows
}

func (a *app) appearanceValue(read *settingsRead) string {
	return themeWords(read.cfg) + " theme"
}

func themeWords(cfg configfile.Config) string {
	set, _ := configSettingByKey(cfgKeyTheme)
	return configDisplay(set, cfg.Theme)
}

func (a *app) appearancePage(page *settingsPage, read *settingsRead) error {
	page.Settings = a.configRows(pageAppearance, read.cfg)
	return nil
}

func (a *app) remindersValue(read *settingsRead) string {
	return "After " + strconv.Itoa(read.cfg.FollowUpDays) + " " + daysUnit(read.cfg.FollowUpDays)
}

func (a *app) remindersPage(page *settingsPage, read *settingsRead) error {
	page.Settings = a.configRows(pageReminders, read.cfg)
	return nil
}

// themeChoice is the theme buttons under More, or nil while config.toml cannot be read.
func (a *app) themeChoice() *choiceControl {
	cfg, err := a.machineConfig()
	if err != nil {
		return nil
	}
	set, _ := configSettingByKey(cfgKeyTheme)
	return choices(post{ID: "more-theme", Action: a.path(configPath), Hidden: []hiddenField{{Name: fieldKey, Value: cfgKeyTheme}}},
		set.Label, fieldValue, set.Choices, configText(set, cfg)).Choice
}

// configText is a config.toml setting's current value as its dialog opens.
func configText(set configSetting, cfg configfile.Config) string {
	return fmt.Sprint(configRaw(set, cfg))
}

// configValue is a typed value as config.toml holds it. A refused value names how to fix it
// and writes nothing.
func configValue(set configSetting, text string) (any, error) {
	if set.alert != nil {
		for _, c := range alertChoices {
			if text == c.Value {
				return text, nil
			}
		}
		return nil, errors.New("Choose a reminder time")
	}
	switch set.Key {
	case cfgKeyFollowUp:
		n, err := strconv.Atoi(text)
		if err != nil || n < configfile.MinFollowUpDays || n > configfile.MaxFollowUpDays {
			return nil, fmt.Errorf("Enter whole days, %d to %d", configfile.MinFollowUpDays, configfile.MaxFollowUpDays)
		}
		return n, nil
	case cfgKeyTextSize:
		n, err := strconv.Atoi(text)
		if err != nil || (n != configfile.TextSizeNormal && n != configfile.TextSizeLarge) {
			return nil, fmt.Errorf("Text size must be %d or %d", configfile.TextSizeNormal, configfile.TextSizeLarge)
		}
		return n, nil
	case cfgKeyTheme:
		switch text {
		case configfile.ThemeSystem, configfile.ThemeLight, configfile.ThemeDark:
			return text, nil
		}
		return nil, errors.New("Theme must be System, Light or Dark")
	case cfgKeyDensity:
		switch text {
		case "true":
			return true, nil
		case "false":
			return false, nil
		}
		return nil, errors.New("List spacing must be Compact or Comfortable")
	}
	return text, nil
}

// configRaw is a config.toml setting's value as Load holds it, for an undo.
func configRaw(set configSetting, cfg configfile.Config) any {
	if set.alert != nil {
		if v := set.alert(cfg); v != "" {
			return v
		}
		return valueOff
	}
	switch set.Key {
	case cfgKeyTheme:
		return cfg.Theme
	case cfgKeyTextSize:
		return cfg.TextSize
	case cfgKeyDensity:
		return cfg.CompactRows
	case cfgKeyFollowUp:
		return cfg.FollowUpDays
	case cfgKeyEditor:
		return cfg.Editor
	case cfgKeyDownloads:
		return cfg.Downloads
	}
	return ""
}

// configDisplay is a written config value as a message names it.
func configDisplay(set configSetting, value any) string {
	if len(set.Choices) > 0 {
		at := slices.IndexFunc(set.Choices, func(c choice) bool { return c.Value == fmt.Sprint(value) })
		if at < 0 {
			at = 0 // an unknown Theme, Text size or alert reads as its default, the first choice
		}
		return set.Choices[at].Label
	}
	if set.Key == cfgKeyFollowUp {
		return strconv.Itoa(value.(int)) + " " + daysUnit(value.(int))
	}
	return value.(string)
}

// followTheme has the native window follow a saved Appearance at once. The setting is
// already saved, so a host that cannot restyle the window must not fail the write; the page
// still draws the new theme.
func (a *app) followTheme(key string) {
	if cfg, err := a.machineConfig(); err == nil && key == cfgKeyTheme && a.host != nil {
		_ = a.host.SetAppearance(cfg.Theme)
	}
}

// saveConfig is POST /settings/config: one config.toml setting, from Settings or from the
// theme buttons under More. A refused value writes nothing.
func (a *app) saveConfig(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		set, ok := configSettingByKey(r.FormValue(fieldKey))
		if !ok {
			draw(w, t, "feedback", feedback{Message: noSuchSetting})
			return
		}
		// A config.toml that does not parse must be fixed by hand before Settings writes to it.
		was, err := a.machineConfig()
		if err != nil {
			draw(w, t, "feedback", feedback{Message: configProblemText(err)})
			return
		}
		id, now := configID(set.Key), configText(set, was)
		if overtaken(r, now) {
			refuseOvertaken(w, t, post{ID: id}, now, now)
			return
		}
		text := strings.TrimSpace(r.FormValue(fieldValue))
		value, err := configValue(set, text)
		var back func() error
		if err == nil {
			back, _, err = a.changeConfig(set.Key, value)
		}
		if err != nil {
			refuse(w, t, id, err)
			return
		}
		prior := configRaw(set, was)
		done := saved{ID: id, Message: "Saved · " + set.Label + ": " + configDisplay(set, value),
			Undo: set.Label + " back to " + cmp.Or(configDisplay(set, prior), "the default"), Back: back}
		if text == "" {
			done.Message = "Cleared " + set.Label + ": the default applies"
		}
		if set.Page == pageAppearance {
			a.sendAppearance(w)
		}
		a.answerSaved(w, r, t, settingsView{Page: set.Page}, done)
		if set.Key == cfgKeyTheme {
			draw(w, t, "theme-swap", a.themeChoice())
		}
		a.hub.broadcast(fullRefresh)
	}
}

// changeConfig sets one config.toml key and returns its Undo, nil when the file already said
// so, and what the file held for the key. Undo follows the rule of every other setting
// (store.Revert), for what the file itself holds: a value Load would read the same, or a key
// taken out, is a change.
func (a *app) changeConfig(key string, value any) (back func() error, held any, err error) {
	saved, err := configfile.Edit(a.configFile(), func(map[string]any) (map[string]any, error) {
		return map[string]any{key: value}, nil
	})
	if err != nil {
		return nil, nil, brokenConfig(err)
	}
	a.workspace.NoteSettingsPrivacy(saved.Exposed)
	a.followTheme(key)
	// Only this key counts: a nan elsewhere in the file never equals itself.
	only := func(values map[string]any) map[string]any {
		out := maps.Clone(values)
		maps.DeleteFunc(out, func(other string, _ any) bool { return other != key })
		return out
	}
	was, left := only(saved.Was), only(saved.Left)
	if reflect.DeepEqual(was, left) {
		return nil, was[key], nil
	}
	return func() error {
		saved, err := configfile.Edit(a.configFile(), func(now map[string]any) (map[string]any, error) {
			next, ok := store.Revert(was, left, only(now))
			if !ok {
				return nil, store.UndoRefused(staleSetting)
			}
			return map[string]any{key: next[key]}, nil
		})
		if err == nil {
			a.workspace.NoteSettingsPrivacy(saved.Exposed)
			a.followTheme(key)
		}
		return brokenConfig(err)
	}, was[key], nil
}

// brokenConfig has a config.toml that cannot be read say how to repair it.
func brokenConfig(err error) error {
	if fe := (*configfile.FileError)(nil); errors.As(err, &fe) {
		return errors.New(configProblemText(err))
	}
	return err
}

// sendAppearance has the page that sent a request restyle itself where it is, so a new theme
// or text size takes nothing away from what is being typed (shell.js). Call it before
// anything is drawn: it is a header.
func (a *app) sendAppearance(w http.ResponseWriter) {
	event, _ := json.Marshal(map[string]any{"rolecall:appearance": map[string]string{"root": a.rootClass()}})
	w.Header().Set("HX-Trigger", string(event))
}
