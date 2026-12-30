package screens_test

import (
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestUndoTrackAddLeavesAnotherTrackOfTheName(t *testing.T) {
	cases := map[string]func(*testing.T, *store.Store){
		"renamed and added again": func(t *testing.T, s *store.Store) {
			_, err := s.RenameTrack("Data", "Analytics")
			must(t, err)
			must(t, s.AddTrack("Data"))
		},
		"removed and added again": func(t *testing.T, s *store.Store) {
			must(t, s.SetTracks([]string{"SWE", "Platform"}))
			must(t, s.AddTrack("Data"))
		},
	}
	for name, theirs := range cases {
		t.Run(name, func(t *testing.T) {
			s := startMachineSettings(t)
			other := another(t, s.root)
			out := s.post("/settings/track/add", url.Values{"name": {"Data"}})
			theirs(t, other)
			want, err := other.Tracks()
			must(t, err)
			says(t, s.undo(out), "no longer the Track you added")
			wantTracks(t, other, want...)
		})
	}
}

// The rename and the new Track come from `rolecall mcp` in its own process.
func TestUndoTrackAddAfterAnMCPRename(t *testing.T) {
	bin := build(t)
	s := startMachineSettings(t)
	out := s.post("/settings/track/add", url.Values{"name": {"Data"}})
	must(t, another(t, s.root).SetGuardrailModes(map[store.Guardrail]store.GuardrailMode{store.GuardrailTracks: store.GuardrailAllow}))
	cmd := exec.Command(bin, "mcp", "--dir", s.root)
	cmd.Env = append(os.Environ(), "HOME="+t.TempDir())
	client := sdk.NewClient(&sdk.Implementation{Name: "test", Version: "1"}, nil)
	session, err := client.Connect(t.Context(), &sdk.CommandTransport{Command: cmd}, nil)
	must(t, err)
	defer func() { _ = session.Close() }()
	for _, call := range []*sdk.CallToolParams{
		{Name: "rename_track", Arguments: map[string]any{"name": "Data", "new_name": "Analytics"}},
		{Name: "create_track", Arguments: map[string]any{"name": "Data"}},
	} {
		res, err := session.CallTool(t.Context(), call)
		must(t, err)
		if res.IsError {
			t.Fatalf("%s: %v", call.Name, res.Content[0].(*sdk.TextContent).Text)
		}
	}
	says(t, s.undo(out), "no longer the Track you added")
	wantTracks(t, another(t, s.root), "SWE", "Platform", "Analytics", "Data")
}

func TestUndoTrackRemovalKeepsAPauseMadeAfterThePageWasRead(t *testing.T) {
	s := startMachineSettings(t)
	other := another(t, s.root)
	must(t, other.AddTrack("Data"))
	s.get("/settings?page=tracks")
	must(t, other.SetTrackPaused("Data", true))
	says(t, s.undo(s.post("/settings/track/remove", url.Values{"name": {"Data"}})), "Undone ·")
	paused, err := other.PausedTracks()
	must(t, err)
	if !paused["Data"] {
		t.Error("the Track came back searching")
	}
}

func TestUndoPauseAfterARenameSaysWhatToDo(t *testing.T) {
	for _, paused := range []string{"true", "false"} {
		s := startMachineSettings(t)
		other := another(t, s.root)
		must(t, other.SetTrackPaused("Platform", paused == "false"))
		out := s.post("/settings/track/state", url.Values{"name": {"Platform"}, "paused": {paused}})
		_, err := other.RenameTrack("Platform", "Infra")
		must(t, err)
		says(t, s.undo(out), "Pause or resume it on the Tracks page")
	}
}

// A Source removed and added again with the same fields is not the one Settings changed.
func TestUndoSourceLeavesOneAddedAgain(t *testing.T) {
	jora := store.Source{Name: "Jora", Type: store.SourceManual, Access: "unknown"}
	form := url.Values{"old": {""}, "name": {"Jora"}, "type": {"manual"}, "access": {"unknown"}}
	edit := url.Values{"old": {"Jora"}, "name": {"Jora"}, "type": {"manual"}, "url": {"https://example.test"}, "access": {"unknown"}}
	for name, last := range map[string]url.Values{"add": form, "edit": edit} {
		t.Run(name, func(t *testing.T) {
			s := startMachineSettings(t)
			other := another(t, s.root)
			out := s.post("/settings/source/save", form)
			if name == "edit" {
				out = s.post("/settings/source/save", last)
			}
			i := slices.IndexFunc(settingsOf(t, other).SourceList, func(src store.Source) bool { return src.Name == "Jora" })
			now := settingsOf(t, other).SourceList[i]
			theirs := jora
			theirs.URL = now.URL
			must(t, other.RemoveSource("Jora"))
			must(t, other.AddSource(theirs))
			want, err := other.SourcesRaw()
			must(t, err)
			says(t, s.undo(out), "Check it on the Job boards page")
			got, err := other.SourcesRaw()
			must(t, err)
			if string(got) != string(want) {
				t.Errorf("Undo changed the other writer's Source:\n%s\nwant\n%s", got, want)
			}
		})
	}
}

func TestUndoSourceRemovalLeavesAnothersLaterRemoval(t *testing.T) {
	s := startMachineSettings(t)
	other := another(t, s.root)
	out := s.post("/settings/source/remove", url.Values{"name": {"linkedin"}})
	must(t, other.AddSource(store.Source{Name: "linkedin", Type: store.SourceManual}))
	must(t, other.RemoveSource("linkedin"))
	says(t, s.undo(out), "Check it on the Job boards page")
	if slices.Contains(sourceNames(t, other), "linkedin") {
		t.Error("Undo put back a Source another writer had since removed")
	}
}

func TestUndoPreferredPlaceKeepsALaterRemoteEdit(t *testing.T) {
	s := startMachineSettings(t)
	other := another(t, s.root)
	must(t, other.SetSearchArea([]string{"Sydney", "Perth"}, store.RemoteNo))
	out := s.post("/settings/search/preferred", url.Values{"preferred_place": {"Perth"}})
	must(t, other.SetSearchArea([]string{"Sydney", "Perth"}, store.RemoteAnywhere))
	says(t, s.undo(out), "Undone ·")
	ws := settingsOf(t, other)
	if ws.PreferredPlace != "" || ws.Remote != store.RemoteAnywhere {
		t.Errorf("preferred %q, remote %q", ws.PreferredPlace, ws.Remote)
	}
}

func TestUndoVisaBackToUnset(t *testing.T) {
	s := startMachineSettings(t)
	other := another(t, s.root)
	must(t, other.SetVisa(store.VisaNeedsSponsorship, ""))
	out := s.post("/settings/rule", url.Values{"key": {"visa-needs_sponsorship"}, "value": {"false"}})
	says(t, s.undo(out), "Undone ·")
	if got := store.VisaText(settingsOf(t, other).Visa, store.VisaNeedsSponsorship); got != "" {
		t.Errorf("needs_sponsorship = %q, want unset", got)
	}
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
	if !strings.Contains(s.configText(), `theme = "light"`) {
		t.Errorf("Undo wrote over the hand edit:\n%s", s.configText())
	}
}

func TestUndoDownloadsChosenTwiceKeepsALaterEdit(t *testing.T) {
	first, theirs := t.TempDir(), t.TempDir()
	h := &fakeHost{picks: []folderPick{{path: first, ok: true}, {path: first, ok: true}}}
	e := startDownloads(t, workspaceWith(t), "", h)
	pick := func() string {
		_, body := e.postStatus("/settings/downloads/pick", nil)
		return body
	}
	out := pick()
	again := pick()
	if strings.Contains(again, "/undo?n=") && undoSeq(t, again) != undoSeq(t, out) {
		t.Errorf("choosing the same folder offers a new Undo:\n%s", again)
	}
	must(t, os.WriteFile(e.configPath, []byte(strings.Replace(e.configText(), first, theirs, 1)), 0o600))
	_, body := e.postStatus("/undo?n="+undoSeq(t, out), nil)
	says(t, body, "has changed since")
	if !strings.Contains(e.configText(), theirs) {
		t.Errorf("Undo wrote over the later edit:\n%s", e.configText())
	}
}

// The folder picker stays open while another writer chooses a folder: Undo goes back to
// theirs, not to what was there when the picker opened.
func TestUndoDownloadsTakesTheOldFolderUnderTheLock(t *testing.T) {
	theirs, mine := t.TempDir(), t.TempDir()
	host := &mutatingHost{fakeHost: &fakeHost{picks: []folderPick{{path: mine, ok: true}}}}
	root := workspaceWith(t)
	e := startDownloadsWith(t, root, host)
	host.onPick = func() {
		must(t, os.WriteFile(e.configPath, []byte(e.configText()+"downloads = \""+theirs+"\"\n"), 0o600))
	}
	_, out := e.postStatus("/settings/downloads/pick", nil)
	e.postStatus("/undo?n="+undoSeq(t, out), nil)
	if !strings.Contains(e.configText(), theirs) {
		t.Errorf("Undo did not go back to the other writer's folder:\n%s", e.configText())
	}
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

func TestUndoTurnOffAfterARenameSaysWhatToDo(t *testing.T) {
	s := startMachineSettings(t)
	other := another(t, s.root)
	must(t, other.SetSourceEnabled("linkedin", true))
	out := s.post("/settings/source/toggle", url.Values{"name": {"linkedin"}, "value": {"off"}})
	must(t, other.UpdateSource("linkedin", store.Source{Name: "linkedin-au", Type: store.SourceManual}))
	says(t, s.undo(out), "Turn it on or off on the Job boards page")
}
