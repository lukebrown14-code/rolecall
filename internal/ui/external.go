package ui

import (
	"os/exec"
	"path/filepath"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/lukebrown14-code/rolecall/internal/app"
	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/process"
	"github.com/lukebrown14-code/rolecall/internal/process/terminal"
	"github.com/lukebrown14-code/rolecall/internal/ui/settings"
)

// ExternalRunner substitutes the suspend/run/resume boundary in tests.
type ExternalRunner = terminal.ExternalRunner

// CapturedResult is a captured run's outcome: what it printed and how it ended.
type CapturedResult = process.CapturedResult

// CapturedRunner substitutes the background run in tests: it starts a command
// without suspending the TUI and reports its output through done.
type CapturedRunner = terminal.CapturedRunner

// ResolveEditor follows the Owner's configured editor preference.
func ResolveEditor(configured string) string { return config.ResolveEditor(configured) }

// editorOnPath reports whether the executable of an Editor command can be found.
func editorOnPath(command string) bool { return app.CommandOnPath(command) }

// firstWord returns the first shell word of command, unquoted.
func firstWord(command string) string { return app.FirstShellWord(command) }

type externalFinished struct {
	folder string
	err    error
	toast  string // shown when the run succeeded
}

// suspend is the interactive half of the process boundary: the TUI steps aside while c
// runs, and resumes with the message done builds from how it ended.
func (m model) suspend(c app.Command, done tea.ExecCallback) tea.Cmd {
	runner := m.external
	if runner == nil {
		runner = terminal.Exec
	}
	return runner(c.Cmd(), done)
}

// runExternal runs c interactively; completion always rescans.
func (m model) runExternal(folder string, c app.Command) tea.Cmd {
	return m.suspend(c, func(err error) tea.Msg { return externalFinished{folder: folder, err: err} })
}

// runHandoff is runExternal for a Handoff: the folder is rescanned when the Harness exits,
// and a nonzero exit is named for the feedback line.
func (m model) runHandoff(folder string, c app.Command, toast string) tea.Cmd {
	return m.suspend(c, func(err error) tea.Msg {
		return externalFinished{folder: folder, err: app.HarnessError(err), toast: toast}
	})
}

// runCaptured is the other half of the process boundary: it runs a command in the
// background, without suspending, and keeps its output. The caller supplies done,
// which builds the message the model handles when the run ends.
func (m model) runCaptured(c app.Command, done func(CapturedResult) tea.Msg) tea.Cmd {
	runner := m.captured
	if runner == nil {
		runner = runCapturedProcess
	}
	return runner(c.Cmd(), done)
}

// runCapturedProcess is the default captured runner: no suspend, stdout, stderr
// and the exit status kept.
func runCapturedProcess(c *exec.Cmd, done func(CapturedResult) tea.Msg) tea.Cmd {
	return terminal.RunCaptured(c, done)
}

// runEditor opens path in the Owner's Editor, at line when line > 0 and the Editor takes one.
func (m model) runEditor(folder, path string, line int) tea.Cmd {
	return m.runExternal(folder, app.EditFile(m.editor, path, line))
}

// editFile opens a file of the Application folder in the Owner's editor.
func (m model) editFile(folder, name string) tea.Cmd {
	return m.runEditor(folder, filepath.Join(folder, name), 0)
}

// editFileAt is editFile at a line, for an Editor known to take one.
func (m model) editFileAt(folder, name string, line int) tea.Cmd {
	return m.runEditor(folder, filepath.Join(folder, name), line)
}

func (m model) editNotes(folder string) tea.Cmd {
	return func() tea.Msg {
		c, err := app.EditNotes(m.store, m.editor, folder)
		if err != nil {
			return externalFinished{folder: folder, err: err}
		}
		return m.runExternal(folder, c)()
	}
}

// editConfig opens config.toml in the Editor, creating it empty first if missing. The
// Settings screen reloads when the Editor exits.
func (m model) editConfig() tea.Cmd {
	if m.configHome == "" {
		return nil
	}
	path, root := config.Path(m.configHome), m.store.Root()
	return func() tea.Msg {
		c, err := app.EditConfig(m.editor, path)
		if err != nil {
			return externalFinished{folder: root, err: err}
		}
		return m.runExternal(root, c)()
	}
}

// Option configures the external-program boundary.
type Option func(*model)

// WithExternalRunner injects a runner for external programs.
func WithExternalRunner(r ExternalRunner) Option { return func(m *model) { m.external = r } }

// WithCapturedRunner injects a runner for captured (background) programs.
func WithCapturedRunner(r CapturedRunner) Option { return func(m *model) { m.captured = r } }

// WithPlugin sets the path to the Plugin (rolecall/plugin); unset disables b.
func WithPlugin(path string) Option { return func(m *model) { m.plugin = path } }

// WithHarness sets the Harness command template for Handoff (f/p); unset hides them.
func WithHarness(template string) Option { return func(m *model) { m.harness = template } }

// WithEditor sets the configured editor command.
func WithEditor(editor string) Option { return func(m *model) { m.editor = editor } }

// WithEditorSource names where the effective Editor came from (config.EditorSource),
// for the Settings view.
func WithEditorSource(source string) Option { return func(m *model) { m.editorSource = source } }

// SettingSources records where each of the other effective settings came from, for the
// Settings view. An empty source is left unnamed.
type SettingSources = settings.Sources

// WithSettingSources names where each effective setting came from.
func WithSettingSources(s SettingSources) Option { return func(m *model) { m.sources = s } }

// WithFollowUpDays sets the configured follow-up period.
func WithFollowUpDays(days int) Option { return func(m *model) { m.followUpDays = days } }

// WithWatch turns on live refresh: the Workspace's job folders are watched and
// changes are rescanned after a quiet window of the given length.
func WithWatch(window time.Duration) Option { return func(m *model) { m.watchWindow = window } }

// openPath opens a document or reveals the downloads folder with the desktop launcher.
func (m model) openPath(folder, path string, reveal bool) tea.Cmd {
	return m.runExternal(folder, app.Open(path, reveal))
}
