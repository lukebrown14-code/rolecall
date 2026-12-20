package screens

import (
	"errors"
	"html/template"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// The attachment belongs to the rail. Leave the selected Profile view and
// any open editor in place when the general CV changes.
func (a *app) answerProfileCV(w http.ResponseWriter, t *template.Template, fb feedback) {
	draw(w, t, "profile-rail", &profilePage{OOB: true, Rail: a.profileRail()})
	draw(w, t, "feedback", fb)
}

// profileCVAttach is POST /profile/cv/attach: it keeps a copy of the one file sent as the
// general CV, in place of the one there.
func (a *app) profileCVAttach(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		was := q.URL.Query().Get(profileWas)
		filename, part, err := uploadedFile(q)
		var undo *undoAction
		if err == nil {
			undo = a.undoLog.change(func() (string, undoFunc) {
				_, err = a.session.Attach(store.CVSlot(), filename, part, was)
				if err != nil {
					return "", nil
				}
				return "General CV · attached", a.profileSessionUndo("the general CV")
			})
		}
		if err != nil {
			draw(w, t, "feedback", feedback{Message: "Not attached: " + refusedFile(err) + "."})
			return
		}
		message := "General CV attached"
		if was != "" {
			message = "General CV replaced"
		}
		a.answerProfileCV(w, t, feedback{Message: message, Undo: undo})
	}
}

// profileCVRemoveDialog is GET /profile/cv/remove?was=: the question before the copy goes.
func (a *app) profileCVRemoveDialog(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		v, ok := a.profileCVRemoving(q)
		if !ok {
			http.Error(w, gone, http.StatusNotFound)
			return
		}
		draw(w, t, "profile-cv-remove", v)
	}
}

// profileCVRemove is POST /profile/cv/remove: it deletes the Workspace's copy.
func (a *app) profileCVRemove(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		v, ok := a.profileCVRemoving(q)
		if !ok {
			http.Error(w, gone, http.StatusNotFound)
			return
		}
		was := q.URL.Query().Get(profileWas)
		var removeErr error
		undo := a.undoLog.change(func() (string, undoFunc) {
			removeErr = a.session.RemoveAttached(store.CVSlot(), was)
			if removeErr != nil {
				return "", nil
			}
			return "General CV · removed", a.profileSessionUndo("the general CV")
		})
		if removeErr != nil {
			if errors.Is(removeErr, store.ErrAttachedChanged) || errors.Is(removeErr, os.ErrNotExist) {
				removeErr = store.ErrAttachedChanged
			}
			v.Actions.Error = "Not removed: " + refusedFile(removeErr) + "."
			draw(w, t, "profile-cv-remove", v)
			return
		}
		a.answerProfileCV(w, t, feedback{Message: "General CV removed", Undo: undo})
	}
}

// profileCVRemoving is the remove question, or false when there is nothing to remove.
func (a *app) profileCVRemoving(q *http.Request) (removeView, bool) {
	held, err := a.workspace.Attached(store.CVSlot())
	if err != nil || held == nil {
		return removeView{}, false
	}
	text := held.Name + " will be detached from your Profile. Your original file stays on this device."
	return removeView{Title: "Remove general CV?", Text: text,
		Action:  a.profileHref(profileCVRemovePath, profileWas, q.URL.Query().Get(profileWas)),
		Actions: dialogActions{Commit: "Remove file"}}, true
}

// profileSessionUndo takes back the Session's last change to the general CV.
func (a *app) profileSessionUndo(who string) undoFunc {
	var moved error
	return func() (string, error) {
		if moved != nil {
			return "", moved
		}
		res, err := a.session.Undo()
		if err != nil {
			return "", errors.New(who + " · rolecall could not put the file back")
		}
		for _, u := range res.Items {
			if u.Changed || u.Gone {
				moved = lostUndo(who + " · Not undone · the file changed since.")
				return "", moved
			}
		}
		return "", nil
	}
}

// openProfileCVDownload resolves one downloadable CV file from the request query:
// kind=attached for the general CV attachment, or kind=pdf for a CV's built PDF.
func (a *app) openProfileCVDownload(q *http.Request) (downloadSource, bool) {
	query := q.URL.Query()
	var (
		src downloadSource
		err = os.ErrNotExist
	)
	switch query.Get("kind") {
	case kindAttached:
		var held *store.Attached
		if f, h, openErr := a.workspace.OpenAttached(store.CVSlot()); openErr == nil {
			held = h
			src, err = downloadSource{file: f, name: held.Name, at: held.At}, nil
		} else {
			err = openErr
		}
	case kindPDF:
		if cv := profileCVNamed(a.workspaceCVs(), query.Get(profileCVParam)); cv != nil {
			f, name, at, openErr := a.workspace.OpenCVPDF(*cv)
			src, err = downloadSource{file: f, name: name, at: at}, openErr
		}
	}
	if err != nil || src.file == nil {
		return downloadSource{}, false
	}
	return src, true
}

// profileCVDownload is GET /profile/cv/download: it hands out one file as a file, never as
// a page. kind=attached is the Owner's own copy; kind=pdf names a CV's built PDF.
func (a *app) profileCVDownload(w http.ResponseWriter, q *http.Request) {
	src, ok := a.openProfileCVDownload(q)
	if !ok {
		http.Error(w, gone, http.StatusNotFound)
		return
	}
	serveAttachment(w, q, src)
}

// workspaceCVs is the Workspace's CVs, or none when they cannot be read.
func (a *app) workspaceCVs() []store.CV {
	cvs, err := a.workspace.CVs()
	if err != nil {
		return nil
	}
	return cvs
}

// profileCVRead is GET /profile/cv/read: the general CV's attached file as text, when it
// is a kind the app can show.
func (a *app) profileCVRead(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		held, err := a.workspace.Attached(store.CVSlot())
		if err != nil || held == nil || !readable(held.Name) {
			http.Error(w, gone, http.StatusNotFound)
			return
		}
		text, _, err := a.workspace.ReadAttachedText(store.CVSlot())
		if err != nil {
			http.Error(w, gone, http.StatusNotFound)
			return
		}
		v := readerView{Title: held.Name}
		if strings.EqualFold(filepath.Ext(held.Name), ".txt") {
			v.Plain = string(text)
		} else {
			v.Doc = document{HTML: prose(text)}
		}
		draw(w, t, "profile-read", v)
	}
}
