package screens

import (
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"os"
	"slices"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/doctor"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// labelLocation is a Contact field in the file and on the form.
const labelLocation = "Location"

// profileGone is a part of the Profile that has gone since the page was drawn.
const profileGone = "That part of the Profile is no longer there. Refresh the page and choose it again."

// profileContactFields are the Contact form's fields, in the order the Contact table lists
// them (store.contactFields). Key is the field's name in the file.
var profileContactFields = []struct {
	key, name, id, label string
	kind                 inputKind
}{
	{profileContactName, fieldName, "profile-name", profileContactName, ""},
	{profileContactEmail, "email", "profile-email", profileContactEmail, kindEmail},
	{"Phone", "phone", "profile-phone", "Phone", ""},
	{labelLocation, "location", "profile-location", labelLocation, ""},
	{wordLinkedIn, sourceLinkedIn, "profile-linkedin", wordLinkedIn, ""},
	{"GitHub", "github", "profile-github", "GitHub", ""},
	{"Work rights", "work_rights", "profile-work-rights", "Work rights", ""},
}

// masterChange is one change to master-profile.md: the status line it answers on, what to
// call it, and the write.
type masterChange struct {
	id, label string
	write     func(revision string) (before []byte, wrote string, err error)
}

// changeMaster makes one change to master-profile.md as read, and records its Undo.
func (a *app) changeMaster(read *profileRead, c masterChange) (*undoAction, error) {
	var writeErr error
	undo := a.undoLog.changeOf(undoTarget{setting: c.id}, func() (string, undoFunc) {
		before, wrote, err := c.write(read.revision)
		writeErr = err
		if err != nil && !store.Made(err) || wrote == read.revision {
			return "", nil
		}
		return "Profile · " + c.label, a.profileUndo(before, wrote)
	})
	return undo, writeErr
}

// sectionWrite writes one section's Markdown, or adds the section when the Profile has none.
func (a *app) sectionWrite(read *profileRead, part profilePart, text string) func(string) ([]byte, string, error) {
	return func(revision string) ([]byte, string, error) {
		if at := slices.Index(read.keys, part.Heading); at >= 0 {
			return a.workspace.SetProfileSection(at, text, revision)
		}
		return a.workspace.AddProfileSection(part.Heading, text, revision)
	}
}

// sectionToWrite reads master-profile.md and the section a request names: one it has, or one
// the directory lists. The Contact has its own form.
func (a *app) sectionToWrite(q *http.Request) (*profileRead, profilePart, error) {
	read, key := &profileRead{}, q.URL.Query().Get(profileSectionParam)
	if err := a.readMaster(read); err != nil {
		return nil, profilePart{}, err
	}
	part := profilePartOf(read.groups(false), url.Values{profileSectionParam: {key}})
	if part.Heading != key || part.Name == profileHeadingContact || !read.headed() {
		return nil, profilePart{}, store.ErrProfileSection
	}
	return read, part, nil
}

// saveProfileSection is POST /profile/section?section=HEADING: one section's Markdown.
func (a *app) saveProfileSection(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		read, part, err := a.sectionToWrite(q)
		if err != nil {
			http.Error(w, profileRefusal(err), http.StatusNotFound)
			return
		}
		if !hasText(w, q) {
			return
		}
		at := url.Values{profileSectionParam: {part.Heading}}
		text, now := q.PostFormValue("text"), read.sectionText(slices.Index(read.keys, part.Heading))
		if overtaken(q, now) {
			refuseOvertaken(w, t, post{ID: part.id()}, now, now)
			return
		}
		if fingerprint(text) == fingerprint(now) {
			a.answerProfile(w, t, at, feedback{Message: "No changes to " + part.Name})
			return
		}
		undo, err := a.changeMaster(read, masterChange{id: part.id(), label: part.Name + " saved", write: a.sectionWrite(read, part, text)})
		if err != nil && !store.Made(err) {
			refuse(w, t, part.id(), errors.New(profileRefusal(err)))
			return
		}
		a.answerProfile(w, t, at, feedback{Message: part.Name + " saved" + a.warning(err), Undo: undo})
	}
}

// hasText reports a form that could be read and holds the text to save. A body too large to
// read is no text at all: saying so is better than saving "".
func hasText(w http.ResponseWriter, q *http.Request) bool {
	if err := q.ParseForm(); err == nil && q.PostForm.Has("text") {
		return true
	}
	http.Error(w, "Not saved: rolecall could not read that text. Your text is still in the box; copy it before you leave.", http.StatusRequestEntityTooLarge)
	return false
}

// profileContactPage is the Contact: its table, or its form. With no master-profile.md the
// form starts the Profile.
func (a *app) profileContactPage(page *profilePage, part profilePart, read *profileRead, editing bool) {
	page.Origin = profilePath
	if len(read.Missing) > 0 && read.Exists {
		page.Warning = profileContactWarning(read.Missing)
	}
	page.Edit = a.profileHref(part, profileEditParam, "1")
	switch {
	case editing:
		page.Warning = ""
		e := profileEditor{post: post{Action: a.path(profileContactFormPath)}, Was: fingerprint(contactValues(read.Contact)...)}
		for _, f := range profileContactFields {
			e.Fields = append(e.Fields, field{ID: f.id, Name: f.name, Label: f.label, Value: read.Contact[f.key], Kind: f.kind, Autofocus: f.key == profileContactName})
		}
		page.editor(a, part, e)
	case !read.Exists:
		page.Missing = &emptyState{
			Heading: "No Profile yet",
			Text:    "Add your name and email to start your Profile. You can add professional details later.",
			Primary: &emptyAction{Label: "Add contact details", Href: page.Edit},
			Actions: []link{{Label: "How to connect your AI client", Href: doctor.MCPDocsURL}},
		}
		page.Edit = ""
	default:
		page.Text = &profileText{Empty: "No Contact details yet. Use Edit to fill them in."}
		if at := slices.Index(read.keys, part.Heading); at >= 0 && len(read.Contact) > 0 {
			page.Text.HTML = proseOf(read.Sections[at].Body)
		}
		if !slices.ContainsFunc(read.Sections, func(s store.ProfileSection) bool {
			return s.Heading != profileHeadingContact && s.Body != ""
		}) {
			page.Text.Next = "The rest of your Profile is not written yet. Start with Experience or Summary, or ask your AI client to write it with you."
		}
	}
}

// contactValues are the Contact's fields in the order the form has them.
func contactValues(contact map[string]string) []string {
	var out []string
	for _, f := range profileContactFields {
		out = append(out, contact[f.key])
	}
	return out
}

// saveProfileContact is POST /profile/contact.
func (a *app) saveProfileContact(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		id := profileGroups[0].Parts[0].id()
		read := &profileRead{}
		if err := a.readMaster(read); err != nil {
			refuse(w, t, id, errors.New(profileRefusal(err)))
			return
		}
		read.Contact, _ = store.ContactFields(read.text)
		typed := map[string]string{}
		for _, f := range profileContactFields {
			typed[f.key] = q.PostFormValue(f.name)
		}
		for _, required := range []struct{ key, name, what string }{{profileContactName, fieldName, "name"}, {profileContactEmail, "email", "email address"}} {
			if strings.TrimSpace(typed[required.key]) == "" {
				refuse(w, t, id, fieldError{required.name, "enter your " + required.what})
				return
			}
		}
		if now := contactValues(read.Contact); overtaken(q, now...) {
			refuseOvertaken(w, t, post{ID: id}, contactWords(read.Contact), now...)
			return
		}
		if !read.Exists {
			// Nothing existed, so there is nothing to undo to.
			err := a.workspace.StartMasterProfile(typed)
			if err != nil && !store.Made(err) {
				refuse(w, t, id, errors.New(profileRefusal(err)))
				return
			}
			a.answerProfile(w, t, url.Values{}, feedback{Message: "Profile started" + a.warning(err)})
			return
		}
		undo, err := a.changeMaster(read, masterChange{id: id, label: "Contact saved", write: func(revision string) ([]byte, string, error) {
			return a.workspace.SetProfileContact(typed, revision)
		}})
		if err != nil && !store.Made(err) {
			refuse(w, t, id, errors.New(profileRefusal(err)))
			return
		}
		a.answerProfile(w, t, url.Values{}, feedback{Message: "Contact saved" + a.warning(err), Undo: undo})
	}
}

// contactWords is the Contact as a conflict note shows it.
func contactWords(contact map[string]string) string {
	var out []string
	for _, f := range profileContactFields {
		if v := contact[f.key]; v != "" {
			out = append(out, f.label+": "+v)
		}
	}
	return strings.Join(out, "\n")
}

// profileContactWarning names the required Contact fields that are missing, so the Owner
// can fix them before a build fails.
func profileContactWarning(missing []string) string {
	if len(missing) == 1 {
		return "Contact is missing " + missing[0] + ". Builds will fail until it is added."
	}
	return "Contact is missing " + strings.Join(missing, " and ") + ". Builds will fail until they are added."
}

// profileUndo takes back a write to master-profile.md.
func (a *app) profileUndo(before []byte, wrote string) undoFunc {
	return func() (string, error) {
		err := a.workspace.PutMasterProfileBack(before, wrote)
		switch {
		case err == nil, store.Made(err):
			return "", err
		case errors.Is(err, store.ErrProfileChanged):
			return "", lostUndo("Profile · Not undone · the file changed since.")
		}
		return "", errors.New("Profile · Not undone · " + a.problem(err))
	}
}

// profileRefusal is why a write to master-profile.md was refused, in words.
func profileRefusal(err error) string {
	switch {
	case errors.Is(err, store.ErrProfileChanged):
		return "Your Profile changed while this was saving. Try again"
	case errors.Is(err, store.ErrProfileSection):
		return profileGone
	case errors.Is(err, store.ErrLinked):
		return "profile/master-profile.md is a link, and rolecall writes only the Workspace's own file"
	case errors.Is(err, os.ErrNotExist):
		return "profile/master-profile.md is not there any more"
	}
	return "profile/master-profile.md could not be saved: " + store.DisplayText(err.Error())
}
