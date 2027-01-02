package screens

import (
	"errors"
	"os/exec"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// A program started now would cover the Editor question, and closing it would uncover a
// message already old enough to accept.
func TestNoProgramStartsDuringAnEditorQuestion(t *testing.T) {
	t.Parallel()
	started := 0
	a := &app{server: &Server{}, external: &External{Start: func(*exec.Cmd) error { started++; return nil }}}
	cmd := tracker.Open("fictional.md", false)
	a.server.editorQuestion.Lock()
	if err := a.startExternal(cmd); !errors.Is(err, errDuringQuestion) || started != 0 {
		t.Errorf("during a question: %v, %d started", err, started)
	}
	a.server.editorQuestion.Unlock()
	if err := a.startExternal(cmd); err != nil || started != 1 {
		t.Errorf("after a question: %v, %d started", err, started)
	}
	// Another program starting does not refuse this one.
	a.server.editorQuestion.RLock()
	defer a.server.editorQuestion.RUnlock()
	if err := a.startExternal(cmd); err != nil || started != 2 {
		t.Errorf("beside another start: %v, %d started", err, started)
	}
}
