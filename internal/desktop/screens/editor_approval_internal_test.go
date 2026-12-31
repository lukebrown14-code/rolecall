package screens

import (
	"context"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// questionHost runs ask while its question is open, then approves.
type questionHost struct {
	stubHost
	ask func()
}

func (h questionHost) ConfirmEditor(context.Context, string) (bool, error) {
	h.ask()
	return true, nil
}

// The Owner may take longer than writeTimeout to answer, so the deadline stops while a
// question is open and starts afresh for the answer. A second question waits for no one.
func TestEditorQuestionHoldsTheWriteDeadline(t *testing.T) {
	w := &streamWriter{header: http.Header{}, deadline: time.Now()}
	r := httptest.NewRequest(http.MethodPost, "/files/edit", nil)
	a := &app{machine: &Machine{Path: filepath.Join(t.TempDir(), "config.toml")}, server: &Server{}}
	asked := 0
	a.host = questionHost{ask: func() {
		asked++
		if !w.deadline.IsZero() {
			t.Error("the write deadline runs while the question is open")
		}
		if err := a.approveEditor(w, r, "other"); err == nil || !strings.Contains(err.Error(), "already open") {
			t.Errorf("a second question at once: %v", err)
		}
	}}
	if err := a.approveEditor(w, r, "code"); err != nil {
		t.Fatal(err)
	}
	if left := time.Until(w.deadline); asked != 1 || left <= writeTimeout/2 || left > writeTimeout {
		t.Errorf("asked %d times; the answer has %v to be written", asked, left)
	}
}
