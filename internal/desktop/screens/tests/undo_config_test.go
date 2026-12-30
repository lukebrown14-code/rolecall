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
	for name, c := range map[string]struct {
		lines, key, value string
		from, to          string
		refused           bool
	}{
		"another setting":        {"", "follow_up_days", "90", "keep me", "mine", false},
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
	s := startMachineSettings(t)
	s.post("/settings/config", url.Values{"key": {"editor"}, "value": {"code\n--wait"}})
	says(t, s.get("/settings?page=folders-and-editor"), "--wait")
	says(t, s.configText(), `editor = "code\u000A--wait"`)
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
	host := &hookHost{fakeHost: &fakeHost{}}
	s := startMachineSettingsWith(t, "", screens.WithHost(host))
	host.onAppearance = func() {
		s.setConfig(strings.Replace(s.configText(), `theme = "dark"`, `theme = "light"`, 1))
	}
	out := s.post("/settings/config", url.Values{"key": {"theme"}, "value": {"dark"}})
	says(t, s.undo(out), "has changed since")
	says(t, s.configText(), `theme = "light"`)
}

// The folder picker stays open while another writer chooses a folder: Undo goes back to
// theirs, and once they have chosen again it leaves that.
func TestUndoDownloadsFolder(t *testing.T) {
	theirs, mine := t.TempDir(), t.TempDir()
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
		must(t, os.WriteFile(e.configPath, []byte(e.configText()+"downloads = \""+theirs+"\"\n"), 0o600))
	}
	out := pick()
	host.onPick = nil
	if again := pick(); strings.Contains(again, "/undo?n=") && undoSeq(t, again) != undoSeq(t, out) {
		t.Errorf("choosing the same folder offers a new Undo:\n%s", again)
	}
	says(t, undo(out), "Undone ·")
	says(t, e.configText(), theirs)
	out = pick()
	must(t, os.WriteFile(e.configPath, []byte(strings.Replace(e.configText(), mine, theirs, 1)), 0o600))
	says(t, undo(out), "has changed since")
	says(t, e.configText(), theirs)
}

func TestUnchangedProfileSectionKeepsTheEarlierUndo(t *testing.T) {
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
