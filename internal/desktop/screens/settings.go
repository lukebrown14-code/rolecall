package screens

import (
	"cmp"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// Settings uses the desk frame (DESIGN.md, "Secondary workspaces"): a directory of the
// groups, the current group's rows, and the file they are kept in. Each group builds its own rows.

// settingsGroups are the directory, in the design's order.
var settingsGroups = []string{groupAppearance, groupSearch, groupRules, groupSources,
	groupDocuments, groupTracking, groupMachine, groupExport}

// The group names, as the design's directory reads them.
const (
	groupAppearance = "Appearance"
	groupSearch     = "Search"
	groupRules      = "Rules"
	groupSources    = "Sources"
	groupDocuments  = "Documents"
	groupTracking   = "Tracking"
	groupMachine    = "This machine"
	groupExport     = "Export"
)

// settingsPage is what the Settings frame draws.
type settingsPage struct {
	Group     string
	ExportURL string
	Groups    []settingsGroup
	Rows      []settingRow
	// BackupPaths holds the editable folder fields shown on This machine.
	BackupPaths map[string]backupPathField
	// Empty says what a group with nothing in it holds and how to add the first, or "".
	Empty string
	// Add is the "+ add" button under the rows, or nil.
	Add *rowAction
	// Rail is the explanation beside the rows: the file a group is kept in, and a note.
	Rail settingsRail
	// Workspace is the Workspace path, shown read-only as Settings always has.
	Workspace string
	// Error is a workspace.json this build cannot use: the file and line, with every write
	// blocked. Rows is empty then.
	Error *errorState
	// OOB marks the page for the out-of-band swap a POST answers with.
	OOB bool
}

// settingsGroup is one directory entry.
type settingsGroup struct {
	Name, Href string
	Current    bool
}

// settingsRail names the file the current group is kept in and says what it is for.
type settingsRail struct{ File, Note string }

// settingRow is one line: its label, its effective value with unit, where the value comes
// from, a description where one helps, and its own local actions.
type settingRow struct {
	Label, Value, Unit string
	// Section draws a heading above the row (Tracking's "Reminders"), when set.
	Section string
	// Add makes the row an "+ add a …" button rather than a setting, so it draws among the
	// rows where the design puts it; Actions[0] is its dialog.
	Add bool
	// Origin is where the value comes from: "workspace.json", "default", or "" when the
	// rail already names it.
	Origin string
	// Detail is a quiet description under the value, as a Source's kind.
	Detail      string
	Access      string
	ReadOnly    bool
	Reason      string
	Warning     string
	Actions     []rowAction
	MoreActions []rowAction
	Remove      *rowAction
}

// AddAction is the "+ add a …" dialog when the row is one, or nil.
func (r settingRow) AddAction() *rowAction {
	if r.Add && len(r.Actions) > 0 {
		return &r.Actions[0]
	}
	return nil
}

// ValueText is the value with its unit, as the row shows it.
func (r settingRow) ValueText() string {
	if r.Value != "" && r.Unit != "" {
		return r.Value + " " + r.Unit
	}
	return r.Value
}

// rowAction is one local button on a row: a dialog it opens (Get), or a change it posts
// (Post) with the row's identity carried as a hidden field. Indicator names an element
// htmx marks while the request runs, with Progress the words it shows.
type rowAction struct {
	Label, Href    string
	AccessibleName string
	Post           bool
	Field, Value   string
	Indicator      string
	Progress       string
}

// NamedAction keeps the visible verb and adds the row identity for assistive technology.
func (r settingRow) NamedAction(action rowAction) rowAction {
	action.AccessibleName = action.Label + " · " + r.Label
	return action
}

// settingsForm is one dialog form. Fields and Selects are drawn by the shared parts;
// Hidden carries the row's identity and the revision the form read. Actions holds the
// refusal, if any; Conflict names the value now on disk when the file changed under the
// form.
type settingsForm struct {
	Title    string
	Action   string
	Fields   []field
	Selects  []selectBox
	Hidden   []hiddenField
	Actions  dialogActions
	Conflict string
	Reset    bool
	// Note is a quiet line under the title, for a dialog that must say something before it
	// commits, such as a Track rename's affected count.
	Note string
}

// hiddenField is a form value the Owner never sees.
type hiddenField struct{ Name, Value string }

// settingsAnswer is a POST's successful reply: the refreshed group and the message.
type settingsAnswer struct {
	Page     *settingsPage
	Feedback feedback
}

// settingsPageHandler serves GET /settings, one group at a time.
func (a *app) settingsPageHandler(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		page, err := a.buildSettings(r.URL.Query().Get("group"))
		if err != nil {
			http.Error(w, cannotDraw, http.StatusInternalServerError)
			return
		}
		a.render(w, t, settingsScreen, page)
	}
}

// buildSettings reads workspace.json and builds the page for one group. A group the
// directory does not name falls back to the first.
func (a *app) buildSettings(group string) (*settingsPage, error) {
	group = settingsGroupNamed(group)
	page := &settingsPage{Group: group, Groups: a.directory(group), Workspace: a.workspace.Root()}
	page.Rail = settingsRailFor(page.Group)
	if page.Group == groupExport {
		page.ExportURL = a.path(portableExportPath)
		return page, nil
	}
	ws, _, err := a.workspace.SettingsRevision()
	if err != nil {
		return nil, err
	}
	if ws.Err != nil {
		page.Error = &errorState{
			Heading: configCouldNotReload,
			Problem: ws.Err.Error(),
			File:    ws.Path,
			Line:    ws.ErrLine,
			Edit:    a.settingsFileButton(editKindWorkspace, settingsFileName, ws.ErrLine),
		}
		return page, nil
	}
	switch page.Group {
	case groupSearch:
		page.Rows = a.searchRows(ws)
		if a.workspace.ManagesTrackDiscovery() {
			preferences, err := a.workspace.SearchPreferences("")
			if err != nil {
				return nil, err
			}
			page.Rows = append(page.Rows, a.globalPreferenceRows(preferences)...)
		}
	case groupRules:
		page.Rows = a.ruleRows(ws)
	case groupSources:
		page.Rows = a.sourceRows(ws)
		if len(page.Rows) == 0 {
			page.Empty = "No Sources yet. A Source is a job board or careers page the Sweep reads, such as greenhouse or a company's own page."
		}
		page.Add = &rowAction{Label: "+ add a Source", Href: a.path("/settings/source/new")}
	case groupAppearance:
		cfg, err := a.machineConfig()
		if err != nil {
			page.Error = a.configProblem(err)
		} else {
			page.Rows = a.appearanceRows(cfg)
		}
	case groupDocuments:
		page.Rows = a.gateRows(ws)
	case groupTracking:
		a.trackingSettings(page, ws)
	case groupMachine:
		a.machineSettings(page)
	}
	return page, nil
}

// settingsGroupNamed is a group of the directory, or the first when the name is not one.
func settingsGroupNamed(name string) string {
	for _, g := range settingsGroups {
		if g == name {
			return g
		}
	}
	return settingsGroups[0]
}

// directory is the group links, the current one marked, then Help: its own page under
// Settings (help.go), not a group of workspace.json or config.toml.
func (a *app) directory(current string) []settingsGroup {
	out := make([]settingsGroup, len(settingsGroups))
	for i, name := range settingsGroups {
		out[i] = settingsGroup{Name: name, Href: a.path("/settings") + "?group=" + url.QueryEscape(name), Current: name == current}
	}
	return append(out, settingsGroup{Name: helpGroup, Href: a.path(helpPath), Current: current == helpGroup})
}

// settingsRailFor names the file a group is kept in and what it is for.
func settingsRailFor(group string) settingsRail {
	switch group {
	case groupSearch:
		return settingsRail{File: settingsFileName, Note: "Workspace defaults for job search and discovery. Manage the Source registry in Sources and Track overrides in Tracking."}
	case groupRules:
		return settingsRail{File: settingsFileName, Note: "Limits guide imported listings. Changing them leaves existing records intact."}
	case groupSources:
		return settingsRail{File: settingsFileName, Note: "Register Sources and control whether they are on. Access describes reachability. Checking one makes a network request."}
	case groupDocuments:
		return settingsRail{File: settingsFileName, Note: "The Build warns when a Resume exceeds its page target. Cover letter and Key Skills limits are checked separately."}
	case groupTracking:
		return settingsRail{File: settingsFileName, Note: "A Track groups related roles. A Track in use cannot be removed."}
	case groupExport:
		return settingsRail{File: "Portable export", Note: "For recovery, use a Workspace backup from This machine. The ZIP is for reading and sharing selected data."}
	case groupAppearance:
		return settingsRail{File: configFileName, Note: "Choose how every page draws, for this computer only."}
	default:
		return settingsRail{File: configFileName, Note: "Settings for this computer only, kept outside the Workspace."}
	}
}

// settingOrigin is where a value comes from: the file that holds it, else "default".
func settingOrigin(file string, set bool) string {
	if set {
		return file
	}
	return "default"
}

// originOf is where a value comes from: the file that holds it, or its default.
func originOf(set bool) string {
	return settingOrigin(settingsFileName, set)
}

// editAction opens a row's dialog form.
func (a *app) editAction(href string) rowAction {
	return rowAction{Label: "Edit", Href: href}
}

// The Settings screen's shared words and field names.
const (
	fieldKey         = "key"
	fieldOld         = "old"
	unitDays         = "days"
	settingsFileName = "workspace.json"
	notSet           = "not set"
	hiddenRevision   = "rev"
	fieldValue       = "value"
	fieldName        = "name"
	noSuchSource     = "There is no such Source."
)

// yesNo is a Yes/No setting as it reads.
func yesNo(on bool) string {
	if on {
		return "Yes"
	}
	return "No"
}

// answerSettings writes a POST's success: the refreshed group as an out-of-band swap, so a
// dialog form closes and a row action leaves its target alone, then the feedback message.
func (a *app) answerSettings(w http.ResponseWriter, t *template.Template, group string, fb feedback) {
	page, err := a.buildSettings(group)
	if err != nil {
		draw(w, t, "feedback", feedback{Message: err.Error()})
		return
	}
	page.OOB = true
	draw(w, t, "settings-answer", settingsAnswer{Page: page, Feedback: fb})
}

// settingsRevision reads the revision a form carries. A form without one (an old page)
// reads the file fresh, so it is never refused for a revision it never had.
func (a *app) settingsRevision(r *http.Request) (store.Revision, error) {
	rev := store.Revision(r.FormValue(hiddenRevision))
	if rev == "" {
		return a.workspace.WorkspaceRevision()
	}
	return rev, nil
}

// conflictText is the note a form shows when workspace.json changed under it: the value now
// on disk beside the Owner's draft, and how to carry on.
func conflictText(field, now string) string {
	return "workspace.json changed while you were editing. " + field + " is now: " + now + ". Reload the form to edit it."
}

// conflictNow is the note a refused form carries when the settings changed under it: what
// they hold now, as shown gives it. It is "" for any other refusal.
func (a *app) conflictNow(err error, label string, shown func(store.WorkspaceSettings) string) string {
	if err != store.ErrWorkspaceChanged {
		return ""
	}
	now, err := a.workspace.Settings()
	if err != nil {
		return ""
	}
	return conflictText(label, shown(now))
}

// undoSettings is an undo that writes through a Store expecting the settings as they stand
// when Undo is pressed, so it is refused rather than overwriting a change made since.
func (a *app) undoSettings(write func(*store.Store) error) func() error {
	return func() error {
		rev, err := a.workspace.WorkspaceRevision()
		if err != nil {
			return err
		}
		return write(a.workspace.Expect(rev))
	}
}

// listOrNone is a comma list, or "none" while it is empty.
func listOrNone(list []string) string {
	if len(list) == 0 {
		return "none"
	}
	return strings.Join(list, ", ")
}

// undo is POST /undo?n=N: it takes back the last change when N names it, and says so. A
// button from before a newer change is refused, so it can never undo the wrong thing.
func (a *app) undo(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		n, err := strconv.ParseUint(r.FormValue("n"), 10, 64)
		if err != nil {
			draw(w, t, "feedback", feedback{Message: "That Undo button is not one rolecall drew."})
			return
		}
		label, about, err := a.undoLog.run(n)
		// The button under More goes once there is nothing left to undo.
		spent := func() {
			if a.undoLog.current() == nil {
				draw(w, t, "undo-clear", nil)
			}
		}
		if err != nil {
			draw(w, t, "feedback", feedback{Message: err.Error()})
			spent()
			return
		}
		a.dropSnapshot(cmp.Or(about.moved, about.followedUp))
		fb := feedback{Message: "Undone · " + label, Where: a.undoneTo(r, about.moved)}
		// Restore the due row only when it belongs to the current Today view.
		if id := about.followedUp; id != "" {
			if view := a.viewing(r); view != nil && view.spec == todayList && slices.Contains(view.rows, id) {
				view.state.app, view.state.auto, view.state.packet = id, false, false
				w.Header().Set("HX-Trigger-After-Settle", "rolecall:follow-up-restored")
				a.answerChange(w, t, view, fb)
				spent()
				return
			}
		}
		// A restored list above uses answerChange's refresh policy. Other
		// undos need this page and the other tabs to re-read their views.
		a.hub.broadcast(fullRefresh)
		draw(w, t, "feedback", fb)
		spent()
	}
}
