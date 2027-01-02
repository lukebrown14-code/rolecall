package screens

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
	"time"

	configfile "github.com/lukebrown14-code/rolecall/internal/config"
)

// questionHost runs ask while its question is open, then approves.
type questionHost struct {
	stubHost
	ask func()
}

func (h questionHost) ConfirmEditor(context.Context, string, string) (bool, error) {
	h.ask()
	return true, nil
}

// The Owner may take longer than writeTimeout to answer, so the deadline stops while a
// question is open and starts afresh for the answer.
func TestEditorQuestionHoldsTheWriteDeadline(t *testing.T) {
	w := &streamWriter{header: http.Header{}, deadline: time.Now()}
	r := httptest.NewRequest(http.MethodPost, "/files/edit", nil)
	a := &app{machine: &Machine{Path: filepath.Join(t.TempDir(), "config.toml")}, server: &Server{cfg: config{writeTimeout: writeTimeout}}}
	asked := 0
	a.host = questionHost{ask: func() {
		asked++
		if !w.deadline.IsZero() {
			t.Error("the write deadline runs while the question is open")
		}
	}}
	if _, err := a.approveEditor(w, r, "code", "notes.md"); err != nil {
		t.Fatal(err)
	}
	if left := time.Until(w.deadline); asked != 1 || left <= writeTimeout/2 || left > writeTimeout {
		t.Errorf("asked %d times; the answer has %v to be written", asked, left)
	}
}

// The page that asked can go just as the Owner approves. Nobody is then there to see the Editor open.
func TestAnApprovalAfterThePageHasGoneIsIgnored(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	a := &app{machine: &Machine{Path: path}, server: &Server{cfg: config{writeTimeout: writeTimeout}}}
	ctx, leave := context.WithCancel(t.Context())
	a.host = questionHost{ask: leave}
	w := &streamWriter{header: http.Header{}, deadline: time.Now()}
	r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/files/edit", nil)
	if _, err := a.approveEditor(w, r, "code", "notes.md"); err == nil || configfile.EditorApproved(path, "code") {
		t.Errorf("late approval: %v, approved %v", err, configfile.EditorApproved(path, "code"))
	}
	if a.server.editorRefusals != 1 {
		t.Errorf("%d refusals counted, want 1", a.server.editorRefusals)
	}
}
