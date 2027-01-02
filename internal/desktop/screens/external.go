package screens

import (
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"

	configfile "github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/private"
	"github.com/lukebrown14-code/rolecall/internal/process"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// The actions that leave the browser: opening a file in the Owner's Editor, and the ad
// link. The link itself is drawn by templates/application/detail.html, and copying it is our own static
// script (static/screens/application-detail.js). Nothing here writes a file: the Editor writes what the
// Owner types, and the Desktop app never builds a document. Every address that opens a file
// is a token-checked POST, and a file is named by kind, never by a path from the browser.

// The kinds of file the Editor opens. A request names one of these and an identifier, not a
// path: the file must be one a listing of the Application holds.
const (
	editKindPage     = "page"     // a Markdown file of the Application folder
	editKindDocument = "document" // the file attached to a Document
	editKindMeta     = "meta"     // the Application's meta.yml
	// The two files Settings keeps, opened to fix one that cannot be read. They name no
	// Application and no path: the server knows where each is.
	editKindWorkspace = "workspace" // the Workspace's workspace.json
	editKindConfig    = "config"    // this computer's config.toml
)

// The address parameters of POST /files/edit; fieldName is the form's own name.
const (
	fieldKind     = "kind"
	fieldDocument = "document"
	fieldLine     = "line"
)

// editorButton is one "Open in editor" button: the POST that opens the file, and its name.
type editorButton struct {
	Href  string // the address of the POST
	Label string // the button's visible and accessible name
	Name  string // the file, for the accessible name alone
}

// editorTabFiles maps a reading tab to the Markdown file it shows, for the button that opens
// the open tab in the Editor. A tab whose file is not a Markdown one (Overview, Activity)
// is not here, and so draws no button.
var editorTabFiles = map[string]string{tabJD: fileJD, tabFit: fileFit, tabGaps: fileGaps, tabNotes: fileNotes}

// openButton is the button for one file of an Application, or nil when nothing names it.
func (a *app) openButton(id, kind, name, document string, line int) *editorButton {
	if name == "" && document == "" {
		return nil
	}
	q := url.Values{paramApp: {id}, fieldKind: {kind}}
	if name != "" {
		q.Set(fieldName, name)
	}
	if document != "" {
		q.Set(fieldDocument, document)
	}
	if line > 0 {
		q.Set(fieldLine, strconv.Itoa(line))
	}
	label := name
	if label == "" {
		label = document
	}
	return &editorButton{Href: a.path("/files/edit") + "?" + q.Encode(), Label: "Open in editor", Name: label}
}

// settingsFileButton is the "Open in editor" button of a Settings file that cannot be read:
// kind is editKindWorkspace or editKindConfig, name the file for the accessible name, and
// line where the error is (0 when unknown).
func (a *app) settingsFileButton(kind, name string, line int) *editorButton {
	q := url.Values{fieldKind: {kind}}
	if line > 0 {
		q.Set(fieldLine, strconv.Itoa(line))
	}
	return &editorButton{Href: a.path("/files/edit") + "?" + q.Encode(), Label: "Open in editor", Name: name}
}

// terminalEditorNote is what Open in editor says about a terminal Editor, with the file's name:
// the Desktop app has no terminal of its own to run one in (docs/archive/desktop-parity.md X4).
const terminalEditorNote = "Choose an Editor that opens in its own window. Terminal editors (vi, nano) cannot open from here."

// openHref is the address of the POST that opens a file, or "" when nothing names one. A
// screen that holds a file's link, rather than a button, uses it.
func (a *app) openHref(id, kind, name, document string, line int) string {
	if b := a.openButton(id, kind, name, document, line); b != nil {
		return b.Href
	}
	return ""
}

// editorRoutes registers the POST that opens one file in the Owner's Editor, beside the
// other record routes (application_files.go).
func (a *app) editorRoutes(r router, t *template.Template) {
	r.post("/files/edit", a.openInEditor(t))
}

// openInEditor is POST /files/edit?app=&kind=&name=&document=&line=: it opens one file of
// the Application in the Owner's configured Editor, without waiting for it. The Editor is
// read afresh from config.toml, as Settings does, so a change takes effect at once.
func (a *app) openInEditor(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		say := func(message string) { draw(w, t, "feedback", feedback{Message: message}) }
		if kind := q.URL.Query().Get(fieldKind); kind == editKindWorkspace || kind == editKindConfig {
			a.openSettingsFile(w, q, say, kind, q.URL.Query())
			return
		}
		folder := a.folderOf(q.URL.Query().Get(paramApp))
		if folder == "" {
			say(gone)
			return
		}
		file, line, kind, err := a.editableFile(folder, q.URL.Query())
		if err != nil {
			say(gone)
			return
		}
		cfg, err := a.machineConfig()
		if err != nil {
			say(configProblemText(err))
			return
		}
		a.startEditor(w, q, say, cfg.Editor, file, func(editor string) (tracker.Command, error) {
			if kind == editKindPage && path.Base(filepath.ToSlash(file)) == fileNotes {
				return tracker.EditNotes(a.workspace, editor, folder)
			}
			return tracker.EditFile(editor, file, line), nil
		})
	}
}

// openSettingsFile opens workspace.json or config.toml in the Editor, at the line of the
// error when the page knows it. It is how the error state of a file that cannot be read
// is fixed, so a config.toml that cannot be read must not stop it: the Editor then falls
// back to $VISUAL, $EDITOR and vi.
func (a *app) openSettingsFile(w http.ResponseWriter, r *http.Request, say func(string), kind string, query url.Values) {
	var file string
	switch kind {
	case editKindWorkspace:
		ws, _, err := a.workspace.SettingsRevision()
		if err != nil {
			say(gone)
			return
		}
		file = ws.Path
		if info, err := os.Lstat(file); err != nil || !info.Mode().IsRegular() {
			say(gone)
			return
		}
	default:
		if a.machine == nil || a.machine.Path == "" {
			say(gone)
			return
		}
		file = a.machine.Path
	}
	cfg, _ := a.machineConfig()
	line, _ := strconv.Atoi(query.Get(fieldLine))
	a.startEditor(w, r, say, cfg.Editor, file, func(editor string) (tracker.Command, error) {
		if kind == editKindConfig {
			return tracker.EditConfig(editor, file)
		}
		return tracker.EditFile(editor, file, line), nil
	})
}

// startEditor starts the Editor on file without waiting for it, and says what happened.
// Every Editor start goes through here, and compose is given the very command the Owner
// approved. compose runs only once the Editor is known to be there and approved: it may
// create the file (notes.md, config.toml). A terminal Editor is never started: the Desktop
// app has no terminal of its own, so the Owner is told to choose a windowed Editor and given
// the file's path instead (docs/archive/desktop-parity.md X4). An Editor that cannot be started
// leaves the Owner the file's path.
func (a *app) startEditor(w http.ResponseWriter, r *http.Request, say func(string), configured, file string, compose func(string) (tracker.Command, error)) {
	editor := configfile.ResolveEditor(configured)
	if err := configfile.CheckEditor(editor); err != nil {
		say(err.Error())
		return
	}
	if tracker.TerminalEditor(editor) {
		say(terminalEditorNote + " Open " + file + " in your editor.")
		return
	}
	if !a.editorOnPath(editor) {
		if runtime.GOOS == windowsOS {
			say("Could not find the editor " + editor + ". Set Editor to an .exe, with quotes around a path with spaces if you add flags. Open " + file + " in your editor.")
			return
		}
		say("The editor " + editor + " is not installed. Open " + file + " in your editor.")
		return
	}
	exposed, err := a.approveEditor(w, r, editor, file)
	if err != nil {
		say(err.Error())
		return
	}
	if exposed != nil {
		if a.workspace != nil {
			a.workspace.NoteSettingsPrivacy(exposed)
		}
		feedback := say
		say = func(message string) { feedback(message + " " + private.Note("The Editor approval file", exposed)) }
	}
	cmd, err := compose(editor)
	if err != nil {
		say(filepath.Base(file) + " could not be created. Open " + file + " in your editor.")
		return
	}
	if err := a.startExternal(cmd); err != nil {
		say("The editor could not be started. Open " + file + " in your editor.")
		return
	}
	say("Opening " + filepath.Base(filepath.ToSlash(file)) + " in your editor")
}

// editableFile is the file a request names, with the line an Editor that takes one opens at,
// and the kind. Every file is one a listing of the Application holds: a Markdown file of the
// folder, the file attached to a Document, or the Application's meta.yml. A hostile kind or
// name is refused, and the path is never taken from the browser.
func (a *app) editableFile(folder string, query url.Values) (file string, line int, kind string, err error) {
	switch kind = query.Get(fieldKind); kind {
	case editKindPage:
		name := query.Get(fieldName)
		if !slices.Contains(markdownFiles, name) {
			return "", 0, "", errNotOpenable
		}
		file, err = a.openablePath(folder, name)
		return file, 0, kind, err
	case editKindDocument:
		document := query.Get(fieldDocument)
		slot, err := store.ApplicationSlot(folder, document)
		if err != nil {
			return "", 0, "", errNotOpenable
		}
		held, err := a.workspace.Attached(slot)
		if err != nil || held == nil {
			return "", 0, "", errNotOpenable
		}
		file, err = a.openablePath(folder, path.Join("attached", document, held.Name))
		return file, 0, kind, err
	case editKindMeta:
		line, _ = strconv.Atoi(query.Get(fieldLine))
		file, err = a.openablePath(folder, "meta.yml")
		return file, line, kind, err
	}
	return "", 0, "", errNotOpenable
}

// errNotOpenable reports a file the Editor may not open: no such kind, or one no listing of
// the Application holds.
var errNotOpenable = errors.New("that file cannot be opened")

// openablePath is a file of the folder the Editor may open. A file that is there must be a
// regular one, never a link (the store's own check, the same the listing uses); a missing
// one is allowed, so the Editor can write it.
func (a *app) openablePath(folder, name string) (string, error) {
	f, _, err := a.workspace.OpenKept(folder, name)
	switch {
	case err == nil:
		_ = f.Close()
	case errors.Is(err, os.ErrNotExist):
		// The Editor writes the missing file.
	default:
		return "", err
	}
	return filepath.Join(folder, filepath.FromSlash(name)), nil
}

// External is the Desktop app's process boundary: how a program is started, and how one is
// looked for on PATH. Production leaves it nil, so internal/process is used; a test passes
// one that starts nothing and looks nothing up, so no real program runs.
type External struct {
	// Start begins a composed program and returns at once. nil uses internal/process.
	Start func(*exec.Cmd) error
	// Lookup reports whether a program is on PATH. nil uses internal/process.
	Lookup func(string) bool
}

// WithExternal replaces the process boundary, for a test that starts no program.
func WithExternal(e External) Option { return func(c *config) { c.external = &e } }

var errDuringQuestion = errors.New("answer the Editor question first")

// startExternal starts a composed program without waiting for it.
func (a *app) startExternal(cmd tracker.Command) error {
	start := process.Start
	if a.external != nil && a.external.Start != nil {
		start = a.external.Start
	}
	return a.unlessAsking(func() error { return start(cmd.Cmd()) })
}

// unlessAsking runs open, which shows another program's window, unless an Editor question is
// up. That window would cover the question, and closing it would uncover a message already old
// enough to accept.
func (a *app) unlessAsking(open func() error) error {
	// Callers share the lock, so one never refuses another.
	if !a.server.editorQuestion.TryRLock() {
		return errDuringQuestion
	}
	defer a.server.editorQuestion.RUnlock()
	return open()
}

// externalLookup is how a terminal or an Editor is looked for: internal/process, or the
// test's own.
func (a *app) externalLookup(name string) bool {
	if a.external != nil && a.external.Lookup != nil {
		return a.external.Lookup(name)
	}
	_, err := process.LookPath(name)
	return err == nil
}

// editorOnPath reports whether the Editor's executable can be found. The Editor preference can include flags, which are ignored for lookup.
func (a *app) editorOnPath(editor string) bool {
	exe := tracker.EditorExecutable(editor)
	return exe != "" && !configfile.NetworkOrDevicePath(exe) && a.externalLookup(exe)
}
