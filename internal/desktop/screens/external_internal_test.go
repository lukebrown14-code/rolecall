package screens

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os/exec"
	"strings"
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

// revealHost counts the files it is asked to show.
type revealHost struct {
	stubHost
	shown *int
}

func (h revealHost) Reveal(paths ...string) error { *h.shown += len(paths); return nil }

// The file manager is another program's window too.
func TestNoFileIsRevealedDuringAnEditorQuestion(t *testing.T) {
	t.Parallel()
	shown := 0
	a := &app{server: &Server{}, host: revealHost{shown: &shown}, reveals: newTokenStore[[]string](revealMaxEntries)}
	target := "/files/reveal?" + paramRevealToken + "=" + a.reveals.put([]string{"/tmp/fictional.pdf"})
	reveal := func() string {
		w := httptest.NewRecorder()
		a.revealDownloads(a.parse())(w, httptest.NewRequest(http.MethodPost, target, nil))
		return w.Body.String()
	}
	a.server.editorQuestion.Lock()
	if said := reveal(); shown != 0 || !strings.Contains(said, errDuringQuestion.Error()) {
		t.Errorf("during a question: %d shown, said %q", shown, said)
	}
	a.server.editorQuestion.Unlock()
	if said := reveal(); shown != 1 {
		t.Errorf("after a question: %d shown, said %q", shown, said)
	}
}
