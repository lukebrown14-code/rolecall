package screens

import (
	"context"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// The small dialogs of a record share one form (templates/record/form.html) and one way to save:
// each change is made, recorded with its Undo and answered with the record redrawn.

const (
	kindDate inputKind = "date"
	kindTime inputKind = "time"

	fieldRevision = "revision"
	wordSave      = "Save"

	// The heights of the sizes of text box.
	rowsShort = 2
	rowsWords = 4
	rowsLong  = 14
)

// recordField is a control of a record dialog: a line, a select (Options), a text box (Rows) or
// a tick (Check). Pair puts it on half a line.
type recordField struct {
	field
	Options     []choice
	Rows        int
	Check, Pair bool
	Optional    bool
	// Clash asks for what else is booked on the day, as it is chosen.
	Clash string
}

// recordForm is a dialog that changes one thing about an Application.
type recordForm struct {
	Title, Action, Note string
	Wide                bool
	Hidden              []hiddenField
	Fields              []recordField
	Remove              string // the label of the button that takes the thing away
	Earlier             []string
	Actions             dialogActions
	Refused             bool // what was typed is still unsaved
}

// refuse puts an error on a field, which then takes the cursor.
func (f *recordForm) refuse(name, why string) {
	f.Refused, f.Actions.Error = true, why
	for i := range f.Fields {
		f.Fields[i].Autofocus = false
		if f.Fields[i].Name == name {
			f.Fields[i].Error, f.Actions.Error = why, ""
		}
	}
}

// fill puts back what was typed.
func (f *recordForm) fill(values url.Values) {
	for i := range f.Fields {
		if x := &f.Fields[i]; values.Has(x.Name) {
			x.Value = values.Get(x.Name)
		}
	}
}

// recordHandler reads the Application of a request first. post is set for a change.
type recordHandler func(w http.ResponseWriter, r *http.Request, t *template.Template, now store.Application)

func (a *app) recordRoutes(r router, t *template.Template) {
	both := func(path string, form, save recordHandler) {
		if form != nil {
			r.get(path, a.aboutRecord(t, form))
		}
		r.post(path, a.aboutRecord(t, save))
	}
	both(personPath, a.personDialog, a.savePerson)
	both(notesPath, a.notesDialog, a.saveNotes)
	both(notePath, nil, a.addNote)
	both(adPath, nil, a.keepAd)
	both(offerPayPath, nil, a.saveOfferPay)
	both(setFitPath, nil, a.saveFit)
	both(interestPath, nil, a.saveInterest)
	both(recordWhenPath, a.whenDialog, a.saveWhen)
	both(recordEventPath, a.eventDialog, a.saveEvent)
	both(eventOutcomePath, a.dateDialog(a.outcomeForm), a.saveOutcome)
	both(eventWhenPath, a.dateDialog(a.rescheduleForm), a.saveReschedule)
	both(practicePath, a.practiceDialog, a.savePractice)
	both(askPath, nil, a.saveAsk)
	r.get(clashPath, a.aboutRecord(t, a.clash))
}

// aboutRecord reads the Application a request is about, from its address or its form.
func (a *app) aboutRecord(t *template.Template, next recordHandler) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if err := r.ParseForm(); err != nil {
			http.Error(w, "That is too much text to save at once.", http.StatusRequestEntityTooLarge)
			return
		}
		now, ok := a.chosen(r.Form.Get(paramApp))
		if !ok {
			http.Error(w, gone, http.StatusNotFound)
			return
		}
		next(w, r, t, now)
	}
}

// recordChange is a change to a record in words.
type recordChange struct {
	message string // what happened, for the Owner
	label   string // what Undo takes back
	said    string // what Today's row says of it
}

// recordSave makes one change and answers with the page redrawn. write returns how to take it
// back. refuse answers a change that was not made.
func (a *app) recordSave(w http.ResponseWriter, r *http.Request, t *template.Template, now store.Application,
	change recordChange, refuse func(why string), write func() (undoFunc, error)) {
	before := a.viewing(r)
	id := a.id(now.Folder)
	company := name(id, now)
	var err error
	undo := a.undoLog.changeOf(undoTarget{edited: id}, func() (string, undoFunc) {
		var back undoFunc
		if back, err = write(); err != nil && !store.Made(err) {
			return "", nil
		}
		return company + " · " + change.label, back
	})
	if err != nil && !store.Made(err) {
		refuse(a.problem(err))
		return
	}
	a.changedNow(id)
	a.answerChange(w, t, before, feedback{Message: change.message + a.warning(err), Undo: undo, changed: id, said: change.said})
}

// refuseIn draws a dialog again with why it was not saved.
func refuseIn(w http.ResponseWriter, t *template.Template, f recordForm) func(string) {
	return func(why string) {
		f.Refused, f.Actions.Error = true, "Not saved. "+upperFirst(why)
		draw(w, t, recordFormName, f)
	}
}

const recordFormName = "record-form"

// saveMeta writes part of an Application's details, and returns how to take that back.
func (a *app) saveMeta(r *http.Request, now store.Application, plan tracker.EditPlan) (undoFunc, error) {
	wrote, err := a.session.SaveEdit(context.WithoutCancel(r.Context()), now.Folder, func(*store.Store) *tracker.EditPlan { return &plan })
	if !wrote {
		return nil, err
	}
	return a.sessionUndo(name(a.id(now.Folder), now)), err
}

// backwards takes several changes back, the last first.
func backwards(each ...undoFunc) undoFunc {
	return func() (string, error) {
		for i := len(each) - 1; i >= 0; i-- {
			if each[i] == nil {
				continue
			}
			if note, err := each[i](); err != nil {
				return note, err
			}
		}
		return "", nil
	}
}

// readWhen is a day and an optional time as typed. ok is false for one that is no date.
func (a *app) readWhen(date, clock string) (at string, ok bool) {
	date, clock = strings.TrimSpace(date), strings.TrimSpace(clock)
	if date == "" {
		return "", false
	}
	return tracker.ParseNextStepAt(strings.TrimSpace(date+" "+clock), a.clock())
}

func dayField(id, name, label, value string) recordField {
	return recordField{field: field{ID: id, Name: name, Label: label, Kind: kindDate, Value: value}, Pair: true}
}

func timeField(id, name, label, value string) recordField {
	return recordField{field: field{ID: id, Name: name, Label: label, Kind: kindTime, Value: value}, Pair: true, Optional: true}
}

func textField(id, name, label, value string) recordField {
	return recordField{field: field{ID: id, Name: name, Label: label, Value: value}}
}

func boxField(id, name, label, value string) recordField {
	return recordField{field: field{ID: id, Name: name, Label: label, Value: value}, Rows: rowsShort}
}

func optional(f recordField) recordField { f.Optional = true; return f }
func paired(f recordField) recordField   { f.Pair = true; return f }

func hinted(f recordField, hint string) recordField { f.Hint = hint; return f }

func focused(f recordField) recordField { f.Autofocus = true; return f }

const notADate = "Enter a real date."

// dayWords is a stored date and time in words for a message.
func (a *app) dayWords(at string) string {
	now := a.clock()
	step := store.NextStep{At: at}
	on, err := time.ParseInLocation(time.DateOnly, step.Day(), now.Location())
	if err != nil {
		return at
	}
	out := withDay(on, now)
	if clock := step.Time(); clock != "" {
		out += " at " + clock
	}
	return out
}
