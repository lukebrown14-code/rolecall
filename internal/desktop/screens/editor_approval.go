package screens

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	configfile "github.com/lukebrown14-code/rolecall/internal/config"
)

// Only a native host with a private reply channel can answer this question.
type editorConfirmer interface {
	ConfirmEditor(context.Context, string, string) (bool, error)
}

func (a *app) approveEditor(w http.ResponseWriter, r *http.Request, editor, file string) (exposed, err error) {
	if a.machine == nil || a.machine.Path == "" {
		return nil, errors.New("Could not locate Editor settings")
	}
	path := a.machine.Path
	if configfile.EditorApproved(path, editor) {
		return nil, nil
	}
	host, ok := a.host.(editorConfirmer)
	s := a.server
	if !s.editorQuestion.TryLock() {
		return nil, errors.New("An Editor question is already open")
	}
	defer s.editorQuestion.Unlock()
	const limit = 2
	prompt := configfile.EditorPrompt(editor)
	if !ok || s.editorRefusals >= limit {
		return nil, errors.New("The Editor is not approved: " + prompt + ". If you chose this command yourself, run rolecall approve-editor in a terminal. If not, change the Editor in Settings")
	}
	conn := http.NewResponseController(w)
	_ = conn.SetWriteDeadline(time.Time{})
	defer func() { _ = conn.SetWriteDeadline(time.Now().Add(a.server.cfg.writeTimeout)) }()
	approved, err := host.ConfirmEditor(r.Context(), prompt, desktopRequestID(r))
	// A page can abandon its POST before the Owner answers. Count that
	// unanswered question too, so cancellation cannot bypass the limit.
	if !approved && (err == nil || r.Context().Err() != nil) {
		s.editorRefusals++
	}
	if err != nil {
		return nil, errors.New("Could not confirm the Editor command. Try again, or run rolecall approve-editor in a terminal")
	}
	if !approved {
		return nil, errors.New("Opening the Editor was cancelled")
	}
	exposed, err = configfile.ApproveEditor(path, editor)
	if err != nil {
		return nil, fmt.Errorf("%w The Editor did not start. Open %s in your editor", err, file)
	}
	return exposed, nil
}
