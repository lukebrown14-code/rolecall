package web_test

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/web"
)

// rest is one Settings run whose config.toml lives in its own XDG config dir, so the tests
// never touch the developer's own file. It is the first half's harness (settings) plus the
// config path.
type rest struct {
	*settings
	configPath string
}

// restStart is settingsStart with a config.toml this test owns: an Editor, a Follow-up
// period and a key rolecall does not know, all kept by a write.
func restStart(t *testing.T) *rest {
	t.Helper()
	return restStartWith(t, "editor = \"nvim\"\n")
}

// restStartWith is restStart with the given lines in place of the Editor line, and more
// options for the server.
func restStartWith(t *testing.T, lines string, opts ...web.Option) *rest {
	t.Helper()
	root := filepath.Join(t.TempDir(), "workspace")
	if err := os.CopyFS(root, os.DirFS(fixture)); err != nil {
		t.Fatal(err)
	}
	home := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(home, "config"))
	path := config.Path(home)
	if err := config.Ensure(path); err != nil {
		t.Fatal(err)
	}
	body := "# fixture machine settings\nworkspace = " + strconv.Quote(root) + "\nfollow_up_days = 14\n" + lines + "notes = \"keep me\"\n"
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	opts = append([]web.Option{web.WithFollowUpDays(14), web.WithMachine(web.Machine{Path: path,
		Read: func() (config.Config, error) { return config.Load(home, root) }})}, opts...)
	r := startIn(t, root, opts...)
	cookie := r.signIn()
	page := r.page("/today")
	m := pageToken.FindStringSubmatch(page)
	if m == nil {
		t.Fatal("no page token")
	}
	return &rest{settings: &settings{run: r, root: root, cookie: cookie, token: m[1]}, configPath: path}
}

// configText is config.toml as it stands.
func (r *rest) configText() string {
	r.t.Helper()
	b, err := os.ReadFile(r.configPath)
	if err != nil {
		r.t.Fatal(err)
	}
	return string(b)
}

// setConfig replaces config.toml, as a hand edit or another tab would.
func (r *rest) setConfig(text string) {
	r.t.Helper()
	if err := os.WriteFile(r.configPath, []byte(text), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

// under reads a file of the Workspace by its path below the root.
func (r *rest) under(rel string) string {
	r.t.Helper()
	b, err := os.ReadFile(filepath.Join(r.root, rel))
	if err != nil {
		r.t.Fatal(err)
	}
	return string(b)
}

func TestSettingsDocumentsRowsAndWrites(t *testing.T) {
	s := restStart(t)
	page := s.get("/settings?group=Documents")
	for _, label := range []string{"Cover letter maximum", "Cover letter minimum", "Key Skills minimum", "Key Skills maximum"} {
		if !strings.Contains(page, label) {
			t.Errorf("Documents has no %q row", label)
		}
	}
	// The fixture sets no gates, so the defaults show, with their unit.
	if !strings.Contains(page, "350 words") || !strings.Contains(page, "8 skills") {
		t.Errorf("Documents does not show the default gates: %s", page)
	}
	if out := s.post("/settings/gate", url.Values{"key": {"keySkillsMax"}, "value": {"15"}}); !strings.Contains(out, "Saved Key Skills maximum: 15 skills") {
		t.Errorf("saving a gate said %q", out)
	}
	if ws := s.file(); !strings.Contains(ws, `"keySkillsMax": 15`) {
		t.Errorf("the gate did not land: %s", ws)
	}
	// A refused value keeps what was typed and says how to fix it.
	before := s.file()
	out := s.post("/settings/gate", url.Values{"key": {"letterWordCap"}, "value": {"10"}})
	if s.file() != before {
		t.Error("a refused gate wrote the file")
	}
	if !strings.Contains(out, "above the minimum") || !strings.Contains(out, `value="10"`) {
		t.Errorf("the refusal does not keep the typed value and the fix: %s", out)
	}
	// Undo puts the old value back through the same writer.
	out = s.post("/settings/gate", url.Values{"key": {"keySkillsMax"}, "value": {"12"}})
	if out = s.post("/undo?n="+undoSeq(t, out), nil); !strings.Contains(out, "Undone ·") {
		t.Errorf("the gate undo said %q", out)
	}
	if ws := s.file(); !strings.Contains(ws, `"keySkillsMax": 15`) {
		t.Errorf("the undo did not put the old value back: %s", ws)
	}
}

// A gate write is refused when workspace.json changed since the form was drawn.
func TestSettingsGateRefusedWhenFileChanged(t *testing.T) {
	s := restStart(t)
	form := s.get("/settings/gate?key=letterWordMin")
	rev := hiddenValue(t, form, "rev")
	other := strings.Replace(s.file(), `"SWE"`, `"SWE2"`, 1)
	s.write(other)
	out := s.post("/settings/gate", url.Values{"key": {"letterWordMin"}, "value": {"200"}, "rev": {rev}})
	if !strings.Contains(out, "changed since it was read") {
		t.Errorf("the write was not refused: %s", out)
	}
	if !strings.Contains(out, `value="200"`) {
		t.Error("the refused form did not keep the typed value")
	}
	if s.file() != other {
		t.Error("the refused write changed the file")
	}
}

func TestSettingsTrackingRows(t *testing.T) {
	s := restStart(t)
	page := s.get("/settings?group=Tracking")
	for _, label := range []string{"SWE", "Platform", "Unknown", "add a Track", "Rename", "Move up", "Follow-up due after", "Reminders", "config.toml"} {
		if !strings.Contains(page, label) {
			t.Errorf("Tracking has no %q:\n%s", label, page)
		}
	}
	// An Application's Track that workspace.json does not list is offered for adoption.
	if !strings.Contains(page, "not listed") || !strings.Contains(page, "Add to Tracks") {
		t.Error("Tracking does not offer to add an unlisted Track")
	}
	if !strings.Contains(page, "14 days") {
		t.Errorf("Tracking does not show the fixture's Follow-up period: %s", page)
	}
}

func TestSettingsTrackAddAdoptReorderRemove(t *testing.T) {
	s := restStart(t)
	// Add a Track, then undo it.
	out := s.post("/settings/track/add", url.Values{"name": {"Data"}})
	if !strings.Contains(out, "Added Track Data") {
		t.Errorf("adding a Track said %q", out)
	}
	if ws := s.file(); !strings.Contains(ws, `"Data"`) {
		t.Errorf("the Track did not land: %s", ws)
	}
	if out = s.post("/undo?n="+undoSeq(t, out), nil); !strings.Contains(out, "Undone ·") {
		t.Errorf("the add undo said %q", out)
	}
	if ws := s.file(); strings.Contains(ws, `"Data"`) {
		t.Errorf("the undo did not remove the Track: %s", ws)
	}
	// A name that differs from a listed Track only by case is refused.
	before := s.file()
	if out := s.post("/settings/track/add", url.Values{"name": {"swe"}}); !strings.Contains(out, "already exists") {
		t.Errorf("a case twin Track said %q", out)
	}
	if s.file() != before {
		t.Error("a refused Track wrote the file")
	}
	// Adopt a Track only Applications name.
	if out := s.post("/settings/track/adopt", url.Values{"name": {"Unknown"}}); !strings.Contains(out, "Added Track Unknown") {
		t.Errorf("adopting Unknown said %q", out)
	}
	if ws := s.file(); !strings.Contains(ws, `"Unknown"`) {
		t.Errorf("Unknown was not adopted: %s", ws)
	}
	// Reorder: Move up puts the second Track first.
	if out := s.post("/settings/track/move", url.Values{"name": {"Platform"}}); !strings.Contains(out, "Moved Track Platform") {
		t.Errorf("moving a Track said %q", out)
	}
	if ws := s.file(); !strings.Contains(ws, "\"tracks\": [\n    \"Platform\",\n    \"SWE\"") {
		t.Errorf("the reorder did not land: %s", ws)
	}
	// A Track in use cannot be removed; an empty one can.
	before = s.file()
	if out := s.post("/settings/track/remove", url.Values{"name": {"SWE"}}); !strings.Contains(out, "is used by") || !strings.Contains(out, "move them to another Track first") {
		t.Errorf("removing a Track in use said %q", out)
	}
	if s.file() != before {
		t.Error("a refused removal wrote the file")
	}
	s.post("/settings/track/add", url.Values{"name": {"Data"}})
	if out := s.post("/settings/track/remove", url.Values{"name": {"Data"}}); !strings.Contains(out, "Removed Track Data") {
		t.Errorf("removing an empty Track said %q", out)
	}
}

// A rename reviews what it will touch, then rewrites every meta.yml on the Track.
func TestSettingsTrackRenameRewritesMeta(t *testing.T) {
	s := restStart(t)
	form := s.get("/settings/track/rename?name=SWE")
	if !strings.Contains(form, "New name") {
		t.Fatalf("the rename form is missing:\n%s", form)
	}
	before := s.file()
	review := s.post("/settings/track/rename", url.Values{"old": {"SWE"}, "name": {"Engineering"}})
	if !strings.Contains(review, "Applications change their Track, archived") || !strings.Contains(review, "cannot be undone") {
		t.Errorf("the rename review does not name the affected count: %s", review)
	}
	if s.file() != before {
		t.Error("the review wrote workspace.json")
	}
	out := s.post("/settings/track/rename", url.Values{"old": {"SWE"}, "name": {"Engineering"}, "confirm": {"1"}})
	if !strings.Contains(out, "Renamed SWE to Engineering") {
		t.Errorf("the rename said %q", out)
	}
	if ws := s.file(); !strings.Contains(ws, `"Engineering"`) || strings.Contains(ws, `"SWE"`) {
		t.Errorf("workspace.json was not rewritten: %s", ws)
	}
	if meta := s.under("jobs/SWE/docs-ready/meta.yml"); !strings.Contains(meta, `track: "Engineering"`) {
		t.Errorf("meta.yml was not rewritten:\n%s", meta)
	}
	// A rename to a case twin of another Track is refused.
	before = s.file()
	if out := s.post("/settings/track/rename", url.Values{"old": {"Engineering"}, "name": {"platform"}}); !strings.Contains(out, "already exists") {
		t.Errorf("a case twin rename said %q", out)
	}
	if s.file() != before {
		t.Error("a refused rename wrote the file")
	}
}

func TestSettingsAppearanceRowsAndRootClass(t *testing.T) {
	s := restStart(t)
	page := s.get("/settings?group=Appearance")
	for _, label := range []string{"Theme", "Text size", "List density"} {
		if !strings.Contains(page, label) {
			t.Errorf("Appearance has no %q row", label)
		}
	}
	if !strings.Contains(page, "System") || !strings.Contains(page, "100%") || !strings.Contains(page, "Comfortable") {
		t.Errorf("Appearance does not show the defaults: %s", page)
	}
	// The default theme draws no root class: the system setting decides.
	if today := s.get("/today"); !strings.Contains(today, `<html lang="en">`) {
		t.Errorf("the default page does not carry the bare root: %s", today)
	}
	// An Appearance write reloads the page so the root changes at once, and keeps unknown keys.
	if out := s.post("/settings/config", url.Values{"key": {"theme"}, "value": {"dark"}}); out != "" {
		t.Errorf("the theme write answered %q, want a reload", out)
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

// Compact rows are a real rule, not only a class: the list rows draw with the compact
// padding token when the root says dense.
func TestSettingsDensityChangesListRows(t *testing.T) {
	t.Parallel()
	if css := read(t, "../static/screens/lists.css"); !strings.Contains(css, ".dense .queue-row") || !strings.Contains(css, "--row-compact") {
		t.Errorf("lists.css has no compact-row rule:\n%s", css)
	}
}

func TestSettingsAppearanceRefusals(t *testing.T) {
	s := restStart(t)
	before := s.configText()
	if out := s.post("/settings/config", url.Values{"key": {"follow_up_days"}, "value": {"200"}}); !strings.Contains(out, "Enter whole days, 1 to 90") || !strings.Contains(out, `value="200"`) {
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

// A change in Settings reaches Stats without a restart: serve reads follow_up_days once,
// and the page re-reads config.toml on every draw.
func TestSettingsFollowUpDaysTakeEffectWithoutRestart(t *testing.T) {
	s := restStart(t)
	if page := s.get("/stats"); !strings.Contains(page, "14 day window") {
		t.Fatalf("Stats does not start on 14 days: %s", page)
	}
	if out := s.post("/settings/config", url.Values{"key": {"follow_up_days"}, "value": {"30"}}); !strings.Contains(out, "Saved Follow-up due after: 30 days") {
		t.Errorf("saving Follow-up days said %q", out)
	}
	if page := s.get("/stats"); !strings.Contains(page, "30 day window") {
		t.Errorf("Stats still counts the old period after the save: %s", page)
	}
}

func TestSettingsThisMachineRows(t *testing.T) {
	s := restStart(t)
	page := s.get("/settings?group=This%20machine")
	if !strings.Contains(page, s.root) {
		t.Error("This machine does not show the Workspace path")
	}
	if !strings.Contains(page, "fixed this session") {
		t.Error("the Workspace row is not marked read-only")
	}
	if !strings.Contains(page, "<strong>Editor</strong>") {
		t.Error("This machine has no Editor row")
	}
	// The desktop Settings draw no Harness, Plugin or Downloads row: the approved design has
	// no Harness controls (AI clients call Rolecall over MCP), and Downloads waits for a
	// native app that can offer Download all.
	for _, label := range []string{"Harness", "Plugin", "Downloads"} {
		if strings.Contains(page, "<strong>"+label+"</strong>") {
			t.Errorf("This machine still draws a %s row", label)
		}
	}
	if strings.Contains(page, "Open Harness") || strings.Contains(page, "Open in Harness") {
		t.Error("This machine offers a button that opens a Harness")
	}
	// Editing the Editor keeps every other key, the unknown one included.
	if out := s.post("/settings/config", url.Values{"key": {"editor"}, "value": {"hx"}}); !strings.Contains(out, "Saved Editor: hx") {
		t.Errorf("saving the Editor said %q", out)
	}
	if cfg := s.configText(); !strings.Contains(cfg, `editor = "hx"`) || !strings.Contains(cfg, `notes = "keep me"`) || !strings.Contains(cfg, "follow_up_days = 14") {
		t.Errorf("the Editor write did not land or dropped another key: %s", cfg)
	}
}

// The desktop Settings offer no Harness or Plugin control, even by a hand-typed address: a
// value already in config.toml stays, but nothing here can change it.
func TestSettingsHasNoHarnessOrPluginControl(t *testing.T) {
	s := restStart(t)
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

// The Editor row says plainly that a terminal Editor cannot open from here, and warns on the
// row when the Editor in effect is one.
func TestSettingsEditorRowExplainsTerminalEditors(t *testing.T) {
	onPath := web.WithExternal(web.External{Lookup: func(string) bool { return true }})
	row := func(editor string) string {
		t.Helper()
		s := restStartWith(t, "editor = "+strconv.Quote(editor)+"\n", onPath)
		return between(t, s.get("/settings?group=This%20machine"), "<strong>Editor</strong>", "</div>")
	}
	windowed := row("code")
	if !strings.Contains(windowed, "Choose an Editor that opens in its own window. Terminal editors (vi, nano) cannot open from here.") {
		t.Errorf("the Editor row does not explain terminal editors: %s", windowed)
	}
	if strings.Contains(windowed, `<small class="error-text">`) {
		t.Errorf("a windowed Editor carries a terminal warning: %s", windowed)
	}
	terminal := row("nano")
	if !strings.Contains(terminal, `<small class="error-text">Choose an Editor that opens in its own window. Terminal editors (vi, nano) cannot open from here.</small>`) {
		t.Errorf("a terminal Editor is not warned about on its row: %s", terminal)
	}
}

// A save of any config row leaves the hidden keys byte-identical: the desktop never rewrites
// a harness, plugin or downloads value it does not draw.
func TestSettingsSaveLeavesHiddenConfigKeys(t *testing.T) {
	s := restStartWith(t, "editor = \"code\"\nharness = \"claude --print\"\nplugin = \"/opt/rolecall/plugin\"\ndownloads = \"/tmp/rolecall-downloads\"\n")
	before := s.configText()
	if out := s.post("/settings/config", url.Values{"key": {"editor"}, "value": {"code --wait"}}); !strings.Contains(out, "Saved Editor") {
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
	s := restStart(t)
	const bad = "theme = [\n"
	s.setConfig(bad)
	page := s.get("/settings?group=Appearance")
	if !strings.Contains(page, "Settings could not reload") || !strings.Contains(page, "config.toml") || !strings.Contains(page, "line 1") {
		t.Errorf("a broken config.toml is not reported with its file and line: %s", page)
	}
	// Tracking still draws the Tracks, with the reason on the Follow-up row.
	tracking := s.get("/settings?group=Tracking")
	if !strings.Contains(tracking, "SWE") || !strings.Contains(tracking, "config.toml") {
		t.Errorf("Tracking does not survive a broken config.toml: %s", tracking)
	}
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
	s := restStart(t)
	s.setConfig("workspace = " + strconv.Quote(s.root) + "\ntheme = \"blue\"\ntext_size = 99\nfollow_up_days = 200\nnotes = \"keep me\"\n")
	page := s.get("/settings?group=Appearance")
	if !strings.Contains(page, "System") || !strings.Contains(page, "100%") {
		t.Errorf("Appearance did not fall back to the defaults: %s", page)
	}
	if !strings.Contains(page, "is not system, light or dark") || !strings.Contains(page, "is not 100 or 120") {
		t.Errorf("the invalid values are not reported: %s", page)
	}
	if today := s.get("/today"); !strings.Contains(today, `<html lang="en">`) {
		t.Errorf("an invalid theme still changed the root: %s", today)
	}
	if tracking := s.get("/settings?group=Tracking"); !strings.Contains(tracking, "90 days") {
		t.Errorf("the clamped Follow-up days are not shown: %s", tracking)
	}
}

// The Editor row shows the Editor in effect and where it comes from, never "not set".
func TestSettingsEditorRowShowsTheEffectiveEditorAndItsSource(t *testing.T) {
	onPath := web.WithExternal(web.External{Lookup: func(string) bool { return true }})
	for _, c := range []struct {
		name, lines, visual, editor, value, source string
	}{
		{"config", "editor = \"nvim\"\n", "code --wait", "nano", "nvim", "config.toml"},
		{"visual", "", "code --wait", "nano", "code --wait", "$VISUAL"},
		{"editor", "", "", "nano", "nano", "$EDITOR"},
		{"default", "", "", "", "vi", "default"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("VISUAL", c.visual)
			t.Setenv("EDITOR", c.editor)
			page := restStartWith(t, c.lines, onPath).get("/settings?group=This%20machine")
			row := between(t, page, "<strong>Editor</strong>", "</div>")
			if !strings.Contains(row, "<span>"+c.value+"</span>") || !strings.Contains(row, "<small>"+c.source+"</small>") {
				t.Errorf("the Editor row = %s, want %s from %s", row, c.value, c.source)
			}
			if strings.Contains(row, "not set") || strings.Contains(row, "not found on PATH") {
				t.Errorf("the Editor row = %s", row)
			}
		})
	}
}

// An Editor that is not on PATH carries a warning, and a save still goes through.
func TestSettingsEditorRowWarnsWhenNotOnPath(t *testing.T) {
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "")
	missing := web.WithExternal(web.External{Lookup: func(name string) bool { return name != "nowhere-edit" }})
	s := restStartWith(t, "editor = \"nowhere-edit --wait\"\n", missing)
	row := between(t, s.get("/settings?group=This%20machine"), "<strong>Editor</strong>", "</div>\n</div>")
	if !strings.Contains(row, `<small class="error-text">not found on PATH</small>`) {
		t.Errorf("the Editor row does not warn: %s", row)
	}
	if out := s.post("/settings/config", url.Values{"key": {"editor"}, "value": {"nowhere-edit --wait"}}); !strings.Contains(out, "Saved Editor") {
		t.Errorf("a save of an Editor not on PATH said %q", out)
	}
}

// A Track's row says how its count adds up, and the Track in use dialog opens from Remove.
func TestSettingsTrackRowBreakdownAndTrackInUseDialog(t *testing.T) {
	s := restStart(t)
	page := s.get("/settings?group=Tracking")
	row := between(t, page, "<strong>SWE</strong>", "</div>\n</div>")
	if !strings.Contains(row, "14 applications · 9 active · 2 closed · 2 dismissed · 1 unreadable") {
		t.Errorf("the SWE row does not break its count down: %s", row)
	}
	// Remove on a Track in use opens the dialog rather than posting.
	if !strings.Contains(row, `hx-get="`+s.base+`/settings/track/in-use?name=SWE"`) || strings.Contains(row, "/settings/track/remove") {
		t.Errorf("Remove on a Track in use does not open its dialog: %s", row)
	}
	dialog := s.get("/settings/track/in-use?name=SWE")
	for _, want := range []string{"Track in use", "SWE · 14 applications including ", "more", "View applications", "Dismissed", "unreadable"} {
		if !strings.Contains(dialog, want) {
			t.Errorf("the Track in use dialog lacks %q: %s", want, dialog)
		}
	}
	view := address(t, dialog, "href", "/search")
	if !strings.Contains(view, "track=t%3ASWE") {
		t.Errorf("View applications goes to %s, want the list filtered to SWE", view)
	}
	if list := s.get(strings.TrimPrefix(view, s.base)); !strings.Contains(list, "SWE") {
		t.Errorf("the filtered list: %s", list)
	}
	// An unused Track still removes at once, and a stale page cannot remove one in use.
	if other := s.get("/settings/track/in-use?name=Nowhere"); !strings.Contains(other, "no such Track") {
		t.Errorf("an unknown Track said %q", other)
	}
}

// A group with nothing in it says what goes there, not only offers Add.
func TestSettingsEmptyTracksAndSourcesSayWhatGoesThere(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t)
	writeFile(t, filepath.Join(root, "workspace.json"), `{"tracks":[],"sources":[]}`)
	s := startLists(t, root)
	for group, want := range map[string]string{
		"Tracking": "No Tracks yet. A Track groups related roles",
		"Sources":  "No Sources yet. A Source is a job board",
	} {
		page := s.get("/settings?group="+group, "")
		if !strings.Contains(page, want) {
			t.Errorf("%s says nothing about being empty: %s", group, page)
		}
	}
}

func TestResumePageTargetInDocumentsSettings(t *testing.T) {
	s := restStart(t)
	says(t, s.get("/settings?group=Documents"), "Resume page target", "2 pages")
	says(t, s.post("/settings/gate", url.Values{"key": {"resumePageTarget"}, "value": {"3"}}), "Saved Resume page target: 3 pages")
	says(t, s.post("/settings/gate", url.Values{"key": {"resumePageTarget"}, "value": {"0"}}), "enter a page target from 1 to 10")
	says(t, s.get("/settings?group=Documents"), "3 pages")
}

func TestSettingsThemeWriteTellsTheHost(t *testing.T) {
	h := &fakeHost{}
	s := restStartWith(t, "editor = \"nvim\"\n", web.WithHost(h))

	if out := s.post("/settings/config", url.Values{"key": {"theme"}, "value": {"dark"}}); out != "" {
		t.Fatalf("the theme write answered %q, want a reload", out)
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
	h := &fakeHost{appearanceErr: errors.New("no window")}
	s := restStartWith(t, "editor = \"nvim\"\n", web.WithHost(h))
	if out := s.post("/settings/config", url.Values{"key": {"theme"}, "value": {"light"}}); out != "" {
		t.Errorf("the theme write answered %q, want a reload", out)
	}
	if !strings.Contains(s.configText(), `theme = "light"`) {
		t.Errorf("the theme was not saved when the host failed: %s", s.configText())
	}
	if len(h.appearances) != 1 {
		t.Errorf("host appearances = %v, want one call", h.appearances)
	}
}

func TestSettingsThemeWriteWithoutAHost(t *testing.T) {
	s := restStart(t)
	if out := s.post("/settings/config", url.Values{"key": {"theme"}, "value": {"dark"}}); out != "" {
		t.Errorf("the theme write answered %q, want a reload", out)
	}
	if !strings.Contains(s.configText(), `theme = "dark"`) {
		t.Errorf("the theme was not saved without a host: %s", s.configText())
	}
}
