package screens

import (
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"strconv"
	"strings"

	configfile "github.com/lukebrown14-code/rolecall/internal/config"
)

// configSetting is one editable config.toml row: its key, its label, the Settings group it
// answers with, and how its dialog edits it.
type configSetting struct {
	alert             func(configfile.Config) string
	Key, Label, Group string
	Choices           []choice // a select when set, else a text or number field
	Kind              inputKind
	Placeholder, Hint string
}

const (
	labelOff = "Off"
	valueOff = "off"
)

var alertChoices = []choice{
	{Value: valueOff, Label: labelOff}, {Value: "0", Label: "At the time"}, {Value: "15", Label: "15 minutes before"}, {Value: "60", Label: "1 hour before"}, {Value: "1440", Label: "1 day before"},
}
var configSettings = []configSetting{
	{Key: "deadline_alert", Label: "Deadline alerts", Group: groupTracking, Choices: alertChoices, alert: func(c configfile.Config) string { return c.DeadlineAlert }},
	{Key: "follow_up_alert", Label: "Follow-up alerts", Group: groupTracking, Choices: alertChoices, alert: func(c configfile.Config) string { return c.FollowUpAlert }},
	{Key: "interview_alert", Label: "Interview alerts", Group: groupTracking, Choices: alertChoices, alert: func(c configfile.Config) string { return c.InterviewAlert }},
	{Key: "assessment_alert", Label: "Assessment alerts", Group: groupTracking, Choices: alertChoices, alert: func(c configfile.Config) string { return c.AssessmentAlert }},

	{Key: cfgKeyTheme, Label: labelTheme, Group: groupAppearance, Choices: []choice{
		{Value: configfile.ThemeSystem, Label: "System"},
		{Value: configfile.ThemeLight, Label: "Light"},
		{Value: configfile.ThemeDark, Label: "Dark"},
	}},
	{Key: cfgKeyTextSize, Label: labelTextSize, Group: groupAppearance, Choices: []choice{
		{Value: strconv.Itoa(configfile.TextSizeNormal), Label: "100%"},
		{Value: strconv.Itoa(configfile.TextSizeLarge), Label: "120%"},
	}},
	{Key: cfgKeyDensity, Label: labelDensity, Group: groupAppearance, Choices: []choice{
		{Value: "true", Label: "Compact"},
		{Value: "false", Label: "Comfortable"},
	}},
	{Key: cfgKeyFollowUp, Label: labelFollowUp, Group: groupTracking, Kind: kindNumber, Placeholder: "14",
		Hint: fmt.Sprintf("whole days, %d to %d", configfile.MinFollowUpDays, configfile.MaxFollowUpDays)},
	{Key: cfgKeyEditor, Label: labelEditor, Group: groupMachine, Placeholder: "nvim, code --wait"},
	{Key: cfgKeyDownloads, Label: labelDownloads, Group: groupMachine, Placeholder: "~/Downloads"},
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

// configLabel is a config key's row label.
func configLabel(key string) string {
	if s, ok := configSettingByKey(key); ok {
		return s.Label
	}
	return key
}

// configHref is a config row's Edit address.
func (a *app) configHref(key string) string {
	return a.path("/settings/config") + "?key=" + urlQueryEscape(key)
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
		return nil, errors.New("List density must be Compact or Comfortable")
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
	if set.alert != nil {
		for _, c := range alertChoices {
			if value == c.Value {
				return c.Label
			}
		}
		return labelOff
	}
	switch set.Key {
	case cfgKeyTheme:
		return themeLabel(value.(string))
	case cfgKeyTextSize:
		return textSizeLabel(value.(int))
	case cfgKeyDensity:
		return densityLabel(value.(bool))
	case cfgKeyFollowUp:
		return strconv.Itoa(value.(int)) + " " + daysUnit(value.(int))
	}
	return value.(string)
}

// writeConfig sets one key through config.toml's own writer, which keeps comments and every
// key rolecall does not know.
func (a *app) writeConfig(key string, value any) error {
	path := configFileName
	if a.machine != nil && a.machine.Path != "" {
		path = a.machine.Path
	}
	if err := configfile.Patch(path, key, value); err != nil {
		return err
	}
	// The native window follows the Appearance setting at once. The setting is already
	// saved, so a host that cannot restyle the window must not fail the write; the page
	// still draws the new theme.
	if theme, ok := value.(string); ok && key == cfgKeyTheme && a.host != nil {
		_ = a.host.SetAppearance(theme)
	}
	return nil
}

// configForm is one config.toml row's dialog.
func (a *app) configForm(set configSetting, value, errMsg, conflict string) settingsForm {
	form := settingsForm{Title: "Edit " + set.Label, Action: a.path("/settings/config"),
		Hidden: []hiddenField{{Name: fieldKey, Value: set.Key}}, Actions: dialogActions{Commit: "Save " + set.Label}, Conflict: conflict}
	if len(set.Choices) > 0 {
		box := selectBox{ID: fieldValue, Name: fieldValue, Label: set.Label, Options: set.Choices, Selected: value, Focus: set.Key == cfgKeyTheme}
		if errMsg != "" {
			box.Error = errMsg
		}
		form.Selects = []selectBox{box}
		return form
	}
	f := field{ID: fieldValue, Name: fieldValue, Label: set.Label, Value: value, Kind: set.Kind, Placeholder: set.Placeholder, Hint: set.Hint}
	if errMsg != "" {
		f.Error, f.Hint = errMsg, ""
	}
	form.Fields = []field{f}
	return form
}

// configHandler serves GET /settings/config?key=….
func (a *app) configHandler(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		set, ok := configSettingByKey(r.URL.Query().Get(fieldKey))
		if !ok {
			http.Error(w, "There is no such setting.", http.StatusNotFound)
			return
		}
		cfg, err := a.machineConfig()
		if err != nil {
			draw(w, t, "feedback", feedback{Message: configProblemText(err)})
			return
		}
		draw(w, t, "settings-form", a.configForm(set, configText(set, cfg), "", ""))
	}
}

// saveConfig is POST /settings/config: one config.toml row. A refused value keeps what was
// typed and says how to fix it. An Appearance save reloads the page, so the root element's
// theme, text size and density change at once; every other save refreshes the group.
func (a *app) saveConfig(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		set, ok := configSettingByKey(r.FormValue(fieldKey))
		if !ok {
			draw(w, t, "feedback", feedback{Message: "There is no such setting."})
			return
		}
		text := strings.TrimSpace(r.FormValue(fieldValue))
		value, err := configValue(set, text)
		if err != nil {
			draw(w, t, "settings-form", a.configForm(set, text, err.Error(), ""))
			return
		}
		// A config.toml that does not parse must be fixed by hand before Settings writes to it.
		was, err := a.machineConfig()
		if err != nil {
			draw(w, t, "feedback", feedback{Message: configProblemText(err)})
			return
		}
		prior := configRaw(set, was)
		if err := a.writeConfig(set.Key, value); err != nil {
			a.answerSettings(w, t, set.Group, feedback{Message: err.Error()})
			return
		}
		a.undoLog.record(set.Label+" back to "+configDisplay(set, prior), a.undoConfig(set.Key, prior))
		msg := "Saved " + set.Label + ": " + configDisplay(set, value)
		if text == "" {
			msg = "Cleared " + set.Label + ": the default applies"
		}
		if set.Group == groupAppearance {
			a.answerReload(w)
			return
		}
		a.answerSettings(w, t, set.Group, feedback{Message: msg})
	}
}

// undoConfig puts a config.toml setting back as it was.
func (a *app) undoConfig(key string, value any) func() error {
	return func() error { return a.writeConfig(key, value) }
}

// answerReload answers a write that changes how every page draws: it tells every other tab
// to re-read, and reloads the page that saved so the root element changes at once, with no
// flash of the wrong theme.
func (a *app) answerReload(w http.ResponseWriter) {
	a.hub.broadcast(fullRefresh)
	w.Header().Set("HX-Refresh", "true")
	w.WriteHeader(http.StatusNoContent)
}
