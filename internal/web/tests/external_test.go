package web_test

import (
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/web"
)

// recordingEditor is a stubbed process boundary: it records the command each "Open in
// editor" request composes and starts nothing. installed answers which programs would be
// found on PATH, so no editor or terminal program has to be installed for a test.
type recordingEditor struct {
	installed map[string]bool
	started   []*exec.Cmd
	startErr  error
}

func (e *recordingEditor) external() web.External {
	return web.External{
		Lookup: func(name string) bool { return e.installed[name] },
		Start:  func(c *exec.Cmd) error { e.started = append(e.started, c); return e.startErr },
	}
}

// externalStart is a list screen whose Editor is editor, with the given programs "installed"
// and a process boundary that starts nothing.
func externalStart(t *testing.T, root, editor string, installed ...string) (signed, *recordingEditor) {
	t.Helper()
	e := &recordingEditor{installed: map[string]bool{}}
	for _, name := range installed {
		e.installed[name] = true
	}
	cfg := config.Config{Editor: editor}
	machine := web.Machine{Path: "config.toml", Read: func() (config.Config, error) { return cfg, nil }}
	r := startIn(t, root, web.WithClock(func() time.Time { return listNow }), web.WithWatchWindow(10*time.Millisecond),
		web.WithMachine(machine), web.WithExternal(e.external()))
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

func TestOpenInEditorRunsATerminalEditorInATerminal(t *testing.T) {
	root := workspaceWith(t, record{"SWE/fern", draftMeta, nil})
	s, e := externalStart(t, root, "vim", "vim", "xdg-terminal-exec")
	if answer := editPost(t, s, url.Values{"app": {"SWE/fern"}, "kind": {"meta"}}); !strings.Contains(answer, "in your editor") {
		t.Fatalf("the answer: %s", answer)
	}
	if len(e.started) != 1 {
		t.Fatalf("started %d programs, want 1", len(e.started))
	}
	folder := filepath.Join(root, "jobs", "SWE", "fern")
	want := []string{"xdg-terminal-exec", "--", "/bin/sh", "-c", `exec vim "$1"`, "rolecall-editor", filepath.Join(folder, "meta.yml")}
	if !slices.Equal(e.started[0].Args, want) {
		t.Errorf("terminal command %q\nwant %q", e.started[0].Args, want)
	}
}

func TestOpenInEditorOpensMetaAtTheErrorsLine(t *testing.T) {
	root := workspaceWith(t, record{"SWE/cedar", "company: Cedar Lake\n  bad: indent\n", nil})
	s, e := externalStart(t, root, "vim", "vim", "xdg-terminal-exec")
	page := s.get("/leads?app=SWE%2Fcedar", "")
	if !strings.Contains(page, "Can’t read") || !strings.Contains(page, "Open in editor meta.yml") {
		t.Fatalf("the unreadable record draws no editor button: %s", page)
	}
	button := editAddress(t, page, "kind=meta")
	if !strings.Contains(button, "line=") {
		t.Errorf("the meta button carries no line: %q", button)
	}
	editPost(t, s, url.Values{"app": {"SWE/cedar"}, "kind": {"meta"}, "line": {"2"}})
	if len(e.started) != 1 {
		t.Fatalf("started %d programs, want 1", len(e.started))
	}
	if got := e.started[0].Args[len(e.started[0].Args)-1]; !strings.HasSuffix(got, "meta.yml") {
		t.Errorf("opened %q, want meta.yml", got)
	}
	// The Editor is told the line, in the form a terminal editor takes (+N).
	if !strings.Contains(strings.Join(e.started[0].Args, " "), "+2") {
		t.Errorf("the line is not passed to the editor: %q", e.started[0].Args)
	}
}

func TestOpenInEditorSaysWhenATerminalEditorHasNoTerminal(t *testing.T) {
	root := workspaceWith(t, record{"SWE/fern", draftMeta, nil})
	s, e := externalStart(t, root, "nano", "nano") // no terminal program is installed
	answer := editPost(t, s, url.Values{"app": {"SWE/fern"}, "kind": {"page"}, "name": {"fit.md"}})
	if !strings.Contains(answer, "needs a terminal window") || !strings.Contains(answer, "fit.md") {
		t.Errorf("a terminal editor with no terminal: %s", answer)
	}
	if len(e.started) != 0 {
		t.Errorf("a program was started: %v", e.started)
	}
}

func TestOpenInEditorRefusesWhatItCannotOpen(t *testing.T) {
	root := workspaceWith(t, record{"SWE/fern", draftMeta, map[string]string{"notes.md": "mine\n"}})
	outside := filepath.Join(t.TempDir(), "outside.md")
	writeFile(t, outside, "OUTSIDE")
	folder := filepath.Join(root, "jobs", "SWE", "fern")
	if err := os.Symlink(outside, filepath.Join(folder, "prep.md")); err != nil {
		t.Fatal(err)
	}
	s, e := externalStart(t, root, "code", "code")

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

// A workspace.json or config.toml that cannot be read offers Open in editor, at the line of
// the error, and the Editor is started through the process boundary.
func TestBrokenSettingsFilesOfferOpenInEditor(t *testing.T) {
	t.Run("workspace.json", func(t *testing.T) {
		root := workspaceWith(t)
		writeFile(t, filepath.Join(root, "workspace.json"), "{\n  \"tracks\": [\n")
		s, e := externalStart(t, root, "nano", "nano", "xdg-terminal-exec")
		page := s.get("/settings", "")
		if !strings.Contains(page, "Settings could not reload") || !strings.Contains(page, "Open in editor workspace.json") {
			t.Fatalf("the broken workspace.json offers no editor: %s", page)
		}
		button := editAddress(t, page, "kind=workspace")
		if answer := s.form(button, nil); !strings.Contains(answer, "Opening workspace.json in your editor") {
			t.Fatalf("the answer: %s", answer)
		}
		if len(e.started) != 1 {
			t.Fatalf("started %d programs, want 1", len(e.started))
		}
		if got := e.started[0].Args[len(e.started[0].Args)-1]; got != filepath.Join(root, "workspace.json") {
			t.Errorf("opened %q, want workspace.json", got)
		}
	})
	t.Run("config.toml", func(t *testing.T) {
		root := workspaceWith(t)
		path := filepath.Join(t.TempDir(), "config.toml")
		writeFile(t, path, "follow_up_days = \n")
		// The configured Editor cannot be read from a broken file, so $VISUAL is used.
		t.Setenv("VISUAL", "code --wait")
		t.Setenv("EDITOR", "")
		e := &recordingEditor{installed: map[string]bool{"code": true}}
		machine := web.Machine{Path: path, Read: func() (config.Config, error) {
			return config.Config{}, &config.FileError{Path: path, Line: 1, Reason: "no value"}
		}}
		r := startIn(t, root, web.WithMachine(machine), web.WithExternal(e.external()))
		s := signed{r, r.signIn()}
		page := s.get("/settings?group=This%20machine", "")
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
		if len(e.started) != 1 || e.started[0].Args[len(e.started[0].Args)-1] != path {
			t.Fatalf("started %v, want the Editor on %s", e.started, path)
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
