package screens_test

import (
	"net/url"
	"os"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
)

// config.toml's other writer is a hand editor. Undo compares what the file says, not what
// Rolecall makes of it: 90 and 91 days both load as 90.
func TestUndoConfigAfterAHandEdit(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		lines, key, value string
		from, to          string
		refused           bool
	}{
		"another setting":        {"", "follow_up_days", "90", "keep me", "mine", false},
		"beside nan":             {"score = nan\n", "follow_up_days", "90", "keep me", "mine", false},
		"loads the same":         {"", "follow_up_days", "90", "follow_up_days = 90", "follow_up_days = 91", true},
		"taken out":              {"compact_rows = true\n", "compact_rows", "false", "compact_rows = false\n", "", true},
		"was not there, touched": {"", "theme", "dark", `"dark"`, `"light"`, true},
		"was not there":          {"", "theme", "dark", "keep me", "mine", false},
	} {
		t.Run(name, func(t *testing.T) {
			s := startMachineSettingsWith(t, c.lines)
			before := s.configText()
			out := s.post("/settings/config", url.Values{"key": {c.key}, "value": {c.value}})
			edited := strings.Replace(s.configText(), c.from, c.to, 1)
			s.setConfig(edited)
			answer, want := s.undo(out), edited
			if c.refused {
				says(t, answer, "has changed since")
			} else {
				says(t, answer, "Undone ·")
				want = strings.Replace(before, c.from, c.to, 1)
			}
			if got := s.configText(); got != want {
				t.Errorf("after Undo:\n%s\nwant:\n%s", got, want)
			}
		})
	}
}

func TestSettingsEditorOnTwoLinesLeavesAFileThatLoads(t *testing.T) {
	t.Parallel()
	s := startMachineSettings(t)
	s.post("/settings/config", url.Values{"key": {"editor"}, "value": {"code\n--wait"}})
	says(t, s.get("/settings?page=folders-and-editor"), "--wait")
	says(t, s.configText(), `editor = "code\n--wait"`)
}

// hookHost has a hand editor save config.toml at a point the screen reaches.
type hookHost struct {
	*fakeHost
	onAppearance func()
}

func (h *hookHost) SetAppearance(mode string) error {
	if h.onAppearance != nil {
		h.onAppearance()
		h.onAppearance = nil
	}
	return h.fakeHost.SetAppearance(mode)
}

func TestUndoConfigDoesNotTakeAHandEditForItsOwn(t *testing.T) {
	t.Parallel()
	host := &hookHost{fakeHost: &fakeHost{}}
	s := startMachineSettingsWith(t, "", screens.WithHost(host))
	host.onAppearance = func() {
		s.setConfig(strings.Replace(s.configText(), `theme = "dark"`, `theme = "light"`, 1))
	}
	out := s.post("/settings/config", url.Values{"key": {"theme"}, "value": {"dark"}})
	says(t, s.undo(out), "has changed since")
	says(t, s.configText(), `theme = "light"`)
}

// A config.toml that breaks while the app is open is never written, and each refusal says how
// to repair it. Undo is there once it is.
func TestUndoConfigAfterTheFileBreaks(t *testing.T) {
	t.Parallel()
	s := startMachineSettings(t)
	before := s.configText()
	out := s.post("/settings/config", url.Values{"key": {"follow_up_days"}, "value": {"90"}})
	saved := s.configText()
	broken := saved + "theme = \n"
	s.setConfig(broken)
	const repair = "Fix this file in your editor, then try again. Rolecall will not overwrite your config.toml."
	says(t, s.undo(out), "config.toml line", repair)
	says(t, s.post("/settings/config", url.Values{"key": {"follow_up_days"}, "value": {"30"}}), "config.toml line", repair)
	if got := s.configText(); got != broken {
		t.Errorf("the broken file was written:\n%s", got)
	}
	s.setConfig(saved)
	says(t, s.undo(out), "Undone ·")
	if got := s.configText(); got != before {
		t.Errorf("after Undo:\n%s\nwant:\n%s", got, before)
	}
}

// The file breaks while the folder picker is open, after the screen has read it.
func TestDownloadsFolderSaysHowToRepairABrokenConfig(t *testing.T) {
	t.Parallel()
	host := &mutatingHost{fakeHost: &fakeHost{picks: []folderPick{{path: t.TempDir(), ok: true}}}}
	e := startDownloadsWith(t, workspaceWith(t), host)
	host.onPick = func() {
		must(t, os.WriteFile(e.configPath, []byte(e.configText()+"theme = \n"), 0o600))
	}
	_, body := e.postStatus("/settings/downloads/pick", nil)
	says(t, body, "config.toml line", "Fix this file in your editor, then try again.")
}

// The folder picker stays open while another writer chooses a folder: Undo goes back to
// theirs, and once they have chosen again it leaves that.
func TestUndoDownloadsFolder(t *testing.T) {
	t.Parallel()
	theirs, mine := t.TempDir(), t.TempDir()
	inFile := func(path string) string { return strings.ReplaceAll(path, `\`, `\\`) } // as TOML holds a Windows path
	host := &mutatingHost{fakeHost: &fakeHost{picks: []folderPick{{path: mine, ok: true}, {path: mine, ok: true}, {path: mine, ok: true}}}}
	e := startDownloadsWith(t, workspaceWith(t), host)
	pick := func() string {
		_, body := e.postStatus("/settings/downloads/pick", nil)
		return body
	}
	undo := func(answer string) string {
		_, body := e.postStatus("/undo?n="+undoSeq(t, answer), nil)
		return body
	}
	host.onPick = func() {
		must(t, os.WriteFile(e.configPath, []byte(e.configText()+"downloads = \""+inFile(theirs)+"\"\n"), 0o600))
	}
	out := pick()
	host.onPick = nil
	if again := pick(); strings.Contains(again, "/undo?n=") && undoSeq(t, again) != undoSeq(t, out) {
		t.Errorf("choosing the same folder offers a new Undo:\n%s", again)
	}
	says(t, undo(out), "Undone · Downloads folder back to "+theirs)
	says(t, e.configText(), inFile(theirs))
	out = pick()
	must(t, os.WriteFile(e.configPath, []byte(strings.Replace(e.configText(), inFile(mine), inFile(theirs), 1)), 0o600))
	says(t, undo(out), "has changed since")
	says(t, e.configText(), inFile(theirs))
}

func TestUnchangedProfileSectionKeepsTheEarlierUndo(t *testing.T) {
	t.Parallel()
	root := profileWorkspace(t, starterMaster, nil)
	s := startLists(t, root)
	save := func() string {
		action, was := sectionForm(t, s, "Experience")
		return s.form(action, url.Values{"text": {"### Acme\n\n- Built it"}, "was": {was}})
	}
	undo := address(t, save(), "hx-post", "/undo")
	if again := save(); strings.Contains(again, "/undo?n=") && address(t, again, "hx-post", "/undo") != undo {
		t.Errorf("an identical save offers a new Undo:\n%s", again)
	}
	s.form(undo, nil)
	if got := masterProfile(t, root); got != starterMaster {
		t.Errorf("after Undo =\n%q\nwant\n%q", got, starterMaster)
	}
}
