package screens

import (
	"cmp"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// The Profile screen's file pages: the whole of profile/projects.md,
// profile/writing-preferences.md or profile/phrasing-bank.md in one editor, which SCHEMA.md
// lets the Desktop app write. The file is named by its fixed name from the store's list and
// never by a path, so no other file can be reached from here.

// profileFileNote is the quiet line over the editor: the whole file is here, and the AI
// client reads it when it writes documents.
const profileFileNote = "This is the whole file. Your AI client reads it when it writes your documents; documents already built may no longer match it."

// profileNoFile stands for the revision of a file that is not there.
const profileNoFile = "none"

func fileRevision(doc store.ProfileDoc) string {
	if !doc.Exists() {
		return profileNoFile
	}
	return doc.Revision()
}

// profileFilePage is one of the files: its text, or its editor. A file that cannot be edited
// exactly says why instead of opening.
func (a *app) profileFilePage(page *profilePage, part profilePart, editing bool) {
	page.Origin = profileDir + part.File
	doc, err := a.workspace.ReadProfileFile(part.File)
	text := ""
	if err == nil {
		text, err = doc.Text()
	}
	if err != nil && editing {
		page.Warning = profileFileRefusal(part.File, err)
	}
	if editing && err == nil {
		page.editor(a, part, profileEditor{Label: part.Name, Markdown: true, Text: text, Note: profileFileNote, Was: fileRevision(doc),
			post: post{Action: a.addressOf(profileFileFormPath, profileFileParam, part.File)}})
		return
	}
	page.Edit = a.profileHref(part, profileEditParam, "1")
	page.Text = &profileText{HTML: proseOf(store.DocumentText(string(doc.Bytes()))), Empty: profileEmptyHint}
	if !doc.Exists() {
		page.EditLabel, page.Text.Empty = "Create", "This file is not there yet. Use Create to write it."
	}
}

// saveProfileFile is POST /profile/file?file=NAME. A save of the text the file already holds
// writes nothing and offers no Undo.
func (a *app) saveProfileFile(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		// The name is never echoed or joined to a path before it passes the store's list.
		name := q.URL.Query().Get(profileFileParam)
		if !slices.Contains(store.EditableProfileFiles(), name) {
			http.Error(w, profileGone, http.StatusNotFound)
			return
		}
		if !hasText(w, q) {
			return
		}
		part := profilePartOf(profileGroups, url.Values{profileFileParam: {name}})
		doc, err := a.workspace.ReadProfileFile(name)
		if err != nil {
			refuse(w, t, part.id(), errors.New(profileFileRefusal(name, err)))
			return
		}
		if now := fileRevision(doc); q.PostForm.Get(profileWas) != now && q.PostForm.Get(fieldOver) != now {
			draw(w, t, "setting-refused", refusal{ID: part.id(), Form: "f-" + part.id(), Now: cmp.Or(strings.TrimSpace(store.DocumentText(string(doc.Bytes()))), "empty"), Over: now})
			return
		}
		var edit store.ProfileFileEdit
		undo := a.undoLog.changeOf(undoTarget{setting: part.id()}, func() (string, undoFunc) {
			edit, err = a.workspace.WriteProfileFile(name, q.PostForm.Get("text"), doc.Revision())
			if err != nil && !store.Made(err) || !edit.Changed() {
				return "", nil
			}
			return "Profile · " + part.Name + " saved", a.profileFileUndo(name, edit)
		})
		if err != nil && !store.Made(err) {
			refuse(w, t, part.id(), errors.New(profileFileRefusal(name, err)))
			return
		}
		message := part.Name + " saved"
		if !edit.Changed() {
			message = "No changes to " + part.Name
		}
		a.answerProfile(w, t, url.Values{profileFileParam: {name}}, feedback{Message: message + a.warning(err), Undo: undo})
	}
}

// profileFileUndo takes back a write to one of the files, to the exact bytes it replaced.
func (a *app) profileFileUndo(name string, edit store.ProfileFileEdit) undoFunc {
	return func() (string, error) {
		err := a.workspace.PutProfileFileBack(name, edit)
		switch {
		case err == nil, store.Made(err):
			return "", err
		case errors.Is(err, store.ErrProfileFileChanged):
			return "", lostUndo("Profile · Not undone · " + profileDir + name + " changed since.")
		}
		return "", errors.New("Profile · Not undone · " + a.problem(err))
	}
}

// profileFileRefusal is why a Profile file was not opened or saved, in words, naming the
// file.
func profileFileRefusal(name string, err error) string {
	path := profileDir + name
	switch {
	case errors.Is(err, store.ErrProfileFileChanged):
		return path + " changed while this was saving. Try again"
	case errors.Is(err, store.ErrLinked):
		return path + " is a link, and rolecall writes only the Workspace's own file"
	case errors.Is(err, store.ErrProfileFileText):
		return path + " has to be plain UTF-8 text of 256 KiB or less to be edited here, so nothing was saved"
	case errors.Is(err, store.ErrProfileFileEnding):
		return path + " mixes LF and CRLF line endings, which this editor cannot keep exactly. Make them all one kind in your own editor, then try again"
	case errors.Is(err, os.ErrNotExist):
		return path + " is not there any more"
	}
	return path + " could not be saved: " + store.DisplayText(err.Error())
}
