package app

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/process"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/sweep"
)

// This file composes every external action. A front end runs the Command it is given and
// runs it through internal/process.

// Command is one external program to run, composed and not yet started.
type Command struct {
	Name string
	Args []string
	Dir  string // the start folder; empty means the caller's own
}

// Cmd is c ready for a runner of internal/process.
func (c Command) Cmd() *exec.Cmd {
	cmd := process.Command(c.Name, c.Args...)
	cmd.Dir = c.Dir
	return cmd
}

// actionShell runs the actions that need a shell. What the Owner or a file names reaches
// it as a positional parameter, never as script text.
const actionShell = "/bin/sh"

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

// FetchAd reads the ad at link through web without saving anything (internal/sweep). It
// waits on the network, up to two requests of 20s each, so a front end calls it off its own
// loop. Production passes the zero sweep.Fetcher.
func FetchAd(ctx context.Context, web sweep.Fetcher, s *store.Store, link string) FetchResult {
	ad, err := web.FetchAd(ctx, s, link)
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

// CheckSource checks one Source of the Workspace's registry through the Sweep's guarded
// transport (internal/sweep). It waits on the network, so a front end calls it off its own
// loop. Production passes the zero sweep.Fetcher.
func CheckSource(ctx context.Context, web sweep.Fetcher, s *store.Store, name string) (SourceCheck, error) {
	return web.CheckSource(ctx, s, name)
}

// SourceCheck is what checking one Source found.
type SourceCheck = sweep.SourceCheck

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

// terminalEditors are the Editors that draw in a terminal and so need a terminal window:
// the families editorLineArgs numbers with +N, plus the Helix family (which numbers with
// path:N but is still a terminal program). A front end without a terminal of its own must
// start one for these, or hand the path to the Owner instead.
var terminalEditors = map[string]bool{
	"vi": true, "vim": true, "nvim": true, "view": true, "nano": true, "pico": true,
	"emacs": true, "emacsclient": true, "micro": true, "kak": true, "joe": true, "mg": true,
	"ne": true, "hx": true, "helix": true,
}

// TerminalEditor reports whether an Editor command runs in a terminal, and so needs one.
// A GUI Editor, or one rolecall does not know, is not one.
func TerminalEditor(editor string) bool {
	return terminalEditors[filepath.Base(FirstShellWord(editor))]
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
