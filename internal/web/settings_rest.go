package web

import (
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"slices"
	"strconv"
	"strings"

	core "github.com/lukebrown14-code/rolecall/internal/app"
	configfile "github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// The four Settings groups the first half left: Appearance, Documents, Tracking and This
// machine. Appearance, This machine and Follow-up due after are config.toml; Documents and
// Tracks are workspace.json. Nothing here builds a document, opens a Harness or writes a
// file directly: every Workspace write goes through internal/store, every config.toml write
// through internal/config's Patch, and every undo through the shared undo holder.

// Machine is this computer's config.toml as the Settings screen shows and changes it:
// where the file is, and how to read it afresh. serve passes config.Path(home); a test
// passes its own config dir. Read's Config is the same one config.Load returns, so a value
// no page can use is already replaced by its default and reported in Warnings.
type Machine struct {
	Path string
	Read func() (configfile.Config, error)
}

// configFileName is what the rail and the rows call this computer's settings file.
const configFileName = "config.toml"

// The config.toml keys the Appearance, Tracking and This machine rows edit.
const (
	cfgKeyTheme     = "theme"
	cfgKeyTextSize  = "text_size"
	cfgKeyDensity   = "compact_rows"
	cfgKeyFollowUp  = "follow_up_days"
	cfgKeyEditor    = "editor"
	cfgKeyDownloads = "downloads"
)

// The row labels the design shows.
const (
	labelTheme           = "Theme"
	labelTextSize        = "Text size"
	labelDensity         = "List density"
	labelFollowUp        = "Follow-up due after"
	labelWorkspace       = "Workspace"
	labelEditor          = "Editor"
	labelDownloads       = "Downloads"
	labelAddTrack        = "+ add a Track"
	labelSwitchWorkspace = "Switch Workspace…"

	settingsWorkspaceSwitchPath = "/settings/workspace/switch"
	pickSwitchWorkspaceTitle    = "Switch Workspace"
)

// configCouldNotReload is the heading for a config.toml this build cannot read, as
// Settings words it.
const configCouldNotReload = "Settings could not reload"

// The hidden field names and repeated words these groups use.
const (
	fieldKey     = "key"
	fieldOld     = "old"
	unitDays     = "days"
	notSuchTrack = "There is no such Track."
)

// machineConfig reads config.toml afresh, or the defaults when serve was given no machine.
func (a *app) machineConfig() (configfile.Config, error) {
	if a.machine == nil || a.machine.Read == nil {
		return configfile.Config{Theme: configfile.ThemeSystem, TextSize: configfile.TextSizeNormal}, nil
	}
	cfg, err := a.machine.Read()
	if errors.Is(err, configfile.ErrNoWorkspace) && a.workspace != nil {
		if cfg.Workspace == "" {
			cfg.Workspace = a.workspace.Root()
		}
		return cfg, nil
	}
	return cfg, err
}

// liveFollowUpDays is the Follow-up period config.toml holds now, or 0 when serve was given
// no machine or the file cannot be read.
func (a *app) liveFollowUpDays() int {
	if a.machine == nil || a.machine.Read == nil {
		return 0
	}
	cfg, err := a.machine.Read()
	if err != nil {
		return 0
	}
	return cfg.FollowUpDays
}

// rootClass is the theme, text size and density the root element carries, from
// config.toml. A file that cannot be read draws the defaults.
func (a *app) rootClass() string {
	cfg, err := a.machineConfig()
	if err != nil {
		return ""
	}
	return rootClassOf(cfg)
}

// rootClassOf is the class list: dark or light (system draws neither), large for 120%, and
// dense for compact rows.
func rootClassOf(cfg configfile.Config) string {
	var parts []string
	switch cfg.Theme {
	case configfile.ThemeDark:
		parts = append(parts, "dark")
	case configfile.ThemeLight:
		parts = append(parts, "light")
	}
	if cfg.TextSize == configfile.TextSizeLarge {
		parts = append(parts, "large")
	}
	if cfg.CompactRows {
		parts = append(parts, "dense")
	}
	return strings.Join(parts, " ")
}

// configProblem is config.toml's load error as Settings shows it: the file and line, never
// its contents. nil while the file reads.
func (a *app) configProblem() *errorState {
	_, err := a.machineConfig()
	if err == nil {
		return nil
	}
	var fe *configfile.FileError
	if errors.As(err, &fe) {
		return &errorState{Heading: configCouldNotReload, Problem: fe.Reason, File: fe.Path, Line: fe.Line,
			Edit: a.settingsFileButton(editKindConfig, configFileName, fe.Line)}
	}
	path := configFileName
	if a.machine != nil && a.machine.Path != "" {
		path = a.machine.Path
	}
	return &errorState{Heading: configCouldNotReload, Problem: err.Error(), File: path,
		Edit: a.settingsFileButton(editKindConfig, configFileName, 0)}
}

// configProblemText is a config.toml error on a row that still draws, such as Tracking's
// Follow-up due after while the Tracks above it are usable.
func configProblemText(err error) string {
	var fe *configfile.FileError
	if errors.As(err, &fe) {
		if where := fe.Where(); where != "" {
			return configFileName + " " + where + ": " + fe.Reason
		}
		return configFileName + ": " + fe.Reason
	}
	return err.Error()
}

// configWarning is config.toml's warning for one key, or "". Load clamps an unusable value
// into range and remembers it here, so the row says what the file had.
func configWarning(cfg configfile.Config, key string) string {
	for _, w := range cfg.Warnings {
		if w.Key == key {
			return w.Text
		}
	}
	return ""
}

// restSettings builds the rows of the four groups the first half left.
func (a *app) restSettings(page *settingsPage, ws store.WorkspaceSettings) {
	switch page.Group {
	case groupAppearance:
		if problem := a.configProblem(); problem != nil {
			page.Error = problem
			return
		}
		page.Rows = a.appearanceRows()
	case groupDocuments:
		page.Rows = a.gateRows(ws)
	case groupTracking:
		a.trackingSettings(page, ws)
	case groupMachine:
		a.machineSettings(page)
	}
}

// settingOrigin is where a value comes from: the file that holds it, else "default".
func settingOrigin(file string, set bool) string {
	if set {
		return file
	}
	return "default"
}

// sourceLabel is a config source as the Owner reads it: config.toml, $VISUAL, $EDITOR,
// $ROLECALL_PLUGIN or default.
func sourceLabel(src string) string {
	switch src {
	case configfile.SourceConfig, configfile.SourceVisual, configfile.SourceEditor, configfile.SourcePlugin, configfile.SourceDefault:
		return src
	}
	return configFileName
}

// Appearance

// appearanceRows are Theme, Text size and List density, each in effect now.
func (a *app) appearanceRows() []settingRow {
	cfg, _ := a.machineConfig()
	row := func(key, value string, set bool) settingRow {
		return settingRow{Label: configLabel(key), Value: value, Origin: settingOrigin(configFileName, set),
			Warning: configWarning(cfg, key), Actions: []rowAction{a.editAction(a.configHref(key))}}
	}
	return []settingRow{
		row(cfgKeyTheme, themeLabel(cfg.Theme), cfg.ThemeSource == configfile.SourceConfig),
		row(cfgKeyTextSize, textSizeLabel(cfg.TextSize), cfg.TextSizeSource == configfile.SourceConfig),
		row(cfgKeyDensity, densityLabel(cfg.CompactRows), cfg.CompactRowsSource == configfile.SourceConfig),
	}
}

// themeLabel is the Theme value as the row and its select read.
func themeLabel(theme string) string {
	switch theme {
	case configfile.ThemeLight:
		return "Light"
	case configfile.ThemeDark:
		return "Dark"
	}
	return "System"
}

// textSizeLabel is the Text size value as the row reads.
func textSizeLabel(size int) string {
	if size == configfile.TextSizeLarge {
		return "120%"
	}
	return "100%"
}

// densityLabel is List density as the row reads, from compact_rows.
func densityLabel(compact bool) string {
	if compact {
		return "Compact"
	}
	return "Comfortable"
}

// Documents

// gateSetting is one Documents row: its workspace.json key, its label and the unit it
// counts.
type gateSetting struct{ Key, Label, Unit string }

// gateSettings lists the Build targets and limits shown in Documents Settings.
var gateSettings = []gateSetting{
	{store.GateResumePages, "Resume page target", "pages"},
	{store.GateLetterCap, "Cover letter maximum", "words"},
	{store.GateLetterMin, "Cover letter minimum", "words"},
	{store.GateSkillsMin, "Key Skills minimum", "skills"},
	{store.GateSkillsMax, "Key Skills maximum", "skills"},
}

// findGate is the gate a workspace.json key names.
func findGate(key string) (gateSetting, bool) {
	for _, g := range gateSettings {
		if g.Key == key {
			return g, true
		}
	}
	return gateSetting{}, false
}

// gateNumber is a gate's current value.
func gateNumber(ws store.WorkspaceSettings, key string) int {
	switch key {
	case store.GateResumePages:
		return ws.ResumePageTarget
	case store.GateLetterCap:
		return ws.LetterWordCap
	case store.GateLetterMin:
		return ws.LetterWordMin
	case store.GateSkillsMin:
		return ws.KeySkillsMin
	}
	return ws.KeySkillsMax
}

// gateRange is the bound the other gate of the pair sets, as its form shows it.
func gateRange(ws store.WorkspaceSettings, key string) string {
	switch key {
	case store.GateResumePages:
		return "1 to 10 pages. Longer Resumes trigger a warning."
	case store.GateLetterCap:
		return fmt.Sprintf("above the minimum, %d", ws.LetterWordMin)
	case store.GateLetterMin:
		return fmt.Sprintf("below the maximum, %d", ws.LetterWordCap)
	case store.GateSkillsMin:
		return fmt.Sprintf("at most the maximum, %d", ws.KeySkillsMax)
	}
	return fmt.Sprintf("at least the minimum, %d", ws.KeySkillsMin)
}

// gateRows are the Documents rows with their current values and where they come from.
func (a *app) gateRows(ws store.WorkspaceSettings) []settingRow {
	rows := make([]settingRow, len(gateSettings))
	for i, g := range gateSettings {
		rows[i] = settingRow{Label: g.Label, Value: strconv.Itoa(gateNumber(ws, g.Key)), Unit: g.Unit,
			Origin: originOf(ws.Set[g.Key]), Actions: []rowAction{a.editAction(a.path("/settings/gate") + "?key=" + urlQueryEscape(g.Key))}}
	}
	return rows
}

// gateForm is one Documents row's dialog, showing the bound its pair sets.
func (a *app) gateForm(ws store.WorkspaceSettings, g gateSetting, value string, rev store.Revision, errMsg, conflict string) settingsForm {
	f := field{ID: fieldValue, Name: fieldValue, Label: g.Label, Value: value, Kind: kindNumber, Hint: gateRange(ws, g.Key)}
	if errMsg != "" {
		f.Error, f.Hint = errMsg, ""
	}
	return settingsForm{
		Title: "Edit " + g.Label, Action: a.path("/settings/gate"),
		Fields:   []field{f},
		Hidden:   []hiddenField{{Name: fieldKey, Value: g.Key}, {Name: hiddenRevision, Value: string(rev)}},
		Actions:  dialogActions{Commit: "Save " + g.Label},
		Conflict: conflict,
	}
}

// gateHandler serves GET /settings/gate?key=….
func (a *app) gateHandler(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		g, ok := findGate(r.URL.Query().Get(fieldKey))
		if !ok {
			http.Error(w, "There is no such document gate.", http.StatusNotFound)
			return
		}
		ws, rev, err := a.workspace.SettingsRevision()
		if err != nil || ws.Err != nil {
			a.formError(w, t, err, ws.Err)
			return
		}
		draw(w, t, "settings-form", a.gateForm(ws, g, strconv.Itoa(gateNumber(ws, g.Key)), rev, "", ""))
	}
}

// saveGate is POST /settings/gate: one Build gate, from its typed number. A refused value
// keeps what was typed and says how to fix it, and writes nothing.
func (a *app) saveGate(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		g, ok := findGate(r.FormValue(fieldKey))
		if !ok {
			draw(w, t, "feedback", feedback{Message: "There is no such document gate."})
			return
		}
		ws, err := a.workspace.Settings()
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		if ws.Err != nil {
			a.formError(w, t, nil, ws.Err)
			return
		}
		rev, err := a.settingsRevision(r)
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		typed := strings.TrimSpace(r.FormValue(fieldValue))
		was := strconv.Itoa(gateNumber(ws, g.Key))
		if err := a.workspace.Expect(rev).SetGate(g.Key, typed); err != nil {
			conflict := ""
			if err == store.ErrWorkspaceChanged {
				if now, e := a.workspace.Settings(); e == nil {
					conflict = conflictText(g.Label, strconv.Itoa(gateNumber(now, g.Key)))
				}
			}
			now, _, _ := a.workspace.SettingsRevision()
			draw(w, t, "settings-form", a.gateForm(now, g, typed, rev, err.Error(), conflict))
			return
		}
		n, _ := strconv.Atoi(typed)
		a.answerSettings(w, t, groupDocuments, feedback{
			Message: fmt.Sprintf("Saved %s: %d %s", g.Label, n, g.Unit),
			Undo:    a.undoLog.record(fmt.Sprintf("%s back to %s %s", g.Label, was, g.Unit), a.undoGate(g.Key, was))})
	}
}

// undoGate puts a Build gate back as it was, through the same store write.
func (a *app) undoGate(key, was string) func() error {
	return func() error {
		rev, err := a.workspace.WorkspaceRevision()
		if err != nil {
			return err
		}
		return a.workspace.Expect(rev).SetGate(key, was)
	}
}

// Tracking

// trackingSettings lists the Tracks, the ones only Applications name, then Follow-up due
// after. A config.toml that cannot be read still shows the Tracks, with the reason on the
// Follow-up row.
func (a *app) trackingSettings(page *settingsPage, ws store.WorkspaceSettings) {
	counts, _ := a.workspace.TrackUseAll()
	apps, _ := a.applications(false)
	paused, err := a.workspace.PausedTracks()
	if err != nil {
		page.Error = &errorState{Heading: "Tracks unavailable", Reason: err.Error()}
		return
	}
	var roles []store.TargetRole
	if a.workspace.ManagesTrackDiscovery() {
		roles, err = a.workspace.TargetRoles()
		if err != nil {
			page.Error = &errorState{Heading: "Roles unavailable", Reason: err.Error()}
			return
		}
	}
	rows := a.trackRows(ws.Tracks, counts, apps, paused, roles)
	// The Add button draws among the rows, before the Reminders heading, as the design has it.
	rows = append(rows, settingRow{Add: true, Actions: []rowAction{{Label: labelAddTrack, Href: a.path("/settings/track/new")}}})
	rows = append(rows, a.followUpRow())
	if cfg, err := a.machineConfig(); err == nil {
		for _, set := range configSettings {
			if set.alert != nil {
				rows = append(rows, settingRow{Label: set.Label, Value: configDisplay(set, configText(set, cfg)), Actions: []rowAction{a.editAction(a.configHref(set.Key))}})
			}
		}
	}
	page.Rows = rows
	if len(ws.Tracks) == 0 && len(offListTracks(ws.Tracks, counts)) == 0 {
		page.Empty = "No Tracks yet. A Track groups related roles, such as Data or Platform; Leads and Applications each belong to one."
	}
}

// trackRows are one row per Track with its actions, then the Tracks only Applications name.
func (a *app) trackRows(tracks []string, counts map[string]int, apps []store.Application, paused map[string]bool, roles []store.TargetRole) []settingRow {
	rows := make([]settingRow, 0, len(tracks)+1)
	for i, t := range tracks {
		actions := []rowAction{a.trackRenameAction(t)}
		var more []rowAction
		if i > 0 {
			actions = append(actions, a.trackMoveAction(t))
		}
		remove := a.trackRemoveAction(t, counts[t] > 0)
		value := plural(counts[t], "application", "applications") + trackBreakdown(t, counts[t], apps)
		if paused != nil && a.workspace.ManagesTrackDiscovery() {
			label := "Pause search"
			if paused[t] {
				label = "Resume search"
				value += " · Paused"
			}
			actions = append(actions, rowAction{Label: label, Post: true, Field: fieldName, Value: t,
				Href: a.path("/settings/track/state") + "?paused=" + strconv.FormatBool(!paused[t])})
			for _, category := range searchPreferenceCategories {
				more = append(more, a.searchPreferenceAction(t, category.Key, category.Label))
			}
			roleURL := a.path(trackRolePath) + "?name=" + urlQueryEscape(t)
			more = append(more, rowAction{Label: "Add role", Href: roleURL},
				rowAction{Label: "Edit positioning", Href: a.path(trackPositioningPath) + "?name=" + urlQueryEscape(t)})
			for _, role := range roles {
				if role.Track == t && len(role.Titles) > 0 {
					more = append(more, rowAction{Label: "Edit " + role.Titles[0], Href: roleURL + "&" + roleIDField + "=" + urlQueryEscape(role.ID)})
				}
			}
		}
		rows = append(rows, settingRow{Label: t, Value: value, Actions: actions, MoreActions: more, Remove: &remove})
	}
	for _, t := range offListTracks(tracks, counts) {
		rows = append(rows, settingRow{Label: t, Value: plural(counts[t], "application", "applications") + " · not listed",
			Detail:  "Applications use this Track, but " + settingsFileName + " does not list it.",
			Actions: []rowAction{{Label: "Add to Tracks", Href: a.path("/settings/track/adopt"), Post: true, Field: fieldName, Value: t}}})
	}
	return rows
}

// offListTracks are the Tracks Applications use that workspace.json does not list, in name
// order. A Track with no Application at all is not one: there is no name to add.
func offListTracks(tracks []string, counts map[string]int) []string {
	var out []string
	for t, n := range counts {
		if t != "" && n > 0 && !slices.Contains(tracks, t) {
			out = append(out, t)
		}
	}
	slices.Sort(out)
	return out
}

// followUpRow is the config.toml Follow-up period as the Tracking group shows it.
func (a *app) followUpRow() settingRow {
	cfg, err := a.machineConfig()
	row := settingRow{Label: labelFollowUp, Section: "Reminders"}
	switch {
	case err != nil:
		row.Value = notSet
		row.Warning = configProblemText(err)
	default:
		row.Value = strconv.Itoa(cfg.FollowUpDays)
		row.Unit = daysUnit(cfg.FollowUpDays)
		row.Origin = settingOrigin(configFileName, cfg.FollowUpDaysSource == configfile.SourceConfig)
		row.Warning = configWarning(cfg, cfgKeyFollowUp)
		row.Actions = []rowAction{a.editAction(a.configHref(cfgKeyFollowUp))}
	}
	return row
}

// daysUnit is "day" for one, "days" otherwise.
func daysUnit(n int) string {
	if n == 1 {
		return "day"
	}
	return unitDays
}

// trackRenameAction opens a Track's rename dialog.
func (a *app) trackRenameAction(name string) rowAction {
	return rowAction{Label: "Rename", Href: a.path("/settings/track/rename") + "?" + fieldName + "=" + urlQueryEscape(name)}
}

// trackMoveAction moves a Track one place up, so the list can be reordered.
func (a *app) trackMoveAction(name string) rowAction {
	return rowAction{Label: "Move up", Href: a.path("/settings/track/move"), Post: true, Field: fieldName, Value: name}
}

// labelRemove is the row action that takes a Track or a Source away.
const labelRemove = "Remove"

// trackRemoveAction takes a Track off the list. A Track Applications still carry cannot go,
// so its Remove opens the Track in use dialog instead of posting.
func (a *app) trackRemoveAction(name string, inUse bool) rowAction {
	if inUse {
		return rowAction{Label: labelRemove, Href: a.path("/settings/track/in-use") + "?" + fieldName + "=" + urlQueryEscape(name)}
	}
	return rowAction{Label: labelRemove, Href: a.path("/settings/track/remove"), Post: true, Field: fieldName, Value: name}
}

// trackBreakdown is how a Track's count adds up, so the number matches the lists and the
// rename dialog: " · 9 active · 2 closed · 2 dismissed · 1 unreadable". Closed is Rejected
// or Withdrawn, as the Pipeline screen's Closed view holds them; an unreadable meta.yml is
// counted by its raw Track. Applications the lists do not hold (archived) stay in active,
// as the use count has them. "" while nothing is known of the Track.
func trackBreakdown(track string, use int, apps []store.Application) string {
	closed, dismissed, unreadable := 0, 0, 0
	for _, x := range apps {
		if x.Track != track {
			continue
		}
		switch {
		case x.Malformed != nil:
			unreadable++
		case x.Status == store.StatusRejected, x.Status == store.StatusWithdrawn:
			closed++
		case x.Status == store.StatusDismissed:
			dismissed++
		}
	}
	closed = min(closed, use)
	dismissed = min(dismissed, use-closed)
	unreadable = min(unreadable, use-closed-dismissed)
	out := " · " + strconv.Itoa(use-closed-dismissed-unreadable) + " active"
	for _, part := range []struct {
		n     int
		label string
	}{{closed, "closed"}, {dismissed, "dismissed"}, {unreadable, "unreadable"}} {
		if part.n > 0 {
			out += " · " + strconv.Itoa(part.n) + " " + part.label
		}
	}
	return out
}

// trackInUseView is the dialog that says why a Track cannot be removed and where its
// Applications are.
type trackInUseView struct {
	Title, Text, Includes, ViewHref string
}

// trackShown is how many Applications the Track in use dialog names before "and n more".
const trackShown = 3

// trackInUseHandler serves GET /settings/track/in-use?name=…: the Track in use dialog, with
// the first Applications on the Track and a button that lists them all.
func (a *app) trackInUseHandler(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimSpace(r.URL.Query().Get(fieldName))
		ws, err := a.workspace.Settings()
		if err != nil || ws.Err != nil {
			a.formError(w, t, err, ws.Err)
			return
		}
		if !slices.Contains(ws.Tracks, name) {
			draw(w, t, "feedback", feedback{Message: notSuchTrack})
			return
		}
		use, err := a.workspace.TrackUse(name)
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		if use == 0 {
			draw(w, t, "feedback", feedback{Message: name + " is not used by any Application."})
			return
		}
		apps, _ := a.applications(false)
		draw(w, t, "settings-track-in-use", a.trackInUse(name, use, apps))
	}
}

// trackInUse words the Track in use dialog: "SWE · 14 applications including A, B and C",
// then what the lists do not show at first sight (Dismissed, unreadable, archived).
func (a *app) trackInUse(track string, use int, apps []store.Application) trackInUseView {
	var names []string
	listed, dismissed, unreadable := 0, 0, 0
	for _, x := range apps {
		if x.Track != track {
			continue
		}
		listed++
		switch {
		case x.Malformed != nil:
			unreadable++
			continue
		case x.Status == store.StatusDismissed:
			dismissed++
		}
		names = append(names, applicationName(x))
	}
	text := track + " · " + plural(use, "application", "applications")
	if shown := names[:min(len(names), trackShown)]; len(shown) > 0 {
		text += " including " + joinWords(shown)
		if more := use - len(shown); more > 0 {
			text += " and " + strconv.Itoa(more) + " more"
		}
	}
	var includes []string
	if dismissed > 0 {
		includes = append(includes, strconv.Itoa(dismissed)+" Dismissed")
	}
	if unreadable > 0 {
		includes = append(includes, strconv.Itoa(unreadable)+" unreadable")
	}
	if archived := use - listed; archived > 0 {
		includes = append(includes, strconv.Itoa(archived)+" archived")
	}
	view := trackInUseView{Title: "Track in use", Text: text + ". Move them to another Track before removing it.",
		ViewHref: a.address(searchScreen, listState{track: trackPrefix + track})}
	if len(includes) > 0 {
		view.Includes = "Includes " + strings.Join(includes, ", ") + "."
	}
	return view
}

// applicationName names an Application in a sentence: its company and title.
func applicationName(x store.Application) string {
	switch {
	case x.Company == "":
		return x.Title
	case x.Title == "":
		return x.Company
	}
	return x.Company + " · " + x.Title
}

// joinWords is a list as words: "A", "A and B", "A, B and C".
func joinWords(items []string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

// trackNameForm is the Add a Track and the refused Rename dialog: one Name field.
func (a *app) trackNameForm(title, action, value, errMsg string) settingsForm {
	f := field{ID: "track-name", Name: fieldName, Label: "Name", Value: value, Placeholder: "Data, Platform", Required: true}
	if errMsg != "" {
		f.Error = errMsg
	}
	return settingsForm{Title: title, Action: action, Fields: []field{f}, Actions: dialogActions{Commit: commitFor(action)}}
}

// commitFor is the commit button of a Track form.
func commitFor(action string) string {
	if strings.HasSuffix(action, "/rename") {
		return "Review rename"
	}
	return "Add Track"
}

// trackNewHandler serves GET /settings/track/new.
func (a *app) trackNewHandler(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		draw(w, t, "settings-form", a.trackNameForm("Add a Track", a.path("/settings/track/add"), "", ""))
	}
}

// addTrack is POST /settings/track/add: a new Track, appended. A name workspace.json would
// refuse, such as a case twin of one already listed, is refused with nothing written.
func (a *app) addTrack(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimSpace(r.FormValue(fieldName))
		ws, err := a.workspace.Settings()
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		if ws.Err != nil {
			a.formError(w, t, nil, ws.Err)
			return
		}
		if err := addTrackRefusal(name, ws.Tracks); err != nil {
			draw(w, t, "settings-form", a.trackNameForm("Add a Track", a.path("/settings/track/add"), name, err.Error()))
			return
		}
		rev, err := a.settingsRevision(r)
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		tracks := append(slices.Clone(ws.Tracks), name)
		if err := a.workspace.Expect(rev).SetTracks(tracks); err != nil {
			draw(w, t, "settings-form", a.trackNameForm("Add a Track", a.path("/settings/track/add"), name, err.Error()))
			return
		}
		a.answerSettings(w, t, groupTracking, feedback{Message: "Added Track " + name,
			Undo: a.undoLog.record("Track "+name+" removed", a.undoTracks(ws.Tracks))})
	}
}

// addTrackRefusal is why a Track may not be appended to tracks, or nil.
func addTrackRefusal(name string, tracks []string) error {
	if err := store.ValidTrackName(name, tracks); err != nil {
		return err
	}
	return store.ValidTrackList(append(slices.Clone(tracks), name))
}

// trackRenameHandler serves GET /settings/track/rename?name=….
func (a *app) trackRenameHandler(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Query().Get(fieldName)
		ws, err := a.workspace.Settings()
		if err != nil || ws.Err != nil {
			a.formError(w, t, err, ws.Err)
			return
		}
		if !slices.Contains(ws.Tracks, name) {
			draw(w, t, "feedback", feedback{Message: notSuchTrack})
			return
		}
		draw(w, t, "settings-form", a.renameForm(name, name, ""))
	}
}

// renameForm is a Track's rename dialog, which goes on to a review before anything is
// written.
func (a *app) renameForm(old, value, errMsg string) settingsForm {
	f := field{ID: "track-name", Name: fieldName, Label: "New name", Value: value, Required: true}
	if errMsg != "" {
		f.Error = errMsg
	}
	return settingsForm{Title: "Rename Track " + old, Action: a.path("/settings/track/rename"),
		Fields: []field{f}, Hidden: []hiddenField{{Name: fieldOld, Value: old}},
		Actions: dialogActions{Commit: "Review rename"}}
}

// renameTrack is POST /settings/track/rename. Without confirm it reviews what the rename
// will touch; with confirm it rewrites every meta.yml on the Track through internal/store.
// A name workspace.json would refuse is refused with nothing written.
func (a *app) renameTrack(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		old := strings.TrimSpace(r.FormValue(fieldOld))
		name := strings.TrimSpace(r.FormValue(fieldName))
		ws, err := a.workspace.Settings()
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		if ws.Err != nil {
			a.formError(w, t, nil, ws.Err)
			return
		}
		if !slices.Contains(ws.Tracks, old) {
			draw(w, t, "feedback", feedback{Message: notSuchTrack})
			return
		}
		others := slices.DeleteFunc(slices.Clone(ws.Tracks), func(t string) bool { return t == old })
		if err := store.ValidTrackName(name, others); err != nil {
			draw(w, t, "settings-form", a.renameForm(old, name, err.Error()))
			return
		}
		if r.FormValue("confirm") == "" {
			impact, err := a.workspace.TrackRenameImpact(old)
			if err != nil {
				a.formError(w, t, err, nil)
				return
			}
			draw(w, t, "settings-form", a.renameConfirmForm(old, name, impact))
			return
		}
		res, err := a.workspace.RenameTrack(old, name)
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		a.snapshot.drop()
		a.hub.broadcast(fullRefresh)
		a.answerSettings(w, t, groupTracking, feedback{Message: renameSaved(old, name, res)})
	}
}

// renameConfirmForm says what the rename will change before it commits. The rename cannot
// be undone, so it carries no Undo.
func (a *app) renameConfirmForm(old, name string, impact store.RenameImpact) settingsForm {
	note := renameImpactLine(impact.Applications)
	if impact.Roles {
		note += " jobs/roles.json: its roles on " + old + " move to " + name + "."
	}
	note += " Folders stay where they are, under jobs/" + old + "/. This cannot be undone."
	if a.workspace.ManagesTrackDiscovery() {
		note = fmt.Sprintf("%s will show the new Track name. Related roles, Documents and history stay linked.",
			plural(impact.Applications, "Application", "Applications"))
	}
	return settingsForm{Title: "Rename Track " + old, Action: a.path("/settings/track/rename"),
		Note:    note,
		Hidden:  []hiddenField{{Name: fieldOld, Value: old}, {Name: fieldName, Value: name}, {Name: "confirm", Value: "1"}},
		Actions: dialogActions{Commit: "Rename Track"}}
}

// renameImpactLine is how many Applications a rename rewrites, with the verb agreeing.
func renameImpactLine(n int) string {
	if n == 1 {
		return "1 Application changes its Track, archived ones included."
	}
	return fmt.Sprintf("%d Applications change their Track, archived ones included.", n)
}

// renameSaved names what a rename changed, and any malformed meta.yml it left to fix.
func renameSaved(old, name string, res store.RenameResult) string {
	msg := fmt.Sprintf("Renamed %s to %s (%s)", old, name, plural(res.Applications, "Application", "Applications"))
	if len(res.Skipped) > 0 {
		msg += " · " + plural(len(res.Skipped), "unreadable Application skipped", "unreadable Applications skipped")
	}
	return msg
}

// adoptTrack is POST /settings/track/adopt: it lists a Track Applications already use, so
// it can be filtered by and renamed like any other. Every refusal writes nothing.
func (a *app) adoptTrack(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimSpace(r.FormValue(fieldName))
		ws, err := a.workspace.Settings()
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		if ws.Err != nil {
			a.formError(w, t, nil, ws.Err)
			return
		}
		if err := addTrackRefusal(name, ws.Tracks); err != nil {
			a.answerSettings(w, t, groupTracking, feedback{Message: "Can't list " + name + ": " + err.Error()})
			return
		}
		rev, err := a.settingsRevision(r)
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		tracks := append(slices.Clone(ws.Tracks), name)
		if err := a.workspace.Expect(rev).SetTracks(tracks); err != nil {
			a.answerSettings(w, t, groupTracking, feedback{Message: err.Error()})
			return
		}
		a.answerSettings(w, t, groupTracking, feedback{Message: "Added Track " + name,
			Undo: a.undoLog.record("Track "+name+" off the list again", a.undoTracks(ws.Tracks))})
	}
}

// moveTrack is POST /settings/track/move: it moves a Track one place up, reordering
// workspace.json's tracks. Only the order changes.
func (a *app) moveTrack(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimSpace(r.FormValue(fieldName))
		ws, err := a.workspace.Settings()
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		if ws.Err != nil {
			a.formError(w, t, nil, ws.Err)
			return
		}
		i := slices.Index(ws.Tracks, name)
		if i < 0 {
			draw(w, t, "feedback", feedback{Message: notSuchTrack})
			return
		}
		to := i - 1
		if to < 0 {
			a.answerSettings(w, t, groupTracking, feedback{Message: name + " is already first."})
			return
		}
		tracks := slices.Clone(ws.Tracks)
		tracks[i], tracks[to] = tracks[to], tracks[i]
		rev, err := a.settingsRevision(r)
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		if err := a.workspace.Expect(rev).SetTracks(tracks); err != nil {
			a.answerSettings(w, t, groupTracking, feedback{Message: err.Error()})
			return
		}
		a.answerSettings(w, t, groupTracking, feedback{Message: "Moved Track " + name,
			Undo: a.undoLog.record("Tracks back in their old order", a.undoTracks(ws.Tracks))})
	}
}

// removeTrack is POST /settings/track/remove: it takes a Track off the list. A Track any
// Application still carries is refused, naming how many, so nothing is orphaned.
func (a *app) removeTrack(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimSpace(r.FormValue(fieldName))
		ws, err := a.workspace.Settings()
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		if ws.Err != nil {
			a.formError(w, t, nil, ws.Err)
			return
		}
		i := slices.Index(ws.Tracks, name)
		if i < 0 {
			draw(w, t, "feedback", feedback{Message: notSuchTrack})
			return
		}
		n, err := a.workspace.TrackUse(name)
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		if n > 0 {
			a.answerSettings(w, t, groupTracking, feedback{Message: fmt.Sprintf(
				"%s is used by %s; move them to another Track first.", name, plural(n, "Application", "Applications"))})
			return
		}
		tracks := slices.Delete(slices.Clone(ws.Tracks), i, i+1)
		rev, err := a.settingsRevision(r)
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		if err := a.workspace.Expect(rev).SetTracks(tracks); err != nil {
			a.answerSettings(w, t, groupTracking, feedback{Message: err.Error()})
			return
		}
		a.answerSettings(w, t, groupTracking, feedback{Message: "Removed Track " + name,
			Undo: a.undoLog.record("Track "+name+" restored", a.undoTracks(ws.Tracks))})
	}
}

// undoTracks puts the Track list back as it was.
func (a *app) undoTracks(was []string) func() error {
	return func() error {
		rev, err := a.workspace.WorkspaceRevision()
		if err != nil {
			return err
		}
		return a.workspace.Expect(rev).SetTracks(slices.Clone(was))
	}
}

// This machine

// machineSettings lists the Workspace path (read-only in browser mode, switchable via the
// native folder picker when a Desktop host is present), then the Editor, and — when running
// inside a native Desktop host — the Downloads folder with a native folder picker. In
// browser mode (no host) Switch Workspace… and Downloads stay hidden, and Harness and Plugin
// stay absent in both modes. Existing values in config.toml are left untouched by every
// other row's save.
func (a *app) machineSettings(page *settingsPage) {
	page.BackupPaths = backupPathFields
	cfg, err := a.machineConfig()
	if err != nil {
		page.Error = a.configProblem()
		return
	}
	rows := []settingRow{
		a.workspaceRow(cfg),
		a.editorRow(cfg),
	}
	if a.hasHost() {
		rows = append(rows, a.downloadsRow(cfg))
	}
	page.Rows = rows
}

// workspaceRow is the Workspace row in Settings › This machine. In browser mode it stays
// read-only ("fixed this session"); when a native Desktop host is present it offers
// Switch Workspace… to rebind the running Server live without restarting.
func (a *app) workspaceRow(cfg configfile.Config) settingRow {
	if !a.hasHost() {
		return settingRow{Label: labelWorkspace, Value: a.workspace.Root(), ReadOnly: true, Reason: "fixed this session"}
	}
	origin := configFileName
	if cfg.WorkspaceSource == configfile.SourceFlag {
		origin = configfile.SourceFlag
	} else if cfg.WorkspaceSource != "" {
		origin = sourceLabel(cfg.WorkspaceSource)
	}
	return settingRow{
		Label:   labelWorkspace,
		Value:   a.workspace.Root(),
		Origin:  origin,
		Actions: []rowAction{{Label: labelSwitchWorkspace, Href: a.path(settingsWorkspaceSwitchPath), Post: true}},
	}
}

// switchWorkspace is POST /settings/workspace/switch: opens the native folder picker,
// validates the chosen folder is a usable Workspace, writes workspace in config.toml
// (without ever overwriting a broken config.toml), rebinds the running Server live (stopping
// the previous Workspace's file watcher and live-refresh hub), and triggers a window reload.
func (a *app) switchWorkspace(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !a.hasHost() {
			http.Error(w, hostOnlyError, http.StatusNotFound)
			return
		}
		say := func(msg string) { draw(w, t, "feedback", feedback{Message: msg}) }
		if a.server == nil {
			say("Cannot switch Workspace in this session.")
			return
		}
		// A config.toml that does not parse must be fixed by hand before Settings writes to it.
		if _, err := a.machineConfig(); err != nil {
			say(configProblemText(err))
			return
		}
		picked, ok, err := a.host.PickFolder(r.Context(), pickSwitchWorkspaceTitle, a.workspace.Root())
		if err != nil {
			say(errOpenFolderPicker + store.DisplayText(err.Error()))
			return
		}
		if !ok {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		nextWS, err := OpenWorkspaceFolder(picked)
		if err != nil {
			say(store.DisplayText(err.Error()))
			return
		}
		// Re-check config.toml right before patching in case it broke while the picker was open.
		if _, err := a.machineConfig(); err != nil {
			_ = nextWS.Close()
			say(configProblemText(err))
			return
		}
		if a.machine != nil && a.machine.Path != "" {
			if err := configfile.Patch(a.machine.Path, cfgKeyWorkspace, nextWS.Root()); err != nil {
				_ = nextWS.Close()
				say(errUpdateConfig + configFileName + ": " + store.DisplayText(err.Error()))
				return
			}
		}
		if err := a.server.SwitchWorkspace(nextWS); err != nil {
			_ = nextWS.Close()
			say(errOpenWorkspace + store.DisplayText(err.Error()))
			return
		}
		_ = a.host.Reload()
		w.Header().Set(hxRedirectHeader, a.path("/"))
		w.WriteHeader(http.StatusNoContent)
	}
}

// editorNotOnPath is the warning for an Editor whose program cannot be found. It never
// stops a save: the Owner may be setting it up.
const editorNotOnPath = "not found on PATH"

// editorRow is the Editor in effect and where it comes from: config.toml, $VISUAL, $EDITOR
// or the vi default (configfile.ResolveEditor), so an Editor the Owner never set still
// reads as what will open a file. It says plainly that a terminal Editor cannot open from
// here, and warns on the row when the Editor in effect is one. A command that is not on
// PATH adds a warning too.
func (a *app) editorRow(cfg configfile.Config) settingRow {
	editor := configfile.ResolveEditor(cfg.Editor)
	source := cfg.EditorSource
	if source == "" {
		source = configfile.SourceDefault
		if cfg.Editor != "" {
			source = configfile.SourceConfig
		}
	}
	row := settingRow{Label: configLabel(cfgKeyEditor), Value: editor, Origin: sourceLabel(source),
		Detail: terminalEditorNote, Actions: []rowAction{a.editAction(a.configHref(cfgKeyEditor))}}
	switch {
	case configWarning(cfg, cfgKeyEditor) != "":
		row.Warning = configWarning(cfg, cfgKeyEditor)
	case core.TerminalEditor(editor):
		// The note already says why on the row; no need to repeat it as a Detail.
		row.Warning, row.Detail = terminalEditorNote, ""
	case !a.editorOnPath(editor):
		row.Warning = editorNotOnPath
	}
	return row
}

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

// configSettings are the editable config.toml rows: Appearance first, then Follow-up due
// after, then This machine's. Harness and Plugin are deliberately absent (no desktop
// controls), and Downloads is kept but drawn by no row until a native app can offer
// Download all (docs/archive/desktop-parity.md K17); its edit path stays reachable for then.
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
		return strconv.Itoa(cfg.TextSize)
	case cfgKeyDensity:
		return strconv.FormatBool(cfg.CompactRows)
	case cfgKeyFollowUp:
		return strconv.Itoa(cfg.FollowUpDays)
	case cfgKeyEditor:
		return cfg.Editor
	case cfgKeyDownloads:
		return cfg.Downloads
	}
	return ""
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
		return configText(set, cfg)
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
		if _, err := a.machineConfig(); err != nil {
			draw(w, t, "feedback", feedback{Message: configProblemText(err)})
			return
		}
		was, _ := a.machineConfig()
		if err := a.writeConfig(set.Key, value); err != nil {
			a.answerSettings(w, t, set.Group, feedback{Message: err.Error()})
			return
		}
		a.undoLog.record(set.Label+" back to "+configDisplay(set, configRaw(set, was)), a.undoConfig(set.Key, configRaw(set, was)))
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

func (a *app) setTrackState(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		value := r.FormValue("paused")
		if value != "true" && value != "false" {
			a.formError(w, t, errors.New("Choose pause or resume"), nil)
			return
		}
		name := r.FormValue(fieldName)
		if err := a.workspace.SetTrackPaused(name, value == "true"); err != nil {
			a.formError(w, t, err, nil)
			return
		}
		message := "Resumed search for "
		if value == "true" {
			message = "Paused search for "
		}
		a.answerSettings(w, t, groupTracking, feedback{Message: message + name})
	}
}
