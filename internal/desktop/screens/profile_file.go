package screens

import (
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"os"
	"slices"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// The Profile screen's file editor: a dialog with one textarea holding the whole of
// profile/projects.md, profile/writing-preferences.md or profile/phrasing-bank.md, which
// SCHEMA.md lets the Desktop app write. The file is named by its fixed name from the
// store's list and never by a path, so no other file can be reached from here. A save is
// refused when the file is not the one the dialog opened, and the text typed is kept.

// profileFileNote is the quiet line under the editor's title: the whole file is here, and the
// AI client reads it when it writes documents.
const profileFileNote = "This is the whole file. Your AI client reads it when it writes your documents; documents already built may no longer match it."

// profileFileRows is the editor's height, in lines.
const profileFileRows = 18

// profileFileName is the file the request names, when it is one the editor may write. The
// name is never echoed or joined to a path before it passes the store's list.
func profileFileName(q *http.Request) (string, bool) {
	name := q.URL.Query().Get(profileFileParam)
	return name, slices.Contains(store.EditableProfileFiles(), name)
}

// profileFileForm is GET /profile/file?file=NAME: the editor, holding the file as it is now
// and the revision it read. A file that cannot be edited exactly closes the dialog and says why.
func (a *app) profileFileForm(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		name, ok := profileFileName(q)
		if !ok {
			draw(w, t, "feedback", feedback{Message: profileGone})
			return
		}
		doc, err := a.workspace.ReadProfileFile(name)
		if err != nil {
			draw(w, t, "feedback", feedback{Message: profileFileRefusal(name, err, false)})
			return
		}
		text, err := doc.Text()
		if err != nil {
			draw(w, t, "feedback", feedback{Message: profileFileRefusal(name, err, false)})
			return
		}
		draw(w, t, "profile-form", a.profileFileFormView(name, text, doc.Revision(), doc.Exists(), ""))
	}
}

// profileFileFormView is the file editor, with what was typed on a refusal.
func (a *app) profileFileFormView(name, text, was string, exists bool, refusal string) profileForm {
	commit, title := "Save file", "Edit "+name
	if !exists {
		commit, title = "Create file", "Create "+name
	}
	return profileForm{
		Title: title, Action: a.profileHref(profileFileFormPath, profileFileParam, name),
		Note: profileFileNote, Markdown: true, Text: text, Rows: profileFileRows,
		Hidden:  []hiddenField{{Name: profileWas, Value: was}},
		Actions: dialogActions{Commit: commit, Error: refusal},
	}
}

// saveProfileFile is POST /profile/file?file=NAME. A refusal draws the editor again with what
// was typed; a save of the text the file already holds writes nothing and offers no Undo.
func (a *app) saveProfileFile(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		name, ok := profileFileName(q)
		if !ok {
			http.Error(w, profileGone, http.StatusNotFound)
			return
		}
		// A body too large to read is no text at all: saying so is better than saving "".
		if err := q.ParseForm(); err != nil || !q.PostForm.Has("text") {
			http.Error(w, "Not saved: rolecall could not read that text. Your text is still in the box; copy it before you close this.", http.StatusRequestEntityTooLarge)
			return
		}
		text, was := q.PostForm.Get("text"), q.PostForm.Get(profileWas)
		exists := was != ""
		var edit store.ProfileFileEdit
		var writeErr error
		undo := a.undoLog.change(func() (string, undoFunc) {
			edit, writeErr = a.workspace.WriteProfileFile(name, text, was)
			if writeErr != nil || !edit.Changed() {
				return "", nil
			}
			return "Profile · " + name + " saved", a.profileFileUndo(name, edit)
		})
		if writeErr != nil {
			draw(w, t, "profile-form", a.profileFileFormView(name, text, was, exists, profileFileRefusal(name, writeErr, true)))
			return
		}
		message := name + " saved"
		switch {
		case edit.Created():
			message = name + " created"
		case !edit.Changed():
			message = "No changes to " + name
		}
		a.answerProfile(w, t, url.Values{profileFileParam: {name}}, feedback{Message: message, Undo: undo})
	}
}

// profileFileUndo takes back a write to one of the files, to the exact bytes it replaced.
func (a *app) profileFileUndo(name string, edit store.ProfileFileEdit) undoFunc {
	return func() (string, error) {
		if err := a.workspace.PutProfileFileBack(name, edit); err != nil {
			if errors.Is(err, store.ErrProfileFileChanged) {
				return "", lostUndo("Profile · Not undone · " + profileDir + name + " changed since.")
			}
			return "", errors.New("Profile · Not undone · " + a.problem(err))
		}
		return "", nil
	}
}

// profileFileRefusal is why a Profile file was not opened or saved, in words, naming the
// file. kept says the text typed is still in the dialog.
func profileFileRefusal(name string, err error, kept bool) string {
	path, keep := profileDir+name, ""
	if kept {
		keep = " Your text is kept here."
	}
	switch {
	case errors.Is(err, store.ErrProfileFileChanged):
		return path + " changed since you opened this. Check it, then try again." + keep
	case errors.Is(err, store.ErrLinked):
		return path + " is a link, and rolecall writes only the Workspace's own file."
	case errors.Is(err, store.ErrProfileFileText):
		return path + " has to be plain UTF-8 text of 256 KiB or less to be edited here, so nothing was saved." + keep
	case errors.Is(err, store.ErrProfileFileEnding):
		return path + " mixes LF and CRLF line endings, which this editor cannot keep exactly. Make them all one kind in your own editor, then try again." + keep
	case errors.Is(err, store.ErrProfileFolder):
		return profileDir + " is not there, and rolecall does not make it, so " + path + " was not created." + keep
	case errors.Is(err, os.ErrNotExist):
		return path + " is not there any more."
	}
	return path + " could not be saved: " + store.DisplayText(err.Error()) + "." + keep
}
