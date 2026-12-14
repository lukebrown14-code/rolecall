package web

import (
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strconv"

	core "github.com/lukebrown14-code/rolecall/internal/app"
	configfile "github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/process"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// The actions that leave the browser: opening a file in the Owner's Editor, and the ad
// link. The link itself is drawn by templates/detail.html, and copying it is our own static
// script (static/screens/detail.js). Nothing here writes a file: the Editor writes what the
// Owner types, and the Desktop app never builds a document. Every address that opens a file
// is a token-checked POST, and a file is named by kind, never by a path from the browser.

// The kinds of file the Editor opens. A request names one of these and an identifier, not a
// path: the file must be one a listing of the Application holds.
const (
	editKindPage     = "page"     // a Markdown file of the Application folder
	editKindDocument = "document" // the file attached to a Document
	editKindMeta     = "meta"     // the Application's meta.yml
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

// openHref is the address of the POST that opens a file, or "" when nothing names one. A
// screen that holds a file's link, rather than a button, uses it.
func (a *app) openHref(id, kind, name, document string, line int) string {
	if b := a.openButton(id, kind, name, document, line); b != nil {
		return b.Href
	}
	return ""
}

// editorRoutes registers the POST that opens one file in the Owner's Editor, beside the
// other record routes (files.go).
func (a *app) editorRoutes(r router, t *template.Template) {
	r.post("/files/edit", a.openInEditor(t))
}

// openInEditor is POST /files/edit?app=&kind=&name=&document=&line=: it opens one file of
// the Application in the Owner's configured Editor, without waiting for it. The Editor is
// read afresh from config.toml, as Settings does, so a change takes effect at once.
func (a *app) openInEditor(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		say := func(message string) { draw(w, t, "feedback", feedback{Message: message}) }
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
		editor := configfile.ResolveEditor(cfg.Editor)
		if !a.editorOnPath(editor) {
			say("The editor " + editor + " is not installed. Open " + file + " in your editor.")
			return
		}
		cmd := core.EditFile(cfg.Editor, file, line)
		if kind == editKindPage && path.Base(filepath.ToSlash(file)) == fileNotes {
			if cmd, err = core.EditNotes(a.workspace, cfg.Editor, folder); err != nil {
				say("notes.md could not be created. Open " + file + " in your editor.")
				return
			}
		}
		if core.TerminalEditor(editor) {
			term, ok := terminalCommand(a.externalLookup, cmd)
			if !ok {
				say("A terminal editor needs a terminal window. Open " + file + " in your editor.")
				return
			}
			cmd = term
		}
		if err := a.startExternal(cmd); err != nil {
			say("The editor could not be started. Open " + file + " in your editor.")
			return
		}
		say("Opening " + filepath.Base(filepath.ToSlash(file)) + " in your editor")
	}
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

// terminalCommand runs c in a new terminal window, for a terminal Editor. The second result
// is false when no terminal can be found, so the caller can say so and show the path
// instead. xdg-terminal-exec is the freedesktop terminal launcher; the Owner's own terminal
// setting (W10) will reach here through the same process boundary.
func terminalCommand(has func(string) bool, c core.Command) (core.Command, bool) {
	if has != nil && has("xdg-terminal-exec") {
		return core.Command{Name: "xdg-terminal-exec", Args: append([]string{"--", c.Name}, c.Args...)}, true
	}
	return core.Command{}, false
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

// startExternal starts a composed program without waiting for it.
func (a *app) startExternal(cmd core.Command) error {
	start := process.Start
	if a.external != nil && a.external.Start != nil {
		start = a.external.Start
	}
	return start(cmd.Cmd())
}

// externalLookup is how a terminal or an Editor is looked for: internal/process, or the
// test's own.
func (a *app) externalLookup(name string) bool {
	if a.external != nil && a.external.Lookup != nil {
		return a.external.Lookup(name)
	}
	return process.OnPath(name)
}

// editorOnPath reports whether the Editor's executable can be found. The first shell word is
// the program; its flags and later words are not checked.
func (a *app) editorOnPath(editor string) bool {
	exe := core.FirstShellWord(editor)
	return exe != "" && a.externalLookup(exe)
}
