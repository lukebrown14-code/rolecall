package screens

import (
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// labelLocation is a Contact field in the file and on the form.
const labelLocation = "Location"

// profileContactFields are the Contact form's fields, in the order the Contact table lists
// them (store.contactFields). Key is the field's name in the file.
var profileContactFields = []struct {
	key, name, id, label string
	kind                 inputKind
}{
	{profileContactName, fieldName, "profile-name", profileContactName, ""},
	{"Email", "email", "profile-email", "Email", kindEmail},
	{"Phone", "phone", "profile-phone", "Phone", ""},
	{labelLocation, "location", "profile-location", labelLocation, ""},
	{"LinkedIn", "linkedin", "profile-linkedin", "LinkedIn", ""},
	{"GitHub", "github", "profile-github", "GitHub", ""},
	{"Work rights", "work_rights", "profile-work-rights", "Work rights", ""},
}

// profileForm is one edit form: the Contact fields, or one section's Markdown.
type profileForm struct {
	Title, Action, Note string
	Fields              []field
	// Markdown draws the section's textarea, with Text in it, which may be empty: an empty
	// section is still written from here.
	Markdown bool
	Text     string
	// Rows is the textarea's height; 0 is the section form's.
	Rows    int
	Hidden  []hiddenField
	Actions dialogActions
}

// profileSectionForm is GET /profile/section?section=N: one section's Markdown.
func (a *app) profileSectionForm(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		index, ok := profileSectionIndex(q.URL.Query().Get(profileSectionParam))
		mp, err := a.workspace.ReadMasterProfile()
		if !ok || err != nil || !mp.Exists() {
			draw(w, t, "feedback", feedback{Message: profileGone})
			return
		}
		sections := store.ProfileSectionsOf(string(mp.Bytes()))
		if index >= len(sections) {
			draw(w, t, "feedback", feedback{Message: profileGone})
			return
		}
		draw(w, t, "profile-form", a.profileSectionFormView(index, sections[index].Heading, sections[index].Body, mp.Revision(), ""))
	}
}

// profileSectionFormView is the section edit form, with what was typed on a refusal.
func (a *app) profileSectionFormView(index int, heading, text, was, refusal string) profileForm {
	return profileForm{
		Title: "Edit " + heading, Action: a.addressOf(profileSectionFormPath, profileSectionParam, strconv.Itoa(index)),
		Note: profileEditNote, Markdown: true, Text: text,
		Hidden:  []hiddenField{{Name: profileWas, Value: was}},
		Actions: dialogActions{Commit: "Save section", Error: refusal},
	}
}

// saveProfileSection is POST /profile/section?section=N. A refusal draws the form again
// with what was typed.
func (a *app) saveProfileSection(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		index, ok := profileSectionIndex(q.URL.Query().Get(profileSectionParam))
		if !ok {
			draw(w, t, "feedback", feedback{Message: profileGone})
			return
		}
		text, was := q.PostFormValue("text"), q.PostFormValue(profileWas)
		heading := a.profileHeading(index)
		var writeErr error
		undo := a.undoLog.change(func() (string, undoFunc) {
			before, wrote, err := a.workspace.SetProfileSection(index, text, was)
			writeErr = err
			if err != nil {
				return "", nil
			}
			return "Profile · Section saved", a.profileUndo(before, wrote)
		})
		if writeErr != nil {
			draw(w, t, "profile-form", a.profileSectionFormView(index, heading, text, was, profileRefusal(writeErr)))
			return
		}
		message := "Section saved"
		if heading != "" {
			message = heading + " saved"
		}
		a.answerProfile(w, t, url.Values{profileSectionParam: {strconv.Itoa(index)}}, feedback{Message: message, Undo: undo})
	}
}

// profileHeading is a section's heading as written now, or "" when the file or index is
// gone.
func (a *app) profileHeading(index int) string {
	mp, err := a.workspace.ReadMasterProfile()
	if err != nil || !mp.Exists() {
		return ""
	}
	sections := store.ProfileSectionsOf(string(mp.Bytes()))
	if index < 0 || index >= len(sections) {
		return ""
	}
	return sections[index].Heading
}

// profileContactForm is GET /profile/contact: the Contact fields. With no master-profile.md
// the fields are empty and saving starts the Profile.
func (a *app) profileContactForm(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		mp, err := a.workspace.ReadMasterProfile()
		if err != nil {
			draw(w, t, "feedback", feedback{Message: profileGone})
			return
		}
		contact, _ := store.ContactFields(string(mp.Bytes()))
		draw(w, t, "profile-form", a.profileContactFormView(contact, mp.Revision(), ""))
	}
}

// profileContactFormView is the Contact edit form, with what was typed on a refusal.
func (a *app) profileContactFormView(contact map[string]string, was, refusal string) profileForm {
	form := profileForm{Title: "Edit Contact", Action: a.path(profileContactFormPath), Note: profileEditNote,
		Hidden:  []hiddenField{{Name: profileWas, Value: was}},
		Actions: dialogActions{Commit: "Save Contact", Error: refusal}}
	for _, f := range profileContactFields {
		form.Fields = append(form.Fields, field{
			ID: f.id, Name: f.name, Label: f.label, Value: contact[f.key], Kind: f.kind,
			Autofocus: f.key == profileContactName && refusal == "",
		})
	}
	return form
}

// saveProfileContact is POST /profile/contact. A refusal draws the form again with what was
// typed.
func (a *app) saveProfileContact(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		was := q.PostFormValue(profileWas)
		typed := map[string]string{}
		for _, f := range profileContactFields {
			typed[f.key] = q.PostFormValue(f.name)
		}
		if missing := profileContactRequired(typed); missing != "" {
			form := a.profileContactFormView(typed, was, "Enter a name and email address.")
			for i := range form.Fields {
				if form.Fields[i].Name == missing {
					form.Fields[i].Error = "Required."
				}
			}
			draw(w, t, "profile-form", form)
			return
		}
		if mp, err := a.workspace.ReadMasterProfile(); err == nil && !mp.Exists() {
			a.startProfile(w, t, typed, was)
			return
		}
		var writeErr error
		undo := a.undoLog.change(func() (string, undoFunc) {
			before, wrote, err := a.workspace.SetProfileContact(typed, was)
			writeErr = err
			if err != nil {
				return "", nil
			}
			return "Profile · Contact saved", a.profileUndo(before, wrote)
		})
		if writeErr != nil {
			draw(w, t, "profile-form", a.profileContactFormView(typed, was, profileRefusal(writeErr)))
			return
		}
		a.answerProfile(w, t, url.Values{}, feedback{Message: "Contact saved", Undo: undo})
	}
}

// startProfile writes the first master-profile.md from the Contact form: the Contact and
// every expected section under its heading with its how-to. Nothing existed, so there is
// nothing to undo to.
func (a *app) startProfile(w http.ResponseWriter, t *template.Template, typed map[string]string, was string) {
	if err := a.workspace.StartMasterProfile(typed); err != nil {
		draw(w, t, "profile-form", a.profileContactFormView(typed, was, profileRefusal(err)))
		return
	}
	a.answerProfile(w, t, url.Values{}, feedback{Message: "Profile started"})
}

// profileContactRequired names the first required Contact field that is empty, "" when
// both are there.
func profileContactRequired(contact map[string]string) string {
	if strings.TrimSpace(contact[profileContactName]) == "" {
		return fieldName
	}
	if strings.TrimSpace(contact["Email"]) == "" {
		return "email"
	}
	return ""
}

// profileUndo takes back a write to master-profile.md.
func (a *app) profileUndo(before []byte, wrote string) undoFunc {
	return func() (string, error) {
		if err := a.workspace.PutMasterProfileBack(before, wrote); err != nil {
			if errors.Is(err, store.ErrProfileChanged) {
				return "", lostUndo("Profile · Not undone · the file changed since.")
			}
			return "", errors.New("Profile · Not undone · " + a.problem(err))
		}
		return "", nil
	}
}

// profileRefusal is why a write to master-profile.md was refused, in words.
func profileRefusal(err error) string {
	switch {
	case errors.Is(err, store.ErrProfileChanged):
		return "profile/master-profile.md changed since you opened this. Check it, then try again. Your text is kept here."
	case errors.Is(err, store.ErrProfileSection):
		return "That Profile section is no longer there. Refresh the page and choose it again. Your text is kept here."
	case errors.Is(err, store.ErrLinked):
		return "profile/master-profile.md is a link, and rolecall writes only the Workspace's own file."
	case errors.Is(err, os.ErrNotExist):
		return "profile/master-profile.md is not there any more."
	}
	return "profile/master-profile.md could not be saved: " + store.DisplayText(err.Error()) + ". Your text is kept here."
}
