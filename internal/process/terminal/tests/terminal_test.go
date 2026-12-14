package tests

import (
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/lukebrown14-code/rolecall/internal/process"
	"github.com/lukebrown14-code/rolecall/internal/process/terminal"
)

func TestRunCapturedReturnsOutputAndError(t *testing.T) {
	prog := process.Command("/bin/sh", "-c", "echo out; echo err >&2; exit 2")
	cmd := terminal.RunCaptured(prog, func(r process.CapturedResult) tea.Msg { return r })
	got := cmd().(process.CapturedResult)
	if got.Stdout != "out\n" || got.Stderr != "err\n" || got.Err == nil {
		t.Fatalf("got %+v", got)
	}
}
