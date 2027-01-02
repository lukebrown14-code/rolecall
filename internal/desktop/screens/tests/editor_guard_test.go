package screens_test

import (
	"context"
	"runtime"
	"slices"
	"sync/atomic"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/desktop/screens"
)

// waitingHost holds its first Editor question open until release closes, and cancels later ones.
type waitingHost struct {
	*fakeHost
	questions atomic.Int32
	opened    chan struct{}
	release   chan struct{}
}

func (h *waitingHost) ConfirmEditor(_ context.Context, _, _ string) (bool, error) {
	if h.questions.Add(1) == 1 {
		close(h.opened)
		<-h.release
	}
	return false, nil
}

func TestOnlyOneEditorQuestionIsOpen(t *testing.T) {
	e := &recordingEditor{installed: map[string]bool{"code": true}}
	h := &waitingHost{fakeHost: &fakeHost{}, opened: make(chan struct{}), release: make(chan struct{})}
	s := startMachineSettingsWith(t, "", screens.WithHost(h), screens.WithExternal(e.external()))
	t.Setenv("VISUAL", "code --shown")
	first := make(chan string, 1)
	go func() { first <- s.post("/files/edit?kind=config", nil) }()
	select {
	case <-h.opened:
	case answer := <-first:
		t.Fatal("no Editor question opened: ", answer)
	}

	t.Setenv("VISUAL", "code --other")
	second := s.post("/files/edit?kind=config", nil)
	close(h.release)
	says(t, <-first, "cancelled")
	says(t, second, "already open")
	if h.questions.Load() != 1 || len(e.started) != 0 {
		t.Fatalf("asked %d questions, want 1; started %v", h.questions.Load(), commandText(e))
	}
}

// The first check reads the start of the command as typed. A Linux or macOS shell then removes
// the quotes inside it, which leaves a network path. Windows keeps them in the program's name,
// so the path stays local.
func TestEditorRejectsNetworkPathBuiltByQuotes(t *testing.T) {
	var lookups []string
	ext := screens.External{Lookup: func(name string) bool { lookups = append(lookups, name); return true }}
	h := &editorHost{fakeHost: &fakeHost{}, allow: true}
	s := startMachineSettingsWith(t, "", screens.WithHost(h), screens.WithExternal(ext))
	for _, command := range []string{`/""/server/share/edit`, `/''/server/share/edit --wait`} {
		t.Setenv("VISUAL", command)
		s.post("/files/edit?kind=config", nil)
	}
	if runtime.GOOS == "windows" {
		if want := []string{`/""/server/share/edit`, `/''/server/share/edit`}; !slices.Equal(lookups, want) {
			t.Fatalf("looked up %q, want the names as typed %q", lookups, want)
		}
		return
	}
	if len(lookups) != 0 || len(h.asked) != 0 {
		t.Fatalf("looked up %q and asked about %q", lookups, h.asked)
	}
}
