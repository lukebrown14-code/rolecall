package screens

import (
	"cmp"
	"errors"
	"html/template"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// The dialogs and small forms of a record that change its own details: people, notes, the ad's
// text, pay, Fit, Interest and the one date a record waits for.

const (
	personPath     = "/record/person"
	notePath       = "/record/note"
	notesPath      = "/record/notes"
	adPath         = "/record/ad"
	offerPayPath   = "/record/offer-pay"
	setFitPath     = "/record/fit"
	recordWhenPath = "/record/when"

	fieldPersonEmail = "email"
	fieldPersonURL   = "url"
	fieldPersonRole  = "role"
	fieldMain        = "main"
	fieldNote        = "note"
	fieldNotes       = "notes"
	fieldAdText      = "ad"
	fieldDay         = "day"
	fieldClock       = "time"
)

// one is an edit of a single meta.yml value.
func one(key tracker.FieldKey, value string) tracker.EditPlan {
	return tracker.EditPlan{Patch: tracker.EditPatch{Scalars: map[string]string{string(key): value}}}
}

// quietly refuses a change that has no dialog: the message is said on the page.
func quietly(w http.ResponseWriter, t *template.Template) func(string) {
	return func(why string) { draw(w, t, "feedback", feedback{Message: "Not saved. " + upperFirst(why)}) }
}

// ---- people

func (a *app) personForm(r *http.Request, now store.Application) (f recordForm, at int, ok bool) {
	id, at := a.id(now.Folder), -1
	var c store.Contact
	f = recordForm{Title: "Add a person at " + name(id, now), Actions: dialogActions{Commit: wordSave}}
	if row := r.Form.Get(paramRow); row != "" {
		n, err := strconv.Atoi(row)
		if err != nil || n < 0 || n >= len(now.Contacts) {
			return f, 0, false
		}
		at, c = n, now.Contacts[n]
		f.Title, f.Remove = "Edit "+cmp.Or(c.Name, c.Label()), "Remove"
		f.Action = a.dialogHref(personPath, id, paramRow, row)
	} else {
		f.Action = a.dialogHref(personPath, id)
	}
	f.Hidden = []hiddenField{{Name: fieldWas, Value: tracker.ContactsRevision(now.Contacts)}}
	f.Fields = []recordField{
		focused(textField("person-name", fieldName, "Name", c.Name)),
		optional(textField("person-role", fieldPersonRole, "Role", c.Role)),
		paired(optional(textField("person-email", fieldPersonEmail, "Email", c.Email))),
		paired(optional(textField("person-url", fieldPersonURL, "Link", c.URL))),
	}
	if at > 0 {
		f.Fields = append(f.Fields, recordField{field: field{ID: "person-main", Name: fieldMain, Label: "Make them the main contact"}, Check: true})
	}
	return f, at, true
}

func (a *app) personDialog(w http.ResponseWriter, r *http.Request, t *template.Template, now store.Application) {
	f, _, ok := a.personForm(r, now)
	if !ok {
		http.Error(w, gone, http.StatusNotFound)
		return
	}
	draw(w, t, recordFormName, f)
}

func (a *app) savePerson(w http.ResponseWriter, r *http.Request, t *template.Template, now store.Application) {
	f, at, ok := a.personForm(r, now)
	if !ok {
		http.Error(w, gone, http.StatusNotFound)
		return
	}
	f.fill(r.PostForm)
	again := func(field, why string) { f.refuse(field, why); draw(w, t, recordFormName, f) }
	value := func(name string) string { return strings.TrimSpace(r.PostForm.Get(name)) }
	c := store.Contact{Name: value(fieldName), Role: value(fieldPersonRole), Email: value(fieldPersonEmail), URL: value(fieldPersonURL)}
	remove := value(fieldRemove) != "" && at >= 0
	switch {
	case value(fieldWas) != tracker.ContactsRevision(now.Contacts):
		again("", "The people changed since you opened this. Check them, then save again.")
		return
	case remove:
	case c.Name == "":
		again(fieldName, "Add their name.")
		return
	case c.Email != "" && tracker.ValidEmail(c.Email) != nil:
		again(fieldPersonEmail, "That does not look like an email address.")
		return
	case c.URL != "" && webAddress(c.URL) == "":
		again(fieldPersonURL, "Start the link with https://.")
		return
	}
	people := slices.Clone(now.Contacts)
	company := name(a.id(now.Folder), now)
	label := "Added " + c.Name
	switch {
	case remove:
		label = "Removed " + cmp.Or(people[at].Name, people[at].Label())
		people = slices.Delete(people, at, at+1)
	case at < 0:
		people = append(people, c)
	default:
		label = "Edited " + c.Name
		people[at] = c
		if value(fieldMain) != "" {
			people = slices.Insert(slices.Delete(people, at, at+1), 0, c)
		}
	}
	a.recordSave(w, r, t, now, recordChange{message: label + " at " + company + ".", label: label}, refuseIn(w, t, f), func() (undoFunc, error) {
		return a.saveMeta(r, now, tracker.EditPlan{Patch: tracker.EditPatch{Contacts: &people}})
	})
}

// ---- notes

// noteForm is the box under the notes that adds one.
type noteForm struct {
	Action, Was, Value, Error string
	OOB                       bool
}

func (a *app) addNote(w http.ResponseWriter, r *http.Request, t *template.Template, now store.Application) {
	form := noteForm{Action: a.dialogHref(notePath, a.id(now.Folder)), Was: r.PostForm.Get(fieldWas), Value: r.PostForm.Get(fieldNote), OOB: true}
	refuse := func(why string) {
		form.Error = why
		draw(w, t, "note-form", form)
	}
	if strings.TrimSpace(form.Value) == "" {
		refuse("Write a note before saving.")
		return
	}
	a.recordSave(w, r, t, now, recordChange{message: "Note saved.", label: "Note added"}, func(string) {
		why := "notes.md could not be saved. Your note is kept here."
		if notes, err := a.workspace.ReadNotes(now.Folder); err == nil && notes.Revision() != form.Was {
			form.Was = notes.Revision()
			why = "notes.md changed since you opened this. Save again to add your note above the newer text."
		}
		refuse(why)
	}, func() (undoFunc, error) {
		before, wrote, err := a.workspace.AddNote(now.Folder, a.clock().Format(fullDate), form.Value, form.Was)
		return a.notesBack(now.Folder, before, wrote), err
	})
}

func (a *app) notesBack(folder string, before store.Notes, wrote string) undoFunc {
	return func() (string, error) {
		if err := a.workspace.PutNotesBack(folder, before, wrote); err != nil {
			return "", err
		}
		a.changedNow(a.id(folder))
		return "", nil
	}
}

func (a *app) notesForm(now store.Application, text, was string) recordForm {
	box := focused(boxField("notes-all", fieldNotes, "Notes", text))
	box.Rows, box.Hint = rowsLong, "Markdown. Kept as a file in your Workspace."
	id := a.id(now.Folder)
	return recordForm{Title: "Notes on " + name(id, now), Wide: true, Action: a.dialogHref(notesPath, id),
		Hidden: []hiddenField{{Name: fieldWas, Value: was}}, Fields: []recordField{box}, Actions: dialogActions{Commit: "Save notes"}}
}

func (a *app) notesDialog(w http.ResponseWriter, _ *http.Request, t *template.Template, now store.Application) {
	notes, err := a.workspace.ReadNotes(now.Folder)
	if err != nil {
		http.Error(w, "notes.md can’t be read. A link is not followed.", http.StatusConflict)
		return
	}
	draw(w, t, recordFormName, a.notesForm(now, notes.Text(), notes.Revision()))
}

func (a *app) saveNotes(w http.ResponseWriter, r *http.Request, t *template.Template, now store.Application) {
	text, was := strings.ReplaceAll(r.PostForm.Get(fieldNotes), "\r\n", "\n"), r.PostForm.Get(fieldWas)
	if text = strings.TrimRight(text, "\n"); text != "" {
		text += "\n"
	}
	f := a.notesForm(now, text, was)
	a.recordSave(w, r, t, now, recordChange{message: "Notes saved.", label: "Notes edited"}, refuseIn(w, t, f), func() (undoFunc, error) {
		before, err := a.workspace.ReadNotes(now.Folder)
		if err != nil {
			return nil, err
		}
		_, wrote, err := a.workspace.EditNotes(now.Folder, []byte(text), was, "Edited in Rolecall")
		return a.notesBack(now.Folder, before, wrote), err
	})
}

// ---- the ad, pay, Fit and Interest

func (a *app) keepAd(w http.ResponseWriter, r *http.Request, t *template.Template, now store.Application) {
	text := strings.TrimSpace(r.PostForm.Get(fieldAdText))
	refuse := quietly(w, t)
	switch {
	case text == "":
		refuse("paste the ad first.")
		return
	case now.JDHasText:
		refuse("an ad was saved here in the meantime. Use Edit to change it.")
		return
	}
	a.recordSave(w, r, t, now, recordChange{message: "Kept the text of the ad.", label: "Ad text kept"}, refuse, func() (undoFunc, error) {
		return a.saveMeta(r, now, tracker.EditPlan{Ad: &tracker.AdSave{Text: text, Completeness: adFull}})
	})
}

func (a *app) saveOfferPay(w http.ResponseWriter, r *http.Request, t *template.Template, now store.Application) {
	pay := strings.ReplaceAll(strings.TrimSpace(r.PostForm.Get(string(tracker.KeyOfferPay))), ",", "")
	if n, err := strconv.ParseFloat(pay, 64); err != nil || n <= 0 {
		quietly(w, t)("enter the pay as a number.")
		return
	}
	a.recordSave(w, r, t, now, recordChange{message: "Recorded what " + name(a.id(now.Folder), now) + " offered.", label: "Offered pay recorded"},
		quietly(w, t), func() (undoFunc, error) { return a.saveMeta(r, now, one(tracker.KeyOfferPay, pay)) })
}

// fitChoices are the Fits an Owner can set, in the words the page uses.
var fitChoices = []choice{{Label: "Not set"}, {Value: store.FitStrong, Label: string(store.RatingHigh)},
	{Value: store.FitGood, Label: string(store.RatingMedium)}, {Value: store.FitMarginal, Label: string(store.RatingLow)}}

// fitOptions are the Fits a dialog offers. An older record can hold Poor, which also reads as
// Low: it stays the Low offered there, so saving another field never changes it.
func fitOptions(now string) []choice {
	options := slices.Clone(fitChoices)
	if now == store.FitPoor {
		options[len(options)-1].Value = now
	}
	return options
}

func (a *app) saveFit(w http.ResponseWriter, r *http.Request, t *template.Template, now store.Application) {
	value := r.PostForm.Get(string(tracker.KeyFit))
	at := slices.IndexFunc(fitChoices, func(c choice) bool { return c.Value == value })
	if at < 0 {
		quietly(w, t)("choose a Fit.")
		return
	}
	label := "Fit set to " + fitChoices[at].Label
	if value == "" {
		label = "Fit cleared"
	}
	a.recordSave(w, r, t, now, recordChange{message: label + ".", label: label}, quietly(w, t),
		func() (undoFunc, error) { return a.saveMeta(r, now, one(tracker.KeyFit, value)) })
}

const (
	interestPath  = "/record/interest"
	fieldInterest = "owner_interest"
)

// interestView is the Owner's own Interest and what the AI client predicted.
type interestView struct {
	Action           string // "" when it cannot be changed here
	Owner, Predicted store.Rating
	Was              string // Owner as stored: a Rating prints "Unassessed" for none
	Options          []store.Rating
}

func (a *app) interest(r store.Application) interestView {
	v := interestView{Predicted: r.Assessment.PredictedInterest, Owner: r.OwnerInterest, Was: string(r.OwnerInterest)}
	if a.workspace.Imported() && !a.workspace.ArchivedApplication(r.Folder) {
		v.Action = a.dialogHref(interestPath, a.id(r.Folder))
		v.Options = []store.Rating{store.RatingHigh, store.RatingMedium, store.RatingLow}
	}
	return v
}

func (a *app) saveInterest(w http.ResponseWriter, r *http.Request, t *template.Template, now store.Application) {
	if !a.workspace.Imported() {
		http.NotFound(w, r)
		return
	}
	if !r.PostForm.Has(fieldInterest) || !r.PostForm.Has(fieldWas) {
		http.Error(w, "Invalid Interest form.", http.StatusBadRequest)
		return
	}
	to, was := store.Rating(r.PostForm.Get(fieldInterest)), store.Rating(r.PostForm.Get(fieldWas))
	label := "Interest set to " + string(to)
	if to == "" {
		label = "Interest cleared"
	}
	set := func(to, was store.Rating) error { return a.workspace.SetOwnerInterest(now.Folder, to, was) }
	a.recordSave(w, r, t, now, recordChange{message: label + ".", label: label}, quietly(w, t), func() (undoFunc, error) {
		return func() (string, error) {
			err := set(was, to)
			if errors.Is(err, store.ErrInterestChanged) {
				return "", lostUndo("Not undone. " + upperFirst(err.Error()))
			}
			return "", err
		}, set(to, was)
	})
}

// ---- the one date a record waits for

// whenForm asks when an offer needs its answer, or when to follow up instead of now.
func (a *app) whenForm(r *http.Request, now store.Application) (f recordForm, step store.NextStep) {
	id := a.id(now.Folder)
	company, purpose := name(id, now), r.Form.Get(paramFor)
	if now.NextStep != nil {
		step = *now.NextStep
	}
	f = recordForm{Title: "Remind you about " + company, Action: a.dialogHref(recordWhenPath, id, paramFor, purpose),
		Fields: []recordField{focused(dayField("when-day", fieldDay, "On", step.Day()))}, Actions: dialogActions{Commit: wordSave}}
	what := labelChase
	if purpose == forReply {
		f.Title, what = "When does "+company+" need your reply?", replyStep
		f.Fields = append(f.Fields, timeField("when-time", fieldClock, "Time", step.Time()))
	} else {
		f.Note = "No follow-up falls due before then."
	}
	if step.What == "" || purpose != forReply {
		step.What = what
	}
	f.Hidden = []hiddenField{{Name: fieldBooked, Value: bookedAt(now)}}
	return f, step
}

// bookedAt is the booked next step as a form carries it, to tell whether it changed since.
func bookedAt(a store.Application) string {
	if a.NextStep == nil {
		return ""
	}
	return seenStep(a.NextStep)
}

func (a *app) whenDialog(w http.ResponseWriter, r *http.Request, t *template.Template, now store.Application) {
	f, _ := a.whenForm(r, now)
	draw(w, t, recordFormName, f)
}

// replyStep is the next step that holds the day an offer needs its answer.
const replyStep = "Reply to the offer"

const dateMoved = "The date changed since you opened this. Check it, then save again."

func (a *app) saveWhen(w http.ResponseWriter, r *http.Request, t *template.Template, now store.Application) {
	f, step := a.whenForm(r, now)
	f.fill(r.PostForm)
	again := func(why string) { f.refuse(fieldDay, why); draw(w, t, recordFormName, f) }
	if r.PostForm.Get(fieldBooked) != bookedAt(now) {
		again(dateMoved)
		return
	}
	at, ok := a.readWhen(r.PostForm.Get(fieldDay), r.PostForm.Get(fieldClock))
	if !ok {
		again(notADate)
		return
	}
	step.At = at
	company := name(a.id(now.Folder), now)
	change := recordChange{message: "You will be reminded about " + company + " on " + a.dayWords(at) + ".", label: "Reminder set", said: "Reminder set for " + a.dayWords(at) + "."}
	if r.Form.Get(paramFor) == forReply {
		change = recordChange{message: company + " needs your reply by " + a.dayWords(at) + ".", label: "Reply date set", said: "Reply by " + a.dayWords(at) + "."}
	}
	a.recordSave(w, r, t, now, change, refuseIn(w, t, f), func() (undoFunc, error) {
		return a.saveMeta(r, now, tracker.EditPlan{Patch: tracker.EditPatch{NextStep: &tracker.NextStepChange{To: &step}}})
	})
}
