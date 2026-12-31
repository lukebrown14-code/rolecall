package screens_test

import (
	"errors"
	"net/url"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// machineSettingsRun isolates config.toml in the test's own XDG config directory.
type machineSettingsRun struct {
	*settings
	configPath string
}

// startMachineSettings is settingsStart with a config.toml this test owns: an Editor, a Follow-up
// period and a key rolecall does not know, all kept by a write.
func startMachineSettings(t *testing.T) *machineSettingsRun {
	t.Helper()
	return startMachineSettingsWith(t, "editor = \"nvim\"\n")
}

// startMachineSettingsWith is startMachineSettings with the given lines in place of the Editor line, and more
// options for the server.
func startMachineSettingsWith(t *testing.T, lines string, opts ...screens.Option) *machineSettingsRun {
	t.Helper()
	root := testenv.ImportedFixture(t, fixture)
	home := t.TempDir()
	path := config.Path(home)
	if err := config.Ensure(path); err != nil {
		t.Fatal(err)
	}
	body := "# fixture machine settings\nworkspace = " + strconv.Quote(root) + "\nfollow_up_days = 14\n" + lines + "notes = \"keep me\"\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	opts = append([]screens.Option{screens.WithFollowUpDays(14), screens.WithMachine(screens.Machine{Path: path,
		Read: func() (config.Config, error) { return config.Load(home, root) }})}, opts...)
	r := startIn(t, root, opts...)
	cookie := r.signIn()
	page := r.page("/today")
	m := pageToken.FindStringSubmatch(page)
	if m == nil {
		t.Fatal("no page token")
	}
	return &machineSettingsRun{settings: &settings{run: r, root: root, cookie: cookie, token: m[1]}, configPath: path}
}

// configText is config.toml as it stands.
func (r *machineSettingsRun) configText() string {
	r.t.Helper()
	b, err := os.ReadFile(r.configPath)
	if err != nil {
		r.t.Fatal(err)
	}
	return string(b)
}

// setConfig replaces config.toml, as a hand edit or another tab would.
func (r *machineSettingsRun) setConfig(text string) {
	r.t.Helper()
	if err := os.WriteFile(r.configPath, []byte(text), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

func TestSettingsAppearanceRowsAndRootClass(t *testing.T) {
	t.Parallel()
	s := startMachineSettings(t)
	page := s.get("/settings?page=appearance")
	for id, want := range map[string]string{"config-theme": "System", "config-text_size": "100%", "config-compact_rows": "Comfortable"} {
		if got := pressed(settingRow(t, page, id)); got != want {
			t.Errorf("%s shows %q as chosen, want %q", id, got, want)
		}
	}
	says(t, page, "Where this is saved", s.configPath)
	// The default theme draws no root class: the system setting decides.
	if today := s.get("/today"); !strings.Contains(today, `<html lang="en">`) {
		t.Errorf("the default page does not carry the bare root: %s", today)
	}
	// A write restyles the page in place, and keeps unknown keys.
	res := s.answer(s.request("/settings/config", url.Values{"key": {"theme"}, "value": {"dark"}}))
	if got := res.Header().Get("HX-Trigger"); got != `{"rolecall:appearance":{"root":"dark"}}` {
		t.Errorf("the theme write restyles the page with %q", got)
	}
	// Settings and the buttons under More both show it.
	says(t, res.Body.String(), "Dark theme", `<div hx-swap-oob="outerHTML:#more-theme">`)
	if got := pressed(settingRow(t, res.Body.String(), "config-theme")); got != "Dark" {
		t.Errorf("the theme shows %q as chosen", got)
	}
	if cfg := s.configText(); !strings.Contains(cfg, `theme = "dark"`) || !strings.Contains(cfg, `notes = "keep me"`) {
		t.Errorf("the theme write did not land or dropped an unknown key: %s", cfg)
	}
	if today := s.get("/today"); !strings.Contains(today, `<html lang="en" class="dark"`) {
		t.Errorf("the dark theme is not on the root: %s", today)
	}
	s.post("/settings/config", url.Values{"key": {"text_size"}, "value": {"120"}})
	s.post("/settings/config", url.Values{"key": {"compact_rows"}, "value": {"true"}})
	for _, screen := range []string{"/today", "/leads", "/drafts", "/pipeline", "/search"} {
		body := s.get(screen)
		if !strings.Contains(body, `class="dark large dense"`) {
			t.Errorf("%s does not carry the theme, size and density classes: %s", screen, body)
		}
		if !strings.Contains(body, "/static/screens/lists.css") {
			t.Errorf("%s does not load the list stylesheet", screen)
		}
	}
}

// The theme can be changed under More from any screen, and undone, without leaving it.
func TestThemeUnderMoreFromAnotherScreen(t *testing.T) {
	t.Parallel()
	s := startMachineSettings(t)
	menu := between(t, s.get("/today"), `<div id="more-theme"`, "</form>")
	if got := pressed(menu); got != "System" {
		t.Errorf("More shows %q as the theme", got)
	}
	req := s.request("/settings/config", url.Values{"key": {"theme"}, "value": {"light"}})
	req.Header.Set("HX-Current-URL", "http://"+s.host+s.base+"/today")
	out := s.do(req)
	if got := pressed(between(t, out, `<div id="more-theme"`, "</form>")); got != "Light" {
		t.Errorf("More shows %q after the change", got)
	}
	if strings.Contains(out, "settings-desk") {
		t.Error("Today was sent the Settings page")
	}
	undone := s.answer(s.request("/undo?n="+undoSeq(t, out), nil))
	if got := undone.Header().Get("HX-Trigger"); got != `{"rolecall:appearance":{"root":""}}` {
		t.Errorf("the undo restyles the page with %q", got)
	}
	if got := pressed(between(t, undone.Body.String(), `<div id="more-theme"`, "</form>")); got != "System" {
		t.Errorf("More shows %q after the undo", got)
	}
}

// A hand edit of config.toml while a field is being typed in is not overwritten.
func TestSettingsConfigOvertakenByAHandEdit(t *testing.T) {
	t.Parallel()
	s := startMachineSettings(t)
	row := settingRow(t, s.get("/settings?page=reminders"), "config-follow_up_days")
	s.setConfig(strings.Replace(s.configText(), "follow_up_days = 14", "follow_up_days = 21", 1))
	out := s.post("/settings/config", url.Values{"key": {"follow_up_days"}, "value": {"30"}, "was": {hiddenValue(t, row, "was")}})
	says(t, out, "This changed while you were editing", "It is now: 21")
	if !strings.Contains(s.configText(), "follow_up_days = 21") {
		t.Errorf("the hand edit was overwritten: %s", s.configText())
	}
}

// Compact rows are a real rule, not only a class: the list rows draw with the compact
// padding token when the root says dense.
func TestSettingsDensityChangesListRows(t *testing.T) {
	t.Parallel()
	if css := read(t, "../static/screens/lists.css"); !strings.Contains(css, ".dense .queue-row") || !strings.Contains(css, "--row-compact") {
		t.Errorf("lists.css has no compact-row rule:\n%s", css)
	}
}

func TestSettingsAppearanceRefusals(t *testing.T) {
	t.Parallel()
	s := startMachineSettings(t)
	before := s.configText()
	if out := s.post("/settings/config", url.Values{"key": {"follow_up_days"}, "value": {"200"}}); !strings.Contains(out, "Enter whole days, 1 to 90") || !strings.Contains(out, "#status-config-follow_up_days") {
		t.Errorf("an out-of-range Follow-up said %q", out)
	}
	if out := s.post("/settings/config", url.Values{"key": {"theme"}, "value": {"blue"}}); !strings.Contains(out, "System, Light or Dark") {
		t.Errorf("an unknown theme said %q", out)
	}
	if out := s.post("/settings/config", url.Values{"key": {"text_size"}, "value": {"99"}}); !strings.Contains(out, "100 or 120") {
		t.Errorf("an unknown text size said %q", out)
	}
	if s.configText() != before {
		t.Error("a refused config write changed the file")
	}
}

func TestSettingsFoldersAndEditor(t *testing.T) {
	t.Parallel()
	s := startMachineSettings(t)
	page := s.get("/settings?page=folders-and-editor")
	workspace := settingRow(t, page, "workspace")
	says(t, workspace, "Workspace folder", s.root, "start Rolecall with --dir")
	if strings.Contains(workspace, "<button") {
		t.Error("a browser is offered a way to switch the Workspace")
	}
	says(t, settingRow(t, page, "reload"), "Reload files", `hx-post="`+s.base+`/rescan"`)
	// The desktop Settings draw no Harness or Plugin setting: AI clients call Rolecall over
	// MCP. Downloads needs the native app, which can pick a folder.
	for _, label := range []string{"Harness", "Plugin", "Save downloads to"} {
		if strings.Contains(page, label) {
			t.Errorf("Folders and editor draws %s", label)
		}
	}
	// Editing the Editor keeps every other key, the unknown one included.
	says(t, s.post("/settings/config", url.Values{"key": {"editor"}, "value": {"hx"}}), "Saved · Open files with: hx")
	if cfg := s.configText(); !strings.Contains(cfg, `editor = "hx"`) || !strings.Contains(cfg, `notes = "keep me"`) || !strings.Contains(cfg, "follow_up_days = 14") {
		t.Errorf("the Editor write did not land or dropped another key: %s", cfg)
	}
}

// The desktop Settings offer no Harness or Plugin control, even by a hand-typed address: a
// value already in config.toml stays, but nothing here can change it.
func TestSettingsHasNoHarnessOrPluginControl(t *testing.T) {
	t.Parallel()
	s := startMachineSettings(t)
	before := s.configText()
	for _, key := range []string{"harness", "plugin"} {
		if out := s.post("/settings/config", url.Values{"key": {key}, "value": {"changed"}}); !strings.Contains(out, "no such setting") {
			t.Errorf("a %s control still exists: %q", key, out)
		}
	}
	if cfg := s.configText(); cfg != before {
		t.Errorf("a refused Harness or Plugin write changed config.toml: %s", cfg)
	}
}

// The Editor setting warns when the Editor in effect cannot open a file from here.
func TestSettingsEditorWarnsOfTerminalEditors(t *testing.T) {
	t.Parallel()
	onPath := screens.WithExternal(screens.External{Lookup: func(string) bool { return true }})
	page := func(editor string) string {
		t.Helper()
		return startMachineSettingsWith(t, "editor = "+strconv.Quote(editor)+"\n", onPath).get("/settings?page=folders-and-editor")
	}
	windowed := page("code")
	says(t, windowed, "Folders and editor<small>Editor: code</small>")
	if row := settingRow(t, windowed, "config-editor"); strings.Contains(row, "setting-warning") {
		t.Errorf("a windowed Editor carries a warning: %s", row)
	}
	terminal := page("nano")
	says(t, terminal, "Folders and editor<small>Editor needs changing</small>")
	says(t, settingRow(t, terminal, "config-editor"), `value="nano"`, "setting-warning", "nano runs in a terminal", "Choose an editor with its own window")
}

// A save of any config row leaves the hidden keys byte-identical: the desktop never rewrites
// a harness, plugin or downloads value it does not draw.
func TestSettingsSaveLeavesHiddenConfigKeys(t *testing.T) {
	t.Parallel()
	s := startMachineSettingsWith(t, "editor = \"code\"\nharness = \"claude --print\"\nplugin = \"/opt/rolecall/plugin\"\ndownloads = \"/tmp/rolecall-downloads\"\n")
	before := s.configText()
	if out := s.post("/settings/config", url.Values{"key": {"editor"}, "value": {"code --wait"}}); !strings.Contains(out, "Saved · Open files with") {
		t.Fatalf("saving the Editor said %q", out)
	}
	after := s.configText()
	configLine := func(text, key string) string {
		for _, l := range strings.Split(text, "\n") {
			if strings.HasPrefix(l, key+" = ") {
				return l
			}
		}
		return ""
	}
	for _, key := range []string{"harness", "plugin", "downloads", "notes"} {
		if got, want := configLine(after, key), configLine(before, key); want == "" {
			t.Fatalf("the fixture has no %s line", key)
		} else if got != want {
			t.Errorf("%s changed on a save: %q, want %q", key, got, want)
		}
	}
}

func TestSettingsConfigBrokenReported(t *testing.T) {
	t.Parallel()
	s := startMachineSettings(t)
	const bad = "theme = [\n"
	s.setConfig(bad)
	page := s.get("/settings?page=appearance")
	if !strings.Contains(page, "Settings could not reload") || !strings.Contains(page, "config.toml") || !strings.Contains(page, "line 1") {
		t.Errorf("a broken config.toml is not reported with its file and line: %s", page)
	}
	// The pages kept in the Workspace still open.
	says(t, s.get("/settings?page=tracks"), "Open SWE")
	if out := s.post("/settings/config", url.Values{"key": {"theme"}, "value": {"dark"}}); !strings.Contains(out, "config.toml") {
		t.Errorf("a write to a broken config.toml said %q", out)
	}
	if s.configText() != bad {
		t.Error("a write to a broken config.toml changed it")
	}
}

// A hand-edited value no page can use falls back to its default and is reported, without
// leaving the page unreadable.
func TestSettingsInvalidConfigValuesFallBack(t *testing.T) {
	t.Parallel()
	s := startMachineSettings(t)
	s.setConfig("workspace = " + strconv.Quote(s.root) + "\ntheme = \"blue\"\ntext_size = 99\nfollow_up_days = 200\nnotes = \"keep me\"\n")
	page := s.get("/settings?page=appearance")
	if !strings.Contains(page, "System") || !strings.Contains(page, "100%") {
		t.Errorf("Appearance did not fall back to the defaults: %s", page)
	}
	if !strings.Contains(page, "is not system, light or dark") || !strings.Contains(page, "is not 100 or 120") {
		t.Errorf("the invalid values are not reported: %s", page)
	}
	if today := s.get("/today"); !strings.Contains(today, `<html lang="en">`) {
		t.Errorf("an invalid theme still changed the root: %s", today)
	}
	says(t, settingRow(t, s.get("/settings?page=reminders"), "config-follow_up_days"), `value="90"`, "setting-warning")
}

// With no Editor of their own set, the Owner is told which one opens files and why.
func TestSettingsEditorSaysWhatIsUsedInstead(t *testing.T) {
	onPath := screens.WithExternal(screens.External{Lookup: func(string) bool { return true }})
	for _, c := range []struct {
		name, lines, visual, editor, typed, using string
	}{
		{"config", "editor = \"nvim\"\n", "code --wait", "nano", "nvim", ""},
		{"visual", "", "code --wait", "nano", "", "Now using code --wait, from $VISUAL."},
		{"editor", "", "", "nano", "", "Now using nano, from $EDITOR."},
		{"default", "", "", "", "", "Now using vi."},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("VISUAL", c.visual)
			t.Setenv("EDITOR", c.editor)
			row := settingRow(t, startMachineSettingsWith(t, c.lines, onPath).get("/settings?page=folders-and-editor"), "config-editor")
			says(t, row, `name="value" value="`+c.typed+`"`, c.using)
			if c.using == "" && strings.Contains(row, "Now using") || strings.Contains(row, "can’t find") {
				t.Errorf("the Editor setting = %s", row)
			}
		})
	}
}

// An Editor that is not on PATH carries a warning, and a save still goes through.
func TestSettingsEditorWarnsWhenNotOnPath(t *testing.T) {
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "")
	missing := screens.WithExternal(screens.External{Lookup: func(name string) bool { return name != "nowhere-edit" }})
	s := startMachineSettingsWith(t, "editor = \"nowhere-edit --wait\"\n", missing)
	says(t, settingRow(t, s.get("/settings?page=folders-and-editor"), "config-editor"), "setting-warning", "can’t find nowhere-edit --wait on this computer")
	says(t, s.post("/settings/config", url.Values{"key": {"editor"}, "value": {"nowhere-edit --wait"}}), "Saved · Open files with")
}

func TestSettingsThemeWriteTellsTheHost(t *testing.T) {
	t.Parallel()
	h := &fakeHost{}
	s := startMachineSettingsWith(t, "editor = \"nvim\"\n", screens.WithHost(h))

	if out := s.post("/settings/config", url.Values{"key": {"theme"}, "value": {"dark"}}); !strings.Contains(out, "Saved · Theme: Dark") {
		t.Fatalf("the theme write answered %q", out)
	}
	if !slices.Equal(h.appearances, []string{"dark"}) {
		t.Fatalf("host appearances after saving dark = %v, want [dark]", h.appearances)
	}

	// A refused value and a different setting never reach the host.
	s.post("/settings/config", url.Values{"key": {"theme"}, "value": {"blue"}})
	s.post("/settings/config", url.Values{"key": {"text_size"}, "value": {"125"}})
	if !slices.Equal(h.appearances, []string{"dark"}) {
		t.Errorf("host appearances after a refused value = %v, want [dark]", h.appearances)
	}

	// Each further save reaches the host, "system" included.
	s.post("/settings/config", url.Values{"key": {"theme"}, "value": {"light"}})
	s.post("/settings/config", url.Values{"key": {"theme"}, "value": {"system"}})
	if !slices.Equal(h.appearances, []string{"dark", "light", "system"}) {
		t.Errorf("host appearances = %v, want [dark light system]", h.appearances)
	}
}

func TestSettingsThemeWriteSurvivesAHostError(t *testing.T) {
	t.Parallel()
	h := &fakeHost{appearanceErr: errors.New("no window")}
	s := startMachineSettingsWith(t, "editor = \"nvim\"\n", screens.WithHost(h))
	if out := s.post("/settings/config", url.Values{"key": {"theme"}, "value": {"light"}}); !strings.Contains(out, "Saved · Theme: Light") {
		t.Errorf("the theme write answered %q", out)
	}
	if !strings.Contains(s.configText(), `theme = "light"`) {
		t.Errorf("the theme was not saved when the host failed: %s", s.configText())
	}
	if len(h.appearances) != 1 {
		t.Errorf("host appearances = %v, want one call", h.appearances)
	}
}

func TestSettingsThemeWriteWithoutAHost(t *testing.T) {
	t.Parallel()
	s := startMachineSettings(t)
	if out := s.post("/settings/config", url.Values{"key": {"theme"}, "value": {"dark"}}); !strings.Contains(out, "Saved · Theme: Dark") {
		t.Errorf("the theme write answered %q", out)
	}
	if !strings.Contains(s.configText(), `theme = "dark"`) {
		t.Errorf("the theme was not saved without a host: %s", s.configText())
	}
}
