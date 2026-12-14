package ui

import (
	tea "charm.land/bubbletea/v2"
	"github.com/lukebrown14-code/rolecall/internal/app"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/ui/settings"
)

// Screens, numbered 1-6.
const (
	screenLeads    = string(app.Leads)
	screenDraft    = string(app.Drafts)
	screenPipeline = string(app.Pipeline)
	screenStats    = "Stats"
	screenProfile  = "Profile"
	screenSettings = "Settings"
)

// profileScreen is the Profile's index in screenDefs.
const profileScreen = 4

// settingsScreen is the Settings' index in screenDefs.
const settingsScreen = 5

// Tables: the views within a screen (app's views).
const (
	tableLeads        = string(app.ViewLeads)
	tableDismissed    = string(app.ViewDismissed)
	tableFiltered     = string(app.ViewFiltered)
	tableDraft        = string(app.ViewDrafts)
	tableDeadlines    = string(app.ViewDeadlines)
	tableApplied      = string(app.ViewApplied)
	tableInterviewing = string(app.ViewInterviewing)
	tableOffer        = string(app.ViewOffer)
	tableClosed       = string(app.ViewClosed)
)

// A screen declares itself: its name, the views within it, whether it has Application
// tables, and — when it has none — the view, keys and help it owns instead, plus the
// refresh it runs when the Owner switches to it. A new screen joins here rather than
// adding a check to the shared layout.
type screenDef struct {
	name      string
	tables    []string
	hasTables bool
	render    func(model, pal) string
	key       func(model, tea.KeyPressMsg) (tea.Model, tea.Cmd)
	help      func(model) []helpKey
	enter     func(model) model
}

// screenDefs is the screens in key order. Stats reports on Applications and Profile
// reads the Owner's fact set rather than listing Applications, so neither has tables
// and each brings its own view. It is filled in init so the handlers can be declared
// beside the screen without an initialisation cycle.
var screenDefs []screenDef

func init() {
	screenDefs = []screenDef{
		{name: screenLeads, tables: tableNames(app.Leads), hasTables: true},
		{name: screenDraft, tables: tableNames(app.Drafts), hasTables: true},
		{name: screenPipeline, tables: tableNames(app.Pipeline), hasTables: true},
		{name: screenStats, hasTables: false, render: model.statsView, key: model.statsKey, help: model.statsHelpKeys},
		{name: screenProfile, hasTables: false, render: model.profileView, key: model.profileKey, help: model.profileHelpKeys, enter: model.loadProfile},
		{name: screenSettings, hasTables: false, render: model.settingsView, key: model.settingsKey, help: model.settingsHelpKeys},
	}
}

// screenKey switches screens on 1-6. It lives here rather than in each screen's key
// handler so table, Stats and Profile screens all accept the same digits.
func (m model) screenKey(k tea.KeyPressMsg) (model, bool) {
	key := k.String()
	if !isScreenKey(key) {
		return m, false
	}
	target := int(key[0] - '1')
	if target == settingsScreen && m.screen != settingsScreen {
		// Settings reached with 6 returns on Esc too, as it does when opened with ",".
		// While the welcome asks for an Editor, 6 lands on the Editor row.
		if m.welcoming() && m.setupPending(key) {
			return m.openSettingsAt(settings.LabelEditor), true
		}
		return m.openSettings(), true
	}
	m.screen, m.table, m.cursor = target, 0, 0
	m.back = nil
	// Switching screens leaves any open detail behind, so its keys cannot shadow the
	// new screen's.
	m.detail = nil
	if enter := screenDefs[m.screen].enter; enter != nil {
		m = enter(m)
	}
	if m.screen == settingsScreen {
		m = m.loadSettings()
	}
	return m, true
}

// isScreenKey reports whether key is one of the screen digits, 1 to the last screen.
func isScreenKey(key string) bool {
	last := byte('0') + byte(len(screenDefs))
	return len(key) == 1 && key[0] >= '1' && key[0] <= last
}

// views returns the views within the active screen.
func (m model) views() []string { return screenDefs[m.screen].tables }

// hasTables reports whether the active screen holds Application rows. Screens without
// them have no rows and no view row, and handle their own keys.
func (m model) hasTables() bool { return screenDefs[m.screen].hasTables }

// tableNames is a list screen's views as table names.
func tableNames(screen app.Screen) []string {
	var names []string
	for _, v := range app.Views(screen) {
		names = append(names, string(v))
	}
	return names
}

// appLocation is the screen and table an Application is listed in (app.Location).
func appLocation(a store.Application) (screen, table string) {
	s, v := app.Location(a)
	return string(s), string(v)
}

// StatusLocation maps an Application Status to its screen and table.
func StatusLocation(status string) (screen, table string) {
	s, v := app.StatusLocation(status)
	return string(s), string(v)
}
