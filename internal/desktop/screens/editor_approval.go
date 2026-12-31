package screens

import (
	"context"
	"errors"
	"net/http"
	"time"

	configfile "github.com/lukebrown14-code/rolecall/internal/config"
)

// Only a native host with a private reply channel can answer this question.
type editorConfirmer interface {
	ConfirmEditor(context.Context, string) (bool, error)
}

func (a *app) approveEditor(w http.ResponseWriter, r *http.Request, editor string) error {
	if a.machine == nil || a.machine.Path == "" {
		return errors.New("Could not locate Editor settings")
	}
	path := a.machine.Path
	if configfile.EditorApproved(path, editor) {
		return nil
	}
	host, ok := a.host.(editorConfirmer)
	if !ok {
		return errors.New("Run rolecall approve-editor in a terminal, then try again")
	}
	conn := http.NewResponseController(w)
	_ = conn.SetWriteDeadline(time.Time{})
	defer func() { _ = conn.SetWriteDeadline(time.Now().Add(a.server.cfg.writeTimeout)) }()
	approved, err := host.ConfirmEditor(r.Context(), configfile.EditorPrompt(editor))
	if err != nil {
		return errors.New("Could not confirm the Editor command. Try again")
	}
	if !approved {
		return errors.New("Opening the Editor was cancelled")
	}
	if err := configfile.ApproveEditor(path, editor); err != nil {
		return errors.New("Could not save Editor approval. The Editor did not start")
	}
	return nil
}
