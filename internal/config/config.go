// Package config resolves the Owner's local settings.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/lukebrown14-code/rolecall/internal/private"
)

type Config struct {
	AutomaticUpdates  *bool  `toml:"automatic_update_checks"`
	LastUpdateCheck   string `toml:"last_automatic_update_check"`
	LastOpenedVersion string `toml:"last_opened_version"`
	DeadlineAlert     string `toml:"deadline_alert"`
	FollowUpAlert     string `toml:"follow_up_alert"`
	InterviewAlert    string `toml:"interview_alert"`
	AssessmentAlert   string `toml:"assessment_alert"`
	Workspace         string `toml:"workspace"`
	Editor            string `toml:"editor"`
	FollowUpDays      int    `toml:"follow_up_days"`
	Downloads         string `toml:"downloads"`
	Plugin            string `toml:"plugin"`
	// CompactRows draws list rows on one line at wide sizes.
	CompactRows bool `toml:"compact_rows"`
	// Theme and TextSize are the Desktop app's appearance: which colour scheme to draw
	// (system, light or dark) and the base type size (100 or 120 percent). Both are kept
	// for every page, so a page never flashes the wrong theme.
	Theme    string `toml:"theme"`
	TextSize int    `toml:"text_size"`

	// EditorSource names where the effective Editor came from: one of the Source*
	// constants. Editor itself stays the configured value (empty when unset), so the
	// ui keeps resolving the fallbacks the same way it always has.
	EditorSource string `toml:"-"`

	// The same for the other settings: one of the Source* constants (or SourceFlag).
	WorkspaceSource    string `toml:"-"`
	FollowUpDaysSource string `toml:"-"`
	DownloadsSource    string `toml:"-"`
	PluginSource       string `toml:"-"`
	ThemeSource        string `toml:"-"`
	TextSizeSource     string `toml:"-"`
	CompactRowsSource  string `toml:"-"`

	// Warnings are problems Load worked around, such as a follow_up_days outside 1-90
	// that it clamped into range.
	Warnings []Warning `toml:"-"`
}

// Warning is one config key Load could not use as written: Text says what it did
// instead, without the file's path.
type Warning struct {
	Key, Text string
}

// Where an effective value came from, as the Settings view names it.
const (
	SourceConfig  = "config.toml"
	SourceVisual  = "$VISUAL"
	SourceEditor  = "$EDITOR"
	SourceDefault = "default"
	SourceFlag    = "--dir"
	SourcePlugin  = "$ROLECALL_PLUGIN"
)

// editorSource follows the Editor resolution order: config, $VISUAL, $EDITOR, vi.
func editorSource(configured string) string {
	switch {
	case configured != "":
		return SourceConfig
	case os.Getenv("VISUAL") != "":
		return SourceVisual
	case os.Getenv("EDITOR") != "":
		return SourceEditor
	}
	return SourceDefault
}

// Path is where the Owner's settings file lives: rolecall/config.toml under
// $XDG_CONFIG_HOME when that is an absolute path, as the XDG spec asks, else under
// home/.config.
func Path(home string) string {
	if dir := os.Getenv("XDG_CONFIG_HOME"); filepath.IsAbs(dir) {
		return filepath.Join(dir, "rolecall", "config.toml")
	}
	return filepath.Join(home, ".config", "rolecall", "config.toml")
}

// Ensure creates an empty config file (and its directory) at path if it is missing.
func Ensure(path string) error {
	if err := makeDir(filepath.Dir(path)); err != nil {
		return err
	}
	_ = KeepPrivate(path) // the file is empty; Patch, and the next start, say if this failed
	f, _, err := private.CreateFile(path)
	if errors.Is(err, os.ErrExist) {
		f, err = os.OpenFile(path, os.O_RDWR, fileMode)
	}
	if err != nil {
		return err
	}
	return f.Close()
}

// DefaultFollowUpDays is the Follow-up threshold when config sets none.
const DefaultFollowUpDays = 14

// The follow_up_days range Settings accepts; Load clamps a hand-edited value into it.
const (
	MinFollowUpDays = 1
	MaxFollowUpDays = 90
)

// The Theme values the Desktop app's Appearance group sets. system is the default: the page
// follows the operating system's colour scheme.
const (
	ThemeSystem = "system"
	ThemeLight  = "light"
	ThemeDark   = "dark"
)

// The TextSize values: TextSizeNormal is 100% of the user default, TextSizeLarge 120%.
const (
	TextSizeNormal = 100
	TextSizeLarge  = 120
)

// ErrNoWorkspace reports that neither config.toml nor --dir names a Workspace. Load
// still returns every other setting alongside it, so doctor can check the rest.
var ErrNoWorkspace = errors.New("no Workspace configured")

// FileError is a config.toml rolecall cannot read: not valid TOML, or a key holding the
// wrong kind of value. Line and Column are 1-based, 0 when the parser gave no position.
// Reason never quotes the file's values, which may be private paths.
type FileError struct {
	Path         string
	Line, Column int
	Reason       string
}

func (e *FileError) Error() string {
	if where := e.Where(); where != "" {
		return e.Path + " " + where + ": " + e.Reason
	}
	return e.Path + ": " + e.Reason
}

// Where is "line 2, column 15", or "" without a position.
func (e *FileError) Where() string {
	switch {
	case e.Line == 0:
		return ""
	case e.Column == 0:
		return fmt.Sprintf("line %d", e.Line)
	}
	return fmt.Sprintf("line %d, column %d", e.Line, e.Column)
}

// fileError turns the parser's error into a FileError with its position and reason.
func fileError(path string, err error) *FileError {
	fe := &FileError{Path: path, Reason: strings.TrimPrefix(err.Error(), "toml: ")}
	var de *toml.DecodeError
	if errors.As(err, &de) {
		fe.Line, fe.Column = de.Position()
		if key := strings.Join(de.Key(), "."); key != "" && strings.Contains(fe.Reason, "cannot decode") {
			fe.Reason = key + " must be " + keyKind(key)
		}
	}
	return fe
}

// keyKind is what a config key holds, for the wrong-type message.
func keyKind(key string) string {
	switch key {
	case "follow_up_days":
		return "a whole number of days, like 14"
	case "text_size":
		return "100 or 120"
	case "compact_rows", "automatic_update_checks":
		return "true or false"
	}
	return "a quoted string"
}

// Load reads settings under home; dir overrides the configured Workspace. A config.toml
// that cannot be read returns a *FileError together with every setting at its default
// (and dir, when given), so the caller can carry on and show the error.
func Load(home, dir string) (Config, error) {
	return LoadFile(Path(home), home, dir)
}

// LoadFile is Load for the settings file at path.
func LoadFile(path, home, dir string) (Config, error) {
	var c Config
	b, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return c, err
	}
	var bad *FileError
	if err := toml.Unmarshal(b, &c); err != nil {
		bad, b, c = fileError(path, err), nil, Config{}
	}
	// A pointer tells an explicit follow_up_days = 0 from an absent key. Theme and
	// text_size use one too, so a value written but unusable is reported rather than
	// quietly read as absent.
	var present struct {
		FollowUpDays *int    `toml:"follow_up_days"`
		Theme        *string `toml:"theme"`
		TextSize     *int    `toml:"text_size"`
		CompactRows  *bool   `toml:"compact_rows"`
	}
	_ = toml.Unmarshal(b, &present)
	set := func(configured bool) string {
		if configured {
			return SourceConfig
		}
		return SourceDefault
	}
	c.FollowUpDaysSource = set(present.FollowUpDays != nil)
	if present.FollowUpDays == nil {
		c.FollowUpDays = DefaultFollowUpDays
	} else if days := max(MinFollowUpDays, min(c.FollowUpDays, MaxFollowUpDays)); days != c.FollowUpDays {
		c.Warnings = append(c.Warnings, Warning{Key: "follow_up_days", Text: fmt.Sprintf(
			"follow_up_days = %d is outside %d-%d; using %d", c.FollowUpDays, MinFollowUpDays, MaxFollowUpDays, days)})
		c.FollowUpDays = days
	}
	// An unknown or unusable appearance value falls back to its default and is reported,
	// so a hand-edited config.toml never leaves a page unreadable.
	switch {
	case present.Theme == nil:
		c.Theme = ThemeSystem
	case c.Theme != ThemeSystem && c.Theme != ThemeLight && c.Theme != ThemeDark:
		c.Warnings = append(c.Warnings, Warning{Key: "theme", Text: fmt.Sprintf(
			"theme = %q is not %s, %s or %s; using %s", c.Theme, ThemeSystem, ThemeLight, ThemeDark, ThemeSystem)})
		c.Theme = ThemeSystem
	}
	switch {
	case present.TextSize == nil:
		c.TextSize = TextSizeNormal
	case c.TextSize != TextSizeNormal && c.TextSize != TextSizeLarge:
		c.Warnings = append(c.Warnings, Warning{Key: "text_size", Text: fmt.Sprintf(
			"text_size = %d is not %d or %d; using %d", c.TextSize, TextSizeNormal, TextSizeLarge, TextSizeNormal)})
		c.TextSize = TextSizeNormal
	}
	c.DownloadsSource = set(c.Downloads != "")
	c.WorkspaceSource = set(c.Workspace != "")
	c.ThemeSource = set(present.Theme != nil)
	c.TextSizeSource = set(present.TextSize != nil)
	c.CompactRowsSource = set(present.CompactRows != nil)
	if dir != "" {
		c.Workspace, c.WorkspaceSource = dir, SourceFlag
	}
	c.EditorSource = editorSource(c.Editor)
	c.Workspace = ExpandHome(home, c.Workspace)
	c.Downloads = ExpandHome(home, c.Downloads)
	// A relative folder is under home, not wherever this program was started.
	if c.Downloads != "" && !filepath.IsAbs(c.Downloads) {
		c.Downloads = filepath.Join(home, c.Downloads)
	}
	c.PluginSource = set(c.Plugin != "")
	// plugin is configured, taken from the environment, or found beside the
	// installed executable in a supported release layout.
	if c.Plugin == "" {
		if c.Plugin = os.Getenv("ROLECALL_PLUGIN"); c.Plugin != "" {
			c.PluginSource = SourcePlugin
		}
	}
	c.Plugin = ExpandHome(home, c.Plugin)
	if c.Plugin == "" {
		if executable, err := os.Executable(); err == nil {
			c.Plugin = InstalledPluginPath(executable)
		}
	}
	if c.Downloads == "" {
		c.Downloads = filepath.Join(home, "Downloads")
	}
	if bad != nil {
		return c, bad
	}
	if c.Workspace == "" {
		return c, fmt.Errorf("%w in %s", ErrNoWorkspace, path)
	}
	return c, nil
}

// InstalledPluginPath returns the bundled Plugin location for an installed
// binary, or an empty string when no supported layout is present.
func InstalledPluginPath(executable string) string {
	resolved, err := filepath.EvalSymlinks(executable)
	if err == nil {
		executable = resolved
	}
	binDir := filepath.Dir(executable)
	for _, candidate := range []string{
		filepath.Join(binDir, "plugin"),
		filepath.Join(binDir, "..", "libexec", "plugin"),
		// macOS app bundle: Rolecall.app/Contents/MacOS/rolecall.
		filepath.Join(binDir, "..", "Resources", "plugin"),
	} {
		info, err := os.Stat(candidate)
		if err == nil && info.IsDir() {
			resolved, err := filepath.Abs(candidate)
			if err == nil {
				return resolved
			}
		}
	}
	return ""
}

// ExpandHome turns a leading ~ or ~/ into home.
func ExpandHome(home, path string) string {
	if path == "~" {
		return home
	}
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		return filepath.Join(home, rest)
	}
	return path
}

// DefaultWorkspace is the first-run location and the destination for an optional migration.
func DefaultWorkspace(home string) string {
	return filepath.Join(home, ".rolecall", "workspace")
}
