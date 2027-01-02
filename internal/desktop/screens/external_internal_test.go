package screens

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/process"
	"github.com/lukebrown14-code/rolecall/internal/reveal"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// A program started now would cover the Editor question, and closing it would uncover a
// message already old enough to accept.
func TestNoProgramStartsDuringAnEditorQuestion(t *testing.T) {
	started := 0
	a := &app{server: &Server{}, external: &External{Start: func(*exec.Cmd) error { started++; return nil }}}
	cmd := tracker.Open("fictional.md", false)
	release, err := process.Hold(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if err := a.startExternal(cmd); !errors.Is(err, process.ErrHeld) || started != 0 {
		t.Errorf("during a question: %v, %d started", err, started)
	}
	release()
	if err := a.startExternal(cmd); err != nil || started != 1 {
		t.Errorf("after a question: %v, %d started", err, started)
	}
	// Another program starting does not refuse this one.
	if err := process.UnlessHeld(func() error { return a.startExternal(cmd) }); err != nil || started != 2 {
		t.Errorf("beside another start: %v, %d started", err, started)
	}
}

// revealHost shows files as the desktop window does.
type revealHost struct{ stubHost }

func (revealHost) Reveal(paths ...string) error { return reveal.RevealPaths(paths...) }

// The file manager is another program's window too.
func TestNoFileIsRevealedDuringAnEditorQuestion(t *testing.T) {
	testenv.SkipOnWindows(t, "the stand-in file managers are /bin/sh scripts")
	if runtime.GOOS != linuxOS && runtime.GOOS != macOS {
		t.Skip("no file manager to stand in for")
	}
	bin, shown := t.TempDir(), filepath.Join(t.TempDir(), "shown")
	// Linux falls back from the first to the second. macOS has only open.
	for _, name := range []string{"gdbus", "xdg-open", "open"} {
		if err := os.WriteFile(filepath.Join(bin, name), []byte("#!/bin/sh\n: > \"$ROLECALL_TEST_SHOWN\"\n"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", bin)
	t.Setenv("ROLECALL_TEST_SHOWN", shown)
	file := filepath.Join(t.TempDir(), "fictional.pdf")
	if err := os.WriteFile(file, []byte("fictional"), 0o600); err != nil {
		t.Fatal(err)
	}
	a := &app{server: &Server{}, host: revealHost{}, reveals: newTokenStore[[]string](revealMaxEntries)}
	target := "/files/reveal?" + paramRevealToken + "=" + a.reveals.put([]string{file})
	ask := func() string {
		w := httptest.NewRecorder()
		a.revealDownloads(a.parse())(w, httptest.NewRequest(http.MethodPost, target, nil))
		return w.Body.String()
	}
	release, err := process.Hold(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	said := ask()
	release()
	if _, err := os.Stat(shown); err == nil || !strings.Contains(said, process.ErrHeld.Error()) {
		t.Errorf("during a question: shown %v, said %q", err == nil, said)
	}
	said = ask()
	if _, err := os.Stat(shown); err != nil {
		t.Errorf("after a question: %v, said %q", err, said)
	}
}
