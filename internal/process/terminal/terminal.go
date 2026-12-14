// Package terminal is the half of rolecall's process boundary that a terminal front end
// needs: programs run as Bubble Tea commands, reporting back with a message. It is apart
// from internal/process so that no shared package imports a terminal UI library.
package terminal

import (
	"bytes"
	"os/exec"

	tea "charm.land/bubbletea/v2"
	"github.com/lukebrown14-code/rolecall/internal/process"
)

type ExternalRunner func(*exec.Cmd, tea.ExecCallback) tea.Cmd

type CapturedRunner func(*exec.Cmd, func(process.CapturedResult) tea.Msg) tea.Cmd

func Exec(c *exec.Cmd, done tea.ExecCallback) tea.Cmd { return tea.ExecProcess(c, done) }

func RunCaptured(c *exec.Cmd, done func(process.CapturedResult) tea.Msg) tea.Cmd {
	return func() tea.Msg {
		var stdout, stderr bytes.Buffer
		c.Stdout, c.Stderr = &stdout, &stderr
		err := c.Run()
		return done(process.CapturedResult{Stdout: stdout.String(), Stderr: stderr.String(), Err: err})
	}
}
