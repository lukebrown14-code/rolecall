package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/build"
	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/process"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/sweep"
)

// This file composes every external action. A front end runs the Command it is given and
// hands a captured run's outcome back to the matching Parse function. The Build runs in
// process: BuildApplication and BuildCV run it and return its result.

// Command is one external program to run, composed and not yet started.
type Command struct {
	Name string
	Args []string
	Dir  string // the start folder; empty means the caller's own
}

// Cmd is c ready for a runner of internal/process or internal/process/terminal.
func (c Command) Cmd() *exec.Cmd {
	cmd := process.Command(c.Name, c.Args...)
	cmd.Dir = c.Dir
	return cmd
}

// actionShell runs the actions that need a shell. What the Owner or a file names reaches
// it as a positional parameter, never as script text.
const actionShell = "/bin/sh"

// Plugin scripts run under actionPython and take the Workspace after pluginDataFlag.
const (
	actionPython   = "python3"
	pluginDataFlag = "--data"
)

func pluginCommand(plugin, script string, args ...string) Command {
	return Command{Name: actionPython, Args: append([]string{filepath.Join(plugin, "scripts", script)}, args...)}
}

// capturedText is a captured run's stdout then stderr, blank lines trimmed.
func capturedText(r process.CapturedResult) string {
	out := strings.TrimSpace(r.Stdout)
	if e := strings.TrimSpace(r.Stderr); e != "" {
		if out != "" {
			out += "\n"
		}
		out += e
	}
	return out
}

// Build.

// Buildable reports whether a can be built: a Lead or Draft whose Documents are Written
// or Ready (Ready is rebuilt).
func Buildable(a store.Application) bool {
	if a.Malformed != nil {
		return false
	}
	if !a.Unsent() {
		return false
	}
	return a.Documents == store.DocsWritten || a.Documents == store.DocsReady
}

// BuildApplication builds the Application's Documents (internal/build). It runs other
// programs and may fetch the links in them, so a front end calls it off its own loop.
func BuildApplication(ctx context.Context, s *store.Store, plugin, folder string) BuildResult {
	builder := build.Builder{Store: s, Plugin: plugin}
	return buildResult(builder.Application(ctx, folder, build.Options{}))
}

// BuildCV builds cv/<name>.md with the Profile's General headline.
func BuildCV(ctx context.Context, s *store.Store, plugin, name string) BuildResult {
	builder := build.Builder{Store: s, Plugin: plugin}
	return buildResult(builder.CV(ctx, name, nil))
}

// BuildResult is a finished build.
type BuildResult struct {
	Output string // what the build printed, for a failure report
	Err    error
}

// buildResult is a Build's notes, then why it stopped, as build.py's output reads.
func buildResult(r build.Result, err error) BuildResult {
	ran := process.CapturedResult{Stdout: strings.Join(r.Notes, "\n"), Err: err}
	if err != nil {
		ran.Stderr = err.Error()
	}
	return BuildResult{Output: capturedText(ran), Err: err}
}

// URL fetch for Add.

// FetchGenericReason is given when a failed fetch has no plainer reason.
const FetchGenericReason = "Could not fetch the job description"

// FetchMeta is what the ad's page says that the Add form fills in.
type FetchMeta struct {
	Role    string
	Company string
	Closes  string
}

// FetchResult is a URL fetch's outcome. Failed is the one-line reason when the fetch did
// not produce a usable ad; it is empty on success.
type FetchResult struct {
	URL     string
	JD      string
	Signals []string
	Meta    FetchMeta
	Failed  string
}

// FetchAd reads the ad at link without saving anything (internal/sweep). It waits on the
// network, up to two requests of 20s each, so a front end calls it off its own loop.
func FetchAd(ctx context.Context, s *store.Store, link string) FetchResult {
	ad, err := sweep.FetchAd(ctx, s, link)
	if err != nil {
		return FetchResult{URL: link, Failed: fetchReason(err)}
	}
	signals := make([]string, 0, len(ad.Signals))
	for _, signal := range ad.Signals {
		signals = append(signals, strings.TrimSpace(signal.Label))
	}
	return FetchResult{URL: link, JD: ad.Text, Signals: signals,
		Meta: FetchMeta{Role: ad.Title, Company: ad.Company, Closes: ad.Closes}}
}

// fetchKindReasons is the message shown for each failure kind of a fetch.
var fetchKindReasons = map[string]string{
	"login_wall":    "That site needs a login, so rolecall cannot read it. Paste the job description instead",
	"blocked":       "The site refused the request, as many job sites do. Paste the job description instead",
	"not_found":     "That page was not found; the ad may have been taken down. Check the link",
	"timeout":       "The site took too long to answer. Try again, or paste the job description",
	"bad_url":       "That is not a web address; it must start with http:// or https://",
	"non_html":      "That link is a file, not a web page. Open it and paste the job description instead",
	"unreachable":   "Could not reach the site. Check your connection and the link",
	"thin_page":     "The page loaded but its ad is built in the browser. Paste the job description instead",
	"local_address": "That address is on this machine or a local network, so rolecall does not fetch it. Paste the job description instead",
	"credentials":   "That address holds a user name or password, which rolecall does not send. Remove it from the URL",
}

// fetchReason is the message for a failed fetch: the kind's own wording, or what is wrong
// with workspace.json.
func fetchReason(err error) string {
	var failed *sweep.FetchError
	if errors.As(err, &failed) {
		if reason, ok := fetchKindReasons[failed.Kind]; ok {
			return reason
		}
		return failed.Message
	}
	var rules *store.RulesError
	if errors.As(err, &rules) {
		return rules.Error()
	}
	return FetchGenericReason
}

// Source check.

// CheckSource runs the Plugin's sweep.py against the one Source called name.
func CheckSource(plugin, workspace, name string) Command {
	return pluginCommand(plugin, "sweep.py", pluginDataFlag, workspace, "--test-source", name)
}

// SourceCheck is what sweep.py --test-source found.
type SourceCheck struct {
	Name   string `json:"name"` // the Source asked about
	OK     bool   `json:"ok"`
	Count  int    `json:"count"`
	Access string `json:"access"`
	Note   string `json:"note"`
}

// ParseSourceCheck reads a captured Source check of name, from the last line the script
// printed. Output that is not the expected line is an error.
func ParseSourceCheck(name string, r process.CapturedResult) (SourceCheck, error) {
	line := strings.TrimSpace(r.Stdout)
	if i := strings.LastIndex(line, "\n"); i >= 0 {
		line = line[i+1:]
	}
	var check SourceCheck
	if err := json.Unmarshal([]byte(line), &check); err != nil {
		out := capturedText(r)
		if out == "" && r.Err != nil {
			out = r.Err.Error()
		}
		return SourceCheck{}, fmt.Errorf("checking %s failed: %s", name, sourceCheckReason(out))
	}
	check.Name = name
	return check, nil
}

// sourceCheckReason is the first non-blank line of a failed check's output.
func sourceCheckReason(out string) string {
	for _, l := range strings.Split(out, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			return l
		}
	}
	return "no output"
}

// Open in the Editor.

// EditFile opens path in the Owner's Editor (config.ResolveEditor of configured), at line
// when line > 0 and the Editor takes one. The editor preference may include flags or
// quoted executable paths, so the filename is passed as a shell positional argument and
// the path stays literal.
func EditFile(configured, path string, line int) Command {
	editor := config.ResolveEditor(configured)
	before, after := editorLineArgs(FirstShellWord(editor), line)
	return Command{Name: actionShell, Args: []string{"-c", "exec " + editor + before + " \"$1\"" + after, "rolecall-editor", path}}
}

// EditNotes opens the Application's notes.md, creating it first if missing.
func EditNotes(s *store.Store, editor, folder string) (Command, error) {
	if err := s.EnsureNotes(folder); err != nil {
		return Command{}, err
	}
	return EditFile(editor, filepath.Join(folder, "notes.md"), 0), nil
}

// EditConfig opens the config.toml at path, creating it empty first if missing.
func EditConfig(editor, path string) (Command, error) {
	if err := config.Ensure(path); err != nil {
		return Command{}, err
	}
	return EditFile(editor, path, 0), nil
}

// editorLineArgs is how an Editor is told to open at a line: +N for the vi and Emacs
// families and nano, path:N for Sublime Text, Zed and Helix, -g path:N for VS Code.
// Any other Editor, or line 0, opens at the top.
func editorLineArgs(editor string, line int) (before, after string) {
	if line <= 0 {
		return "", ""
	}
	switch filepath.Base(editor) {
	case "vi", "vim", "nvim", "view", "nano", "pico", "emacs", "emacsclient", "micro", "kak", "joe", "mg", "ne":
		return fmt.Sprintf(" +%d", line), ""
	case "subl", "zed", "hx", "helix":
		return "", fmt.Sprintf(":%d", line)
	case "code", "codium", "cursor":
		return " -g", fmt.Sprintf(":%d", line)
	}
	return "", ""
}

// CommandOnPath reports whether the executable of a command line can be found: the first
// word, with surrounding quotes honored, looked up on PATH (or used directly when it
// contains a slash). Flags and later arguments are not checked.
func CommandOnPath(command string) bool {
	exe := FirstShellWord(command)
	return exe != "" && process.OnPath(exe)
}

// FirstShellWord returns the first shell word of command, unquoting '...' and "..." and
// treating a backslash as escaping the next character outside single quotes.
func FirstShellWord(command string) string {
	var w []rune
	var quote rune
	started := false
	rs := []rune(command)
	for i := 0; i < len(rs); i++ {
		c := rs[i]
		switch {
		case quote == '\'':
			if c == '\'' {
				quote = 0
			} else {
				w = append(w, c)
			}
		case c == '\\' && i+1 < len(rs):
			i++
			w = append(w, rs[i])
		case quote == '"':
			if c == '"' {
				quote = 0
			} else {
				w = append(w, c)
			}
		case c == '\'' || c == '"':
			quote, started = c, true
		case c == ' ' || c == '\t':
			if started || len(w) > 0 {
				return string(w)
			}
		default:
			w = append(w, c)
			started = true
		}
	}
	return string(w)
}

// Open in the browser, or with the desktop.

// Open opens a document or URL with the desktop launcher; reveal shows path in the file
// manager where the system can.
func Open(path string, reveal bool) Command {
	if runtime.GOOS == "linux" && process.IsWSL() {
		return WSLDesktopCommand(path, process.OnPath("wslview"), process.OnPath("xdg-open"))
	}
	return DesktopCommand(runtime.GOOS, path, reveal)
}

// DesktopCommand is Open for a platform (a GOOS value) outside WSL.
func DesktopCommand(platform, path string, reveal bool) Command {
	switch platform {
	case "darwin":
		if reveal {
			return Command{Name: "open", Args: []string{"-R", path}}
		}
		return Command{Name: "open", Args: []string{path}}
	case "windows":
		return Command{Name: "rundll32.exe", Args: []string{"url.dll,FileProtocolHandler", path}}
	default:
		return Command{Name: "xdg-open", Args: []string{path}}
	}
}

// WSLDesktopCommand opens a path or URL from inside WSL, where xdg-open is often not
// installed. wslview (wslu) is preferred; a working xdg-open is next, since it may be
// wired to a Windows browser; otherwise Windows' explorer.exe gets the path through
// wslpath, which turns a Linux path into one Windows can read. URLs go to explorer.exe
// unchanged. explorer.exe exits 1 even when it succeeds, so only a status above 1 (missing program) is an error.
func WSLDesktopCommand(path string, hasWslview, hasXdgOpen bool) Command {
	switch {
	case hasWslview:
		return Command{Name: "wslview", Args: []string{path}}
	case hasXdgOpen:
		return Command{Name: "xdg-open", Args: []string{path}}
	case strings.HasPrefix(path, "/"):
		return Command{Name: actionShell, Args: []string{"-c", `explorer.exe "$(wslpath -w "$1")"; [ $? -le 1 ]`, "rolecall-open", path}}
	default:
		return Command{Name: actionShell, Args: []string{"-c", `explorer.exe "$1"; [ $? -le 1 ]`, "rolecall-open", path}}
	}
}

// Links. An Application's link is the url in its meta.yml: the job ad. Only http and https
// links are acted on: meta.yml is written by the Harness too, and the desktop launcher
// would open anything else it names, such as a local file or an app.

// WebLink is the Application's ad URL when it is an http or https link.
func WebLink(a store.Application) (string, bool) {
	raw := strings.TrimSpace(a.URL)
	if store.WebURL(raw) == nil {
		return "", false
	}
	return raw, true
}

// ErrNoClipboard means no clipboard program was found for this system.
var ErrNoClipboard = process.ErrNoClipboard

// CopyLink puts link on the clipboard with write, or with the system's clipboard program
// when write is nil.
func CopyLink(link string, write func(string) error) error {
	if write == nil {
		write = process.CopyToClipboard
	}
	return write(link)
}

// Download PDFs.

// Download copies one set of built PDFs (an Application's out/*.pdf, or a CV's PDF) into
// the downloads folder. It never replaces a file of the same name unasked: Copy stops at
// each clash until Overwrite, OverwriteRest or Skip answers it.
type Download struct {
	folder string
	pdfs   []string
	// copyPDF copies one of pdfs, replacing a file of that name only when overwrite is set.
	copyPDF func(name string, overwrite bool) error
	next    int // index into pdfs of the next file, or of the clashing one
	copied  int
}

// ApplicationDownload copies every out/*.pdf of the Application into dir.
func ApplicationDownload(s *store.Store, a store.Application, dir string) Download {
	return Download{folder: a.Folder, pdfs: a.PDFs, copyPDF: func(name string, overwrite bool) error {
		return s.CopyPDF(a.Folder, name, dir, overwrite)
	}}
}

// CVDownload copies a CV's built PDF into dir.
func CVDownload(s *store.Store, cv store.CV, dir string) Download {
	return Download{folder: s.Root(), pdfs: []string{cv.PDF}, copyPDF: func(_ string, overwrite bool) error {
		return s.CopyCVPDF(cv, dir, overwrite)
	}}
}

// Copy copies the rest of the PDFs. It reports clash when the next one is already there.
func (d *Download) Copy() (clash bool, err error) {
	for ; d.next < len(d.pdfs); d.next++ {
		err := d.copyPDF(d.pdfs[d.next], false)
		if errors.Is(err, os.ErrExist) {
			return true, nil
		}
		if err != nil {
			return false, err
		}
		d.copied++
	}
	return false, nil
}

// Overwrite replaces the clashing file and moves past it.
func (d *Download) Overwrite() error {
	if err := d.copyPDF(d.pdfs[d.next], true); err != nil {
		return err
	}
	d.copied++
	d.next++
	return nil
}

// OverwriteRest replaces the clashing file and every later one without asking again.
func (d *Download) OverwriteRest() error {
	for d.next < len(d.pdfs) {
		if err := d.Overwrite(); err != nil {
			return err
		}
	}
	return nil
}

// Skip leaves the clashing file as it is.
func (d *Download) Skip() { d.next++ }

// Clash is the name of the file Copy stopped at.
func (d Download) Clash() string { return d.pdfs[d.next] }

// Position is the clashing file's place in the set, counting from 1, and the set's size.
func (d Download) Position() (file, total int) { return d.next + 1, len(d.pdfs) }

// Copied is how many PDFs have been copied.
func (d Download) Copied() int { return d.copied }

// Folder is where the PDFs come from: the Application folder, or the Workspace for a CV.
func (d Download) Folder() string { return d.folder }

// Harness.

// harnessArgZero is $0 of the Harness script: /bin/sh -c SCRIPT rolecall-harness DIR SKILL.
const harnessArgZero = "rolecall-harness"

// harnessRefs maps each template placeholder to the positional parameter that carries it.
var harnessRefs = []struct{ placeholder, ref string }{
	{"{dir}", "${1}"},
	{"{skill}", "${2}"},
}

// Harness runs the Owner's Harness command template for a skill on an Application folder.
// The folder and the skill never enter the script text: the placeholders become
// positional-parameter references, so a folder path holding $(...), backticks or quotes
// reaches the Harness as one literal argument (docs/harnesses.md). It starts in the
// Workspace, wherever rolecall was launched: the skills read profile/ and write into
// jobs/, and a Harness treats its start folder as the project it may edit without asking.
func Harness(template, skill, folder, workspace string) Command {
	dir, err := filepath.Abs(folder)
	if err != nil {
		dir = folder
	}
	return Command{Name: actionShell, Args: []string{"-c", harnessScript(template), harnessArgZero, dir, skill}, Dir: workspace}
}

// HarnessError turns a nonzero Harness exit into the line the Owner reads; every other
// error passes through unchanged.
func HarnessError(err error) error {
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return fmt.Errorf("Harness exited with status %d", exit.ExitCode())
	}
	return err
}

// harnessScript replaces {dir} with a reference to $1 and {skill} with one to $2, quoted
// for where the placeholder sits: bare it becomes "${1}"; inside double quotes, ${1};
// inside single quotes, which expand nothing, it closes them, adds "${1}" and reopens them.
// Quoting inside a $(...) or backtick substitution is not tracked.
func harnessScript(template string) string {
	const (
		bare = iota
		single
		double
	)
	var b strings.Builder
	state := bare
	for i := 0; i < len(template); {
		if placeholder, ref, ok := harnessPlaceholderAt(template[i:]); ok {
			switch state {
			case bare:
				b.WriteString(`"` + ref + `"`)
			case double:
				b.WriteString(ref)
			case single:
				b.WriteString(`'"` + ref + `"'`)
			}
			i += len(placeholder)
			continue
		}
		c := template[i]
		switch {
		case c == '\\' && state != single && i+1 < len(template):
			b.WriteString(template[i : i+2]) // an escaped character never opens or closes a quote
			i += 2
			continue
		case c == '\'' && state == bare:
			state = single
		case c == '\'' && state == single:
			state = bare
		case c == '"' && state == bare:
			state = double
		case c == '"' && state == double:
			state = bare
		}
		b.WriteByte(c)
		i++
	}
	return b.String()
}

// harnessPlaceholderAt reports the placeholder s starts with, if any, and its reference.
func harnessPlaceholderAt(s string) (placeholder, ref string, ok bool) {
	for _, r := range harnessRefs {
		if strings.HasPrefix(s, r.placeholder) {
			return r.placeholder, r.ref, true
		}
	}
	return "", "", false
}
