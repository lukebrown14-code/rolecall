package screens

import (
	"errors"
	"fmt"
	"net/http"

	configfile "github.com/lukebrown14-code/rolecall/internal/config"
)

// maxEditorRefusals is how many times in one run the window asks about an Editor command and
// gets no yes, before only the terminal command can approve one.
const maxEditorRefusals = 2

// approveEditor returns nil once the Owner has approved this exact Editor command, now or
// before. Only a native message or `rolecall approve-editor` can approve one: no page request
// answers the question or writes the approval. file is the one to open, for the Owner to open
// another way when an approval cannot be saved.
func (a *app) approveEditor(w http.ResponseWriter, r *http.Request, editor, file string) error {
	if a.machine == nil || a.machine.Path == "" {
		return errors.New("Could not locate Editor settings")
	}
	path := a.machine.Path
	if configfile.EditorApproved(path, editor) {
		return nil
	}
	s := a.server
	if !s.editorQuestion.TryLock() {
		return errors.New("An Editor question is already open")
	}
	defer s.editorQuestion.Unlock()
	prompt := configfile.EditorPrompt(editor)
	if !a.hasHost() || s.editorRefusals >= maxEditorRefusals {
		return errors.New("The Editor is not approved: " + prompt + ". If you chose this command yourself, run rolecall approve-editor in a terminal. If not, change the Editor in Settings")
	}
	answered := awaitOwner(w)
	defer answered()
	approved, err := a.host.ConfirmEditor(r.Context(), prompt)
	// A page can abandon its request before the Owner answers. That question counts too, so a
	// page cannot ask without end.
	if !approved && (err == nil || r.Context().Err() != nil) {
		s.editorRefusals++
	}
	if err != nil {
		return errors.New("Could not confirm the Editor command. Try again, or run rolecall approve-editor in a terminal")
	}
	if !approved {
		return errors.New("Opening the Editor was cancelled")
	}
	if err := configfile.ApproveEditor(path, editor); err != nil {
		return fmt.Errorf("%w The Editor did not start. Open %s in your editor", err, file)
	}
	return nil
}
