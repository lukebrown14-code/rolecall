package screens

import (
	"errors"
	"html/template"
	"io/fs"
	"net/http"
	"os"
	"slices"
	"strings"
	"sync"
	"time"

	configfile "github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/reporting"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

func (a *app) whatsNewValue(_ *settingsRead) string {
	if a.server == nil || a.server.updates == nil {
		return "Release notes"
	}
	return "Rolecall " + strings.TrimPrefix(a.server.updates.version, "v")
}

func (a *app) whatsNewPage(page *settingsPage, _ *settingsRead) error {
	if a.server == nil || a.server.updates == nil {
		return nil
	}
	current := a.server.updates.version
	if !stableReleaseVersion(current) {
		return nil
	}
	entries, err := fs.ReadDir(templateFiles, "releasenotes")
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".md") {
			continue
		}
		version := strings.TrimSuffix(entry.Name(), ".md")
		if !releaseNoteAvailable(version, current) {
			continue
		}
		version = strings.TrimPrefix(version, "v")
		body, readErr := fs.ReadFile(templateFiles, "releasenotes/"+entry.Name())
		if readErr != nil {
			return readErr
		}
		if hasDraftNote(string(body)) {
			continue
		}
		page.ReleaseNotes = append(page.ReleaseNotes, makeReleaseNote("v"+version, string(body), time.Time{}, securityRelease(string(body))))
	}
	slices.SortFunc(page.ReleaseNotes, func(left, right releaseNote) int {
		newer, _ := newerRelease(left.Tag, right.Tag)
		if newer {
			return -1
		}
		return 1
	})
	return nil
}

func releaseNoteAvailable(version, current string) bool {
	if !stableReleaseVersion(version) || !stableReleaseVersion(current) {
		return false
	}
	beforeOne, err := newerRelease("v1.0.0", version)
	if err != nil || beforeOne {
		return false
	}
	newer, err := newerRelease(version, current)
	return err == nil && !newer
}

func hasDraftNote(body string) bool {
	for line := range strings.SplitSeq(body, "\n") {
		if strings.EqualFold(strings.TrimSpace(line), "**Draft**") {
			return true
		}
	}
	return false
}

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

// The config.toml keys this computer's pages edit.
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
	labelDensity         = "List spacing"
	labelFollowUp        = "Follow up after"
	labelWorkspace       = "Workspace folder"
	labelEditor          = "Open files with"
	labelDownloads       = "Save downloads to"
	labelSwitchWorkspace = "Switch Workspace…"

	settingsWorkspaceSwitchPath = "/settings/workspace/switch"
	pickSwitchWorkspaceTitle    = "Switch Workspace"
)

// configCouldNotReload is the heading for a config.toml this build cannot read, as
// Settings words it.
const configCouldNotReload = "Settings could not reload"

const configCacheSettle = 50 * time.Millisecond

type machineConfigCache struct {
	mu    sync.RWMutex
	info  os.FileInfo
	cfg   configfile.Config
	err   error
	valid bool
}

func (a *app) readMachine() (configfile.Config, error) {
	if a.machine == nil || a.machine.Read == nil {
		return configfile.Config{}, nil
	}
	path := a.machine.Path
	if path != "" {
		if info, err := os.Stat(path); err == nil {
			a.machineCache.mu.RLock()
			if a.machineCache.valid &&
				os.SameFile(a.machineCache.info, info) &&
				a.machineCache.info.Size() == info.Size() &&
				a.machineCache.info.ModTime().Equal(info.ModTime()) &&
				time.Since(info.ModTime()) >= configCacheSettle {
				cfg, cerr := a.machineCache.cfg, a.machineCache.err
				a.machineCache.mu.RUnlock()
				return cfg, cerr
			}
			a.machineCache.mu.RUnlock()
			os.SameFile(info, info) // Windows reads a file's identity late, by path, unless asked now
			cfg, readErr := a.machine.Read()
			a.machineCache.mu.Lock()
			a.machineCache.info = info
			a.machineCache.cfg = cfg
			a.machineCache.err = readErr
			a.machineCache.valid = true
			a.machineCache.mu.Unlock()
			return cfg, readErr
		}
	}
	return a.machine.Read()
}

// machineConfig reads config.toml afresh, or the defaults when serve was given no machine.
func (a *app) machineConfig() (configfile.Config, error) {
	if a.machine == nil || a.machine.Read == nil {
		return configfile.Config{Theme: configfile.ThemeSystem, TextSize: configfile.TextSizeNormal}, nil
	}
	cfg, err := a.readMachine()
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
	cfg, err := a.readMachine()
	if err != nil {
		return 0
	}
	return cfg.FollowUpDays
}

// followUpPeriod keeps every view on the same follow-up period.
func (a *app) followUpPeriod() int {
	// config.toml is read afresh, so a change in Settings reaches Today, Pipeline and Stats
	// at once; the value read at startup is the fallback when there is no machine.
	if days := a.liveFollowUpDays(); days > 0 {
		return days
	}
	if a.followUpDays > 0 {
		return a.followUpDays
	}
	return reporting.DefaultFollowUpDays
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
// its contents.
func (a *app) configProblem(err error) *errorState {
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

// fixConfig is how to repair a config.toml that cannot be read.
const fixConfig = "Fix this file in your editor, then try again. Rolecall will not overwrite your " + configFileName + "."

// configProblemText is a config.toml error on a row that still draws, such as Tracking's
// Follow-up due after while the Tracks above it are usable, or on a save it refuses.
func configProblemText(err error) string {
	var fe *configfile.FileError
	if errors.As(err, &fe) {
		where := configFileName
		if at := fe.Where(); at != "" {
			where += " " + at
		}
		return where + ": " + fe.Reason + ". " + fixConfig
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

// Folders and editor

func (a *app) filesValue(read *settingsRead) string {
	if editor := configfile.ResolveEditor(read.cfg.Editor); configfile.CheckEditor(editor) != nil || tracker.TerminalEditor(editor) || !a.editorOnPath(editor) {
		return "Editor needs changing"
	}
	return "Editor: " + configfile.ResolveEditor(read.cfg.Editor)
}

// filesPage is the Workspace folder, the Editor and, inside a native Desktop host, the
// Downloads folder. A browser has its own Downloads folder and cannot pick one, so there the
// folder is left out and the Workspace is read-only.
func (a *app) filesPage(page *settingsPage, read *settingsRead) error {
	page.Settings = []setting{a.workspaceSetting(), a.editorSetting(read.cfg)}
	if a.hasHost() {
		page.Settings = append(page.Settings, a.downloadsSetting(read.cfg))
	}
	page.Settings = append(page.Settings, setting{ID: "reload", Label: "Changed files outside Rolecall?", Why: "Read the Workspace again from disk.",
		Controls: []control{{Actions: []rowAction{{Label: "Reload files", Href: a.path("/rescan"), Post: true, Leaves: true}}}}})
	return nil
}

// workspaceSetting shows the folder that is open. A native Desktop host can switch to
// another without a restart.
func (a *app) workspaceSetting() setting {
	row := setting{ID: "workspace", Label: labelWorkspace, Why: "All your applications live here.", Controls: []control{{Note: a.workspace.Root()}}}
	if a.hasHost() {
		row.Controls[0].Actions = []rowAction{{Label: labelSwitchWorkspace, Href: a.path(settingsWorkspaceSwitchPath), Post: true, Leaves: true}}
	} else {
		row.Why += " To open another, start Rolecall with --dir and its path."
	}
	return row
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
		picked, ok, err := a.server.pickWorkspace(w, r, pickSwitchWorkspaceTitle, a.workspace.Root())
		if err != nil {
			say(errOpenFolderPicker + store.DisplayText(err.Error()))
			return
		}
		if !ok {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		// Before anything is changed, the chosen folder included: opening it may import it. A save
		// that arrives after this is still made, as SwitchWorkspace lets it finish.
		if a.server.saveInProgress() {
			say("A save is still in progress. Wait for it to finish, then switch Workspace.")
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
			exposed, err := configfile.Patch(a.machine.Path, cfgKeyWorkspace, nextWS.Root())
			if err != nil {
				_ = nextWS.Close()
				say(errUpdateConfig + configFileName + ": " + store.DisplayText(err.Error()))
				return
			}
			nextWS.NoteSettingsPrivacy(exposed)
		}
		if err := a.server.SwitchWorkspace(nextWS); err != nil {
			_ = nextWS.Close()
			say(errOpenWorkspace + store.DisplayText(err.Error()))
			return
		}
		if err := a.server.reloadWorkspace(w, r); err != nil {
			say(reloadFailed)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}
}

// editorSetting is the Editor as typed and, when the Owner never set one, what will open a
// file instead. It says plainly when the Editor in effect cannot open one from here. None of
// this stops a save: the Owner may be setting it up.
func (a *app) editorSetting(cfg configfile.Config) setting {
	set, _ := configSettingByKey(cfgKeyEditor)
	row := a.configRow(set, cfg)
	editor := configfile.ResolveEditor(cfg.Editor)
	if cfg.Editor == "" {
		from := ""
		if cfg.EditorSource == configfile.SourceVisual || cfg.EditorSource == configfile.SourceEditor {
			from = ", from " + cfg.EditorSource
		}
		row.Why += " Now using " + editor + from + "."
	}
	switch err := configfile.CheckEditor(editor); {
	case err != nil:
		row.Warning = err.Error()
	case row.Warning != "":
	case tracker.TerminalEditor(editor):
		row.Warning = editor + " runs in a terminal, so Rolecall can’t open files with it. Choose an editor with its own window, such as code --wait."
	case !a.editorOnPath(editor):
		row.Warning = "Rolecall can’t find " + editor + " on this computer. Check the command, or that the editor is installed."
	}
	return row
}
