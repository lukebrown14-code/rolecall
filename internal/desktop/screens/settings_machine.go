package screens

import (
	"errors"
	"html/template"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	configfile "github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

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
func (a *app) appearanceRows(cfg configfile.Config) []settingRow {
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
		page.Error = a.configProblem(err)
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
	case tracker.TerminalEditor(editor):
		// The note already says why on the row; no need to repeat it as a Detail.
		row.Warning, row.Detail = terminalEditorNote, ""
	case !a.editorOnPath(editor):
		row.Warning = editorNotOnPath
	}
	return row
}
