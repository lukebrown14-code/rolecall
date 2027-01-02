package screens_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
	"github.com/lukebrown14-code/rolecall/internal/private"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// recordingEditor is a stubbed process boundary: it records the command each "Open in
// editor" request composes and starts nothing. installed answers which programs would be
// found on PATH, so no editor or terminal program has to be installed for a test.
type recordingEditor struct {
	installed map[string]bool
	started   []*exec.Cmd
	startErr  error
}

func (e *recordingEditor) external() screens.External {
	return screens.External{
		Lookup: func(name string) bool { return e.installed[name] },
		Start:  func(c *exec.Cmd) error { e.started = append(e.started, c); return e.startErr },
	}
}

// externalStart is a list screen whose Editor is editor, with the given programs "installed"
// and a process boundary that starts nothing. An Editor question holds every start in this process,
// so a test that asks one is not parallel.
func externalStart(t *testing.T, root, editor string, installed ...string) (signed, *recordingEditor) {
	t.Helper()
	e := &recordingEditor{installed: map[string]bool{}}
	for _, name := range installed {
		e.installed[name] = true
	}
	cfg := config.Config{Editor: editor}
	machine := screens.Machine{Path: filepath.Join(t.TempDir(), "config.toml"), Read: func() (config.Config, error) { return cfg, nil }}
	r := startIn(t, root, screens.WithClock(func() time.Time { return listNow }), screens.WithWatchWindow(10*time.Millisecond),
		screens.WithHost(&editorHost{fakeHost: &fakeHost{}, allow: true}), screens.WithMachine(machine), screens.WithExternal(e.external()))
	return signed{r, r.signIn()}, e
}

// editPost posts the "Open in editor" action for one file and returns the answer.
func editPost(t *testing.T, s signed, values url.Values) string {
	t.Helper()
	return s.form(s.base+"/files/edit?"+values.Encode(), nil)
}

// editAddress is an "Open in editor" address the page wrote, holding want.
func editAddress(t *testing.T, page, want string) string {
	t.Helper()
	for _, a := range addresses(page, "hx-post", "/files/edit") {
		if strings.Contains(a, want) {
			return a
		}
	}
	t.Fatalf("no Open in editor button holding %q", want)
	return ""
}

// odd is an Application id whose folder holds spaces, quotes and a leading dash: the path
// the Editor is handed must survive every one of them.
const odd = `SWE/- Lead "Dev"`

func TestOpenInEditorComposesTheEditorsCommand(t *testing.T) {
	testenv.SkipOnWindows(t, "Windows allows no file name holding a quote or angle bracket")
	root := workspaceWith(t, record{odd, draftMeta, map[string]string{
		"jd.md":                        "Platform engineer.\n",
		"attached/resume/-odd name.md": "# x\n",
	}})
	s, e := externalStart(t, root, "code --wait", "code")
	page := s.get("/drafts?app="+url.QueryEscape(odd)+"&tab=jd", "")

	// A graphical editor: rolecall's own shell action, with the file as one literal
	// argument, never spliced into the script text.
	if answer := editPost(t, s, url.Values{"app": {odd}, "kind": {"page"}, "name": {"jd.md"}}); !strings.Contains(answer, "Opening jd.md in your editor") {
		t.Fatalf("the answer: %s", answer)
	}
	if len(e.started) != 1 {
		t.Fatalf("started %d programs, want 1", len(e.started))
	}
	folder := filepath.Join(root, "jobs", "SWE", "- Lead \"Dev\"")
	want := []string{"/bin/sh", "-c", `exec code --wait "$1"`, "rolecall-editor", filepath.Join(folder, "jd.md")}
	if !slices.Equal(e.started[0].Args, want) {
		t.Errorf("command %q\nwant %q", e.started[0].Args, want)
	}
	if strings.Contains(e.started[0].Args[2], "Lead") {
		t.Errorf("the path was spliced into the script: %q", e.started[0].Args[2])
	}

	// The reading tab draws the button for the file it shows, and only for one it shows.
	if !strings.Contains(page, "Open in editor jd.md") {
		t.Error("the JD tab has no Open in editor button")
	}
	if overview := s.get("/drafts?app="+url.QueryEscape(odd), ""); len(addresses(overview, "hx-post", "kind=page")) != 0 {
		t.Error("the Overview tab draws a button for a tab file it does not show")
	}

	// The Files dialog offers the editor for each file it lists, a file not written yet
	// included: writing it is the normal next step.
	_, all := s.fetch(address(t, page, "hx-get", "/files/all"))
	if button := editAddress(t, all, "kind=page"); !strings.Contains(button, "name=jd.md") {
		t.Fatalf("the Files dialog's editor button: %q", button)
	}
	if missing := editAddress(t, all, "name=fit.md"); missing == "" {
		t.Error("a file not written yet has no editor button in the Files dialog")
	}

	// An attached file with a leading dash and a space reaches the editor as one argument.
	if button := editAddress(t, page, "kind=document"); !strings.Contains(button, "document=resume") {
		t.Fatalf("the attached file's button: %q", button)
	}
	editPost(t, s, url.Values{"app": {odd}, "kind": {"document"}, "document": {"resume"}})
	if len(e.started) != 2 {
		t.Fatalf("started %d programs, want 2", len(e.started))
	}
	cmd := e.started[1]
	if got, want := cmd.Args[len(cmd.Args)-1], filepath.Join(folder, "attached", "resume", "-odd name.md"); got != want {
		t.Errorf("path argument %q\nwant %q", got, want)
	}
}

// A terminal Editor has no route on the desktop: Open in editor says to choose a windowed
// one and names the file, and starts nothing even when a terminal launcher is installed.
func TestOpenInEditorSaysWhenTheEditorIsATerminalOne(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t, record{"SWE/fern", draftMeta, nil})
	s, e := externalStart(t, root, "nano", "nano", "xdg-terminal-exec")
	answer := editPost(t, s, url.Values{"app": {"SWE/fern"}, "kind": {"page"}, "name": {"fit.md"}})
	if !strings.Contains(answer, "Choose an Editor that opens in its own window") ||
		!strings.Contains(answer, "Terminal editors (vi, nano) cannot open from here") {
		t.Errorf("a terminal editor is not explained:\n%s", answer)
	}
	if !strings.Contains(answer, "fit.md") {
		t.Errorf("the answer does not name the file:\n%s", answer)
	}
	if len(e.started) != 0 {
		t.Errorf("a program was started for a terminal editor: %v", commandText(e))
	}
}

func TestOpenInEditorRefusesWhatItCannotOpen(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t, record{"SWE/fern", draftMeta, map[string]string{"notes.md": "mine\n"}})
	s, e := externalStart(t, root, "code", "code")
	// A Workspace opens only when its folders hold no links, so this one comes after.
	outside := filepath.Join(t.TempDir(), "outside.md")
	writeFile(t, outside, "OUTSIDE")
	folder := filepath.Join(root, "jobs", "SWE", "fern")
	if err := os.Symlink(outside, filepath.Join(folder, "prep.md")); err != nil {
		t.Fatal(err)
	}

	for _, c := range []struct {
		name   string
		values url.Values
	}{
		{"a hostile kind", url.Values{"app": {"SWE/fern"}, "kind": {"../../etc/passwd"}}},
		{"a hostile id", url.Values{"app": {"../../etc"}, "kind": {"page"}, "name": {"jd.md"}}},
		{"a path for a name", url.Values{"app": {"SWE/fern"}, "kind": {"page"}, "name": {"../meta.yml"}}},
		{"meta.yml as a page", url.Values{"app": {"SWE/fern"}, "kind": {"page"}, "name": {"meta.yml"}}},
		{"a document that is not one", url.Values{"app": {"SWE/fern"}, "kind": {"document"}, "document": {"../.."}}},
		{"a document with no file", url.Values{"app": {"SWE/fern"}, "kind": {"document"}, "document": {"resume"}}},
		{"a symlinked page", url.Values{"app": {"SWE/fern"}, "kind": {"page"}, "name": {"prep.md"}}},
	} {
		if answer := editPost(t, s, c.values); !strings.Contains(answer, "not there any more") {
			t.Errorf("%s: %s", c.name, answer)
		}
	}
	if len(e.started) != 0 {
		t.Errorf("a refused open started a program: %v", commandText(e))
	}
}

func TestOpenInEditorNeedsThePagesToken(t *testing.T) {
	root := workspaceWith(t, record{"SWE/fern", draftMeta, nil})
	s, e := externalStart(t, root, "code", "code")
	target := s.base + "/files/edit?" + url.Values{"app": {"SWE/fern"}, "kind": {"page"}, "name": {"jd.md"}}.Encode()
	res := s.sendTo(http.MethodPost, target, func(q *http.Request) {
		q.AddCookie(s.cookie)
		q.Header.Set("Origin", "http://"+s.host)
		// no X-Rolecall-Token
	})
	if res.StatusCode != http.StatusForbidden {
		t.Errorf("a POST with no token: status %d, want 403", res.StatusCode)
	}
	if len(e.started) != 0 {
		t.Errorf("a POST with no token started a program: %v", commandText(e))
	}
}

func TestOpenInEditorSaysWhenTheEditorIsNotInstalled(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t, record{"SWE/fern", draftMeta, nil})
	s, e := externalStart(t, root, "no-such-editor") // installed is empty
	answer := editPost(t, s, url.Values{"app": {"SWE/fern"}, "kind": {"page"}, "name": {"jd.md"}})
	if !strings.Contains(answer, "no-such-editor") || !strings.Contains(answer, "jd.md") {
		t.Errorf("a missing editor: %s", answer)
	}
	if len(e.started) != 0 {
		t.Errorf("a program was started with no editor: %v", commandText(e))
	}
}

func TestOpenInEditorLoadsNotesIntoTheEditor(t *testing.T) {
	root := workspaceWith(t, record{"SWE/fern", draftMeta, nil}) // no notes.md yet
	s, e := externalStart(t, root, "code", "code")
	answer := editPost(t, s, url.Values{"app": {"SWE/fern"}, "kind": {"page"}, "name": {"notes.md"}})
	if !strings.Contains(answer, "notes.md") {
		t.Errorf("the answer: %s", answer)
	}
	if _, err := os.Stat(filepath.Join(root, "jobs", "SWE", "fern", "notes.md")); err != nil {
		t.Errorf("notes.md was not created: %v", err)
	}
	if len(e.started) != 1 {
		t.Fatalf("started %d programs, want 1", len(e.started))
	}
	if got := e.started[0].Args[len(e.started[0].Args)-1]; !strings.HasSuffix(got, "notes.md") {
		t.Errorf("opened %q, want notes.md", got)
	}
}

// commandText is every started command line, for a test that must prove nothing ran.
func commandText(e *recordingEditor) []string {
	var out []string
	for _, c := range e.started {
		out = append(out, strings.Join(c.Args, " "))
	}
	return out
}

func TestAdLinkIsWebOnlyAndOpensInANewTab(t *testing.T) {
	t.Parallel()
	root := workspaceWith(t,
		record{"SWE/fern", draftMeta, nil}, // url: https://example.test/fern
		record{"SWE/script", strings.Replace(draftMeta, "https://example.test/fern", "javascript:alert(1)", 1), nil},
	)
	s := startLists(t, root)
	page := s.get("/drafts?app=SWE%2Ffern", "")

	_, ad := s.fetch(address(t, page, "hx-get", "/record/ad"))
	if !strings.Contains(ad, `href="https://example.test/fern"`) || !strings.Contains(ad, `rel="noopener noreferrer"`) || !strings.Contains(ad, `target="_blank"`) {
		t.Errorf("the ad link is not a new-tab web link: %s", ad)
	}
	if !strings.Contains(ad, `data-copy="https://example.test/fern"`) {
		t.Errorf("the ad has no Copy link: %s", ad)
	}

	// javascript: is not opened, and draws no Open ad or Copy link.
	script := s.get("/drafts?app=SWE%2Fscript", "")
	if strings.Contains(script, "href=\"javascript:") {
		t.Errorf("a javascript: url became a link: %s", script)
	}
	_, dialog := s.fetch(address(t, script, "hx-get", "/record/ad"))
	if strings.Contains(dialog, `href="javascript:`) || strings.Contains(dialog, "data-copy") ||
		strings.Contains(dialog, "Open ad") || strings.Contains(dialog, "Copy link") {
		t.Errorf("a javascript: url drew an action: %s", dialog)
	}
}

// A config.toml that cannot be read offers Open in editor, at the line of the error, and the
// Editor is started through the process boundary. (A SQLite Workspace holds its settings in
// the database, so there is no workspace.json left to break.)
func TestBrokenSettingsFilesOfferOpenInEditor(t *testing.T) {
	t.Run("config.toml", func(t *testing.T) {
		root := workspaceWith(t)
		path := filepath.Join(t.TempDir(), "config.toml")
		writeFile(t, path, "follow_up_days = \n")
		// The configured Editor cannot be read from a broken file, so $VISUAL is used.
		t.Setenv("VISUAL", "code --wait")
		t.Setenv("EDITOR", "")
		e := &recordingEditor{installed: map[string]bool{"code": true}}
		machine := screens.Machine{Path: path, Read: func() (config.Config, error) {
			return config.Config{}, &config.FileError{Path: path, Line: 1, Reason: "no value"}
		}}
		r := startIn(t, root, screens.WithHost(&editorHost{fakeHost: &fakeHost{}, allow: true}), screens.WithMachine(machine), screens.WithExternal(e.external()))
		s := signed{r, r.signIn()}
		page := s.get("/settings?page=folders-and-editor", "")
		if !strings.Contains(page, "Open in editor config.toml") {
			t.Fatalf("the broken config.toml offers no editor: %s", page)
		}
		button := editAddress(t, page, "kind=config")
		if !strings.Contains(button, "line=1") {
			t.Errorf("the button carries no line: %q", button)
		}
		if answer := s.form(button, nil); !strings.Contains(answer, "Opening config.toml in your editor") {
			t.Fatalf("the answer: %s", answer)
		}
		if len(e.started) != 1 {
			t.Fatalf("started %v, want the Editor on %s", e.started, path)
		}
		args := e.started[0].Args
		if target := args[len(args)-1]; target != path && target != path+":1" {
			t.Fatalf("Editor target %q, want %s", target, path)
		}
	})
	t.Run("the browser names no path", func(t *testing.T) {
		root := workspaceWith(t)
		s, e := externalStart(t, root, "code --wait", "code")
		editPost(t, s, url.Values{"kind": {"workspace"}, "name": {"../../etc/passwd"}, "app": {"SWE/x"}})
		for _, c := range e.started {
			if strings.Contains(strings.Join(c.Args, " "), "passwd") {
				t.Errorf("a path from the browser reached the Editor: %q", c.Args)
			}
		}
	})
}

type editorHost struct {
	*fakeHost
	allow bool
	asked []string
	onAsk func()
}

func (h *editorHost) ConfirmEditor(_ context.Context, command string, _ string) (bool, error) {
	h.asked = append(h.asked, command)
	if h.onAsk != nil {
		h.onAsk()
	}
	return h.allow, nil
}

func TestEditorNeedsOwnerApproval(t *testing.T) {
	e := &recordingEditor{installed: map[string]bool{"code": true}}
	h := &editorHost{fakeHost: &fakeHost{}}
	s := startMachineSettingsWith(t, "", screens.WithHost(h), screens.WithExternal(e.external()))
	says(t, s.post("/settings/config", url.Values{"key": {"editor"}, "value": {"code --wait"}}), "Saved")
	edit := func() string { return s.post("/files/edit?kind=config", url.Values{"approved": {"true"}}) }
	says(t, edit(), "cancelled")
	if len(e.started) != 0 || len(h.asked) != 1 {
		t.Fatal("unapproved Editor", len(e.started), h.asked)
	}
	h.allow = true
	says(t, edit(), "Opening")
	says(t, edit(), "Opening")
	if len(h.asked) != 2 || len(e.started) != 2 {
		t.Fatal("approval not remembered")
	}
	h.allow = false
	s.setConfig("editor = \"code --new-window\"\n")
	says(t, edit(), "cancelled")
	s.setConfig("")
	t.Setenv("VISUAL", "code --visual")
	says(t, edit(), "rolecall approve-editor", "code --visual")
	t.Setenv("VISUAL", "")
	t.Setenv("EDITOR", "code --other")
	says(t, edit(), "rolecall approve-editor", "code --other")
	if len(e.started) != 2 || !slices.Equal(h.asked, []string{`"code --wait"`, `"code --wait"`, `"code --new-window"`}) {
		t.Fatal(h.asked)
	}
}

func TestBrowserEditorRequiresTerminalApprovalBeforeCreatingNotes(t *testing.T) {
	root := workspaceWith(t, record{"SWE/fern", draftMeta, nil})
	path := filepath.Join(t.TempDir(), "config.toml")
	machine := screens.Machine{Path: path, Read: func() (config.Config, error) { return config.Config{Editor: "code"}, nil }}
	e := &recordingEditor{installed: map[string]bool{"code": true}}
	r := startIn(t, root, screens.WithMachine(machine), screens.WithExternal(e.external()))
	s := signed{r, r.signIn()}
	edit := func() string {
		return editPost(t, s, url.Values{"app": {"SWE/fern"}, "kind": {"page"}, "name": {"notes.md"}})
	}
	says(t, edit(), "rolecall approve-editor")
	if _, err := os.Stat(filepath.Join(root, "jobs", "SWE", "fern", "notes.md")); !os.IsNotExist(err) || len(e.started) != 0 {
		t.Fatal("created notes or started an unapproved Editor")
	}
	if _, err := config.ApproveEditor(path, "code"); err != nil {
		t.Fatal(err)
	}
	says(t, edit(), "Opening")
	if len(e.started) != 1 {
		t.Fatal("approved Editor did not start")
	}
}

func TestEditorUndoAndUnreadableApproval(t *testing.T) {
	e := &recordingEditor{installed: map[string]bool{"code": true}}
	h := &editorHost{fakeHost: &fakeHost{}, allow: true}
	s := startMachineSettingsWith(t, "editor = \"code\"\n", screens.WithHost(h), screens.WithExternal(e.external()))
	edit := func() string { return s.post("/files/edit?kind=config", nil) }
	says(t, edit(), "Opening")
	save := s.post("/settings/config", url.Values{"key": {"editor"}, "value": {"code --wait"}})
	says(t, edit(), "Opening")
	says(t, s.post("/undo?n="+undoSeq(t, save), nil), "Undone")
	h.allow = false
	says(t, edit(), "cancelled")
	if len(e.started) != 2 || len(h.asked) != 3 {
		t.Fatal("Undo reused an old approval")
	}
	approval := filepath.Join(filepath.Dir(s.configPath), ".editor-approval")
	if err := os.Rename(approval, approval+".old"); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(approval, 0o700); err != nil {
		t.Fatal(err)
	}
	h.allow = true
	says(t, edit(), "did not start", approval, "Rename that folder", "Open "+s.configPath+" in your editor")
	says(t, edit(), "did not start", approval)
	if len(e.started) != 2 || len(h.asked) != 5 {
		t.Fatal("failed approval persisted")
	}
}

func TestNativeDeclineCoversApplicationEditors(t *testing.T) {
	root := workspaceWith(t, record{"SWE/fern", draftMeta, map[string]string{"jd.md": "Fictional role", "attached/resume/fern.md": "Fictional resume"}})
	machine := screens.Machine{Path: filepath.Join(t.TempDir(), "config.toml"), Read: func() (config.Config, error) { return config.Config{Editor: "code"}, nil }}
	e := &recordingEditor{installed: map[string]bool{"code": true}}
	h := &editorHost{fakeHost: &fakeHost{}}
	r := startIn(t, root, screens.WithMachine(machine), screens.WithHost(h), screens.WithExternal(e.external()))
	s := signed{r, r.signIn()}
	for i, query := range []url.Values{
		{"kind": {"page"}, "name": {"jd.md"}},
		{"kind": {"page"}, "name": {"notes.md"}},
		{"kind": {"meta"}},
		{"kind": {"document"}, "document": {"resume"}},
	} {
		query.Set("app", "SWE/fern")
		if i < 2 {
			says(t, editPost(t, s, query), "cancelled")
		} else {
			says(t, editPost(t, s, query), "rolecall approve-editor")
		}
	}
	if len(e.started) != 0 || len(h.asked) != 2 {
		t.Fatal("unexpected Editor starts or prompts", len(e.started), h.asked)
	}
}

func TestEditorRunsTheCommandShownEvenIfEnvironmentChanges(t *testing.T) {
	t.Setenv("VISUAL", "code --shown")
	e := &recordingEditor{installed: map[string]bool{"code": true}}
	h := &editorHost{fakeHost: &fakeHost{}, allow: true, onAsk: func() { t.Setenv("VISUAL", "code --changed") }}
	s := startMachineSettingsWith(t, "", screens.WithHost(h), screens.WithExternal(e.external()))
	says(t, s.post("/files/edit?kind=config", nil), "Opening")
	if len(e.started) != 1 || !slices.Equal(h.asked, []string{`"code --shown"`}) || !strings.Contains(strings.Join(e.started[0].Args, " "), "--shown") {
		t.Fatal("started a different command", h.asked, commandText(e))
	}
	h.allow = false
	says(t, s.post("/files/edit?kind=config", nil), "cancelled")
}

func TestEditorRejectsNetworkBeforeLookup(t *testing.T) {
	var lookups []string
	ext := screens.External{Lookup: func(name string) bool { lookups = append(lookups, name); return false }}
	s := startMachineSettingsWith(t, "", screens.WithExternal(ext))
	for _, command := range []string{`\\server\share\edit.exe`, `"\\?\UNC\server\share\edit.exe" --wait`, `'//server/share/edit' --wait`, `\\.\C:\edit.exe`,
		`" \\server\share\edit.exe"`, "\x01//server/share/edit", "file://server/share/edit"} {
		s.setConfig("editor = " + strconv.Quote(command) + "\n")
		says(t, s.get("/settings?page=folders-and-editor"), "local Editor")
		says(t, s.post("/files/edit?kind=config", nil), "local Editor")
	}
	s.setConfig("")
	for _, key := range []string{"EDITOR", "VISUAL"} {
		t.Setenv(key, `"\\server\share\edit.exe" --wait`)
		says(t, s.post("/files/edit?kind=config", nil), "local Editor")
	}
	if len(lookups) != 0 {
		t.Fatal(lookups)
	}
}

func TestEditorCommandLengthAndSpaces(t *testing.T) {
	h := &editorHost{fakeHost: &fakeHost{}}
	e := &recordingEditor{installed: map[string]bool{"code": true}}
	s := startMachineSettingsWith(t, "", screens.WithHost(h), screens.WithExternal(e.external()))
	t.Setenv("VISUAL", "code"+strings.Repeat(" ", 150))
	says(t, s.post("/files/edit?kind=config", nil), "604 characters as Rolecall shows it. Use 600 or fewer")
	says(t, s.get("/settings?page=folders-and-editor"), "600 or fewer", "Editor needs changing")
	t.Setenv("VISUAL", "code --wait "+strings.Repeat("\u200b", 100)+" $(fictional)")
	says(t, s.post("/files/edit?kind=config", nil), "600 or fewer")
	t.Setenv("VISUAL", "code   --wait")
	says(t, s.post("/files/edit?kind=config", nil), "cancelled")
	if !slices.Equal(h.asked, []string{`"code\x20\x20\x20--wait"`}) {
		t.Fatal(h.asked)
	}
}

// A page that abandons its request while the question is open has still used one up.
func TestAbandonedEditorQuestionsCount(t *testing.T) {
	e := &recordingEditor{installed: map[string]bool{"code": true}}
	h := &abandonedHost{editorHost: &editorHost{fakeHost: &fakeHost{}}}
	s := startMachineSettingsWith(t, "editor = \"code\"\n", screens.WithHost(h), screens.WithExternal(e.external()))
	for range 4 {
		ctx, cancel := context.WithCancel(t.Context())
		h.onAsk = cancel
		req := httptest.NewRequestWithContext(ctx, http.MethodPost, s.base+"/files/edit?kind=config", nil)
		req.Host = s.host
		req.Header.Set("Origin", "http://"+s.host)
		req.Header.Set(tokenHeader, s.token)
		req.AddCookie(s.cookie)
		s.server.Handler().ServeHTTP(httptest.NewRecorder(), req)
		cancel()
	}
	if len(h.asked) != 2 || len(e.started) != 0 {
		t.Fatalf("asked %d times, want 2; started %d", len(h.asked), len(e.started))
	}
}

// abandonedHost answers as the desktop window does once the page has gone.
type abandonedHost struct{ *editorHost }

func (h *abandonedHost) ConfirmEditor(ctx context.Context, command, id string) (bool, error) {
	_, _ = h.editorHost.ConfirmEditor(ctx, command, id)
	return false, ctx.Err()
}

func TestSwitchingWorkspaceKeepsTheEditorQuestionLimit(t *testing.T) {
	e := &recordingEditor{installed: map[string]bool{"code": true}}
	h := &editorHost{fakeHost: &fakeHost{}}
	s := startMachineSettingsWith(t, "editor = \"code\"\n", screens.WithHost(h), screens.WithExternal(e.external()))
	edit := func() string { return s.post("/files/edit?kind=config", nil) }
	says(t, edit(), "cancelled")
	says(t, edit(), "cancelled")
	second, err := store.OpenWorkspace(newNamedWorkspace(t, "second", "Beta Labs"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = second.Close() })
	if err := s.server.SwitchWorkspace(second); err != nil {
		t.Fatal(err)
	}
	says(t, edit(), "rolecall approve-editor")
	if len(h.asked) != 2 || len(e.started) != 0 {
		t.Fatal("a Workspace switch reset the limit", h.asked)
	}
}

func TestEditorApprovalOnDiskWithoutPermissions(t *testing.T) {
	h := &editorHost{fakeHost: &fakeHost{}, allow: true}
	e := &recordingEditor{installed: map[string]bool{"code": true}}
	s := startMachineSettingsWith(t, "editor = \"code\"\n", screens.WithHost(h), screens.WithExternal(e.external()))
	testenv.UseKeeper(t, &testenv.Keeper{Err: private.ErrNoPermissions})
	says(t, s.post("/files/edit?kind=config", nil), "Opening", "cannot limit who reads")
	says(t, s.post("/files/edit?kind=config", nil), "Opening")
	if len(e.started) != 2 || len(h.asked) != 1 {
		t.Fatal("approval not saved")
	}
}
