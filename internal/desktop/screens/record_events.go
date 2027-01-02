package screens

import (
	"cmp"
	"errors"
	"html/template"
	"io"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/schedule"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// The dialogs about one date of a record: add or edit it, move it, and record how it went.
//
// A date is an event, which Rolecall keeps every version of. An older record, or one an AI client
// wrote, can have a next step and no event; those dialogs then work on the next step, and make
// its event when there is more to keep than a day. Where both hold the same appointment, one
// change moves both.

const (
	recordEventPath  = "/record/event"
	eventOutcomePath = "/record/event/outcome"
	eventWhenPath    = "/record/event/when"
	clashPath        = "/record/event/clash"

	eventInterview  = "interview"
	eventAssessment = "assessment"
	eventOther      = "other"

	fieldTitle     = "title"
	fieldPlace     = "place"
	fieldContacts  = "contacts"
	fieldDeadline  = "deadline"
	fieldOutcome   = "outcome"
	fieldAfter     = "next_step"
	fieldAfterDate = "by"

	tellThem = "Rolecall only records the date. Tell them yourself."
)

// recordEvent is the date a request is about: a saved event, or the next step standing in for
// one. ID is zero for a date with no event yet.
type recordEvent struct {
	store.ApplicationEvent
	Ref  string
	step *store.NextStep // the next step that holds the same appointment, or nil
}

func eventKey(e *store.ApplicationEvent) string {
	if e == nil {
		return nextEvent
	}
	return strconv.FormatInt(e.ID, 10)
}

func revisionOf(e *store.ApplicationEvent) string {
	if e == nil {
		return "0"
	}
	return strconv.FormatInt(e.Revision, 10)
}

// at is the day the event is for: its own, or the deadline of work with no time set.
func (e recordEvent) at() string { return cmp.Or(e.At, e.Deadline) }

// mirrors reports that the next step holds the same appointment as at.
func mirrors(step *store.NextStep, at string) bool {
	if step == nil || at == "" {
		return false
	}
	when := store.NextStep{At: at}
	return step.Day() == when.Day() && (step.Time() == when.Time() || step.Time() == "")
}

// eventOf finds the date an address names. ok is false for one that is not there.
func (a *app) eventOf(r *http.Request, now store.Application) (e recordEvent, ok bool) {
	ref := r.Form.Get(paramEvent)
	if ref == nextEvent {
		if now.NextStep == nil {
			return e, false
		}
		e.Ref, e.step = ref, now.NextStep
		e.Kind, e.Title, e.At = eventOther, cmp.Or(now.NextStep.What, stepName(now.Status)), now.NextStep.At
		if now.Status == store.StatusInterviewing && now.NextStep.Time() != "" {
			e.Kind = eventInterview
		}
		return e, true
	}
	id, err := strconv.ParseInt(ref, 10, 64)
	if err != nil {
		return e, false
	}
	events, err := a.workspace.ApplicationEvents(a.id(now.Folder))
	if err != nil {
		return e, false
	}
	i := slices.IndexFunc(events, func(x store.ApplicationEvent) bool { return x.ID == id })
	if i < 0 || events[i].TakenBack() {
		return e, false
	}
	e.ApplicationEvent, e.Ref = events[i], ref
	// An offer's next step is the day it needs an answer, whatever else falls on it.
	if now.Status != store.StatusOffer && mirrors(now.NextStep, e.at()) {
		e.step = now.NextStep
	}
	return e, true
}

// eventTarget is eventOf for a handler: it answers for a date that is not there.
func (a *app) eventTarget(w http.ResponseWriter, r *http.Request, now store.Application) (recordEvent, bool) {
	if !a.workspace.Imported() || a.workspace.ArchivedApplication(now.Folder) {
		http.Error(w, gone, http.StatusNotFound)
		return recordEvent{}, false
	}
	if r.Form.Get(paramEvent) == "" {
		return recordEvent{}, true
	}
	e, ok := a.eventOf(r, now)
	if !ok {
		http.Error(w, gone, http.StatusNotFound)
	}
	return e, ok
}

// seen are the fields that say which version a form was opened on.
func (e recordEvent) seen(now store.Application) []hiddenField {
	return []hiddenField{{Name: fieldRevision, Value: strconv.FormatInt(e.Revision, 10)}, {Name: fieldBooked, Value: bookedAt(now)}}
}

const eventMoved = "This date changed since you opened it. Close this and open it again."

// stale reports that the date changed since the form was drawn.
func (e recordEvent) stale(r *http.Request, now store.Application) bool {
	return r.PostForm.Get(fieldRevision) != strconv.FormatInt(e.Revision, 10) ||
		r.PostForm.Has(fieldBooked) && r.PostForm.Get(fieldBooked) != bookedAt(now)
}

// saveEventAs writes the event's details, and the next step when step is not nil. The Undo
// takes both back: events are only ever added to, so an old version is saved again on top, and
// a new event is marked as added by mistake.
func (a *app) saveEventAs(r *http.Request, now store.Application, e recordEvent, details store.EventDetails, step *tracker.NextStepChange) (undoFunc, error) {
	id, was := a.id(now.Folder), e.EventDetails
	saved, err := a.workspace.SaveApplicationEvent(id, e.ID, e.Revision, details)
	if err != nil && !store.Made(err) {
		return nil, err
	}
	back := func() (string, error) {
		old := was
		if e.ID == 0 {
			old = saved.EventDetails
			old.Outcome = store.EventTakenBack
		}
		_, err := a.workspace.SaveApplicationEvent(id, saved.ID, saved.Revision, old)
		if errors.Is(err, store.ErrApplicationEventConflict) {
			return "", lostUndo("Not undone. The date was changed again since.")
		}
		a.changedNow(id)
		return "", err
	}
	if step == nil {
		return back, err
	}
	stepBack, stepErr := a.saveMeta(r, now, tracker.EditPlan{Patch: tracker.EditPatch{NextStep: step}})
	return backwards(back, stepBack), cmp.Or(stepErr, err)
}

// ---- add or edit

func (a *app) eventForm(r *http.Request, now store.Application, e recordEvent) recordForm {
	id := a.id(now.Folder)
	company, d := name(id, now), e.EventDetails
	when, due := store.NextStep{At: d.At}, store.NextStep{At: d.Deadline}
	f := recordForm{Title: "Add a date for " + company, Wide: true, Action: a.dialogHref(recordEventPath, id), Hidden: e.seen(now),
		Actions: dialogActions{Commit: "Add it"}}
	if e.Ref != "" {
		f.Title, f.Remove, f.Actions.Commit = "Edit "+d.Title, "Remove this date", wordSave
		f.Action = a.dialogHref(recordEventPath, id, paramEvent, e.Ref)
	}
	kind := textField("event-kind", fieldKind, "Kind", cmp.Or(d.Kind, eventInterview))
	kind.Options = []choice{{Value: eventInterview, Label: labelInterview}, {Value: eventAssessment, Label: labelAssessment}, {Value: eventOther, Label: "Other date"}}
	day := dayField("event-day", fieldDay, "Day", when.Day())
	day.Clash = a.dialogHref(clashPath, id, paramEvent, e.Ref)
	f.Fields = []recordField{paired(kind), paired(focused(textField("event-title", fieldTitle, "What it is", d.Title))), day,
		timeField("event-time", fieldClock, "Time", when.Time()),
		optional(textField("event-place", fieldPlace, "Place or link", d.Place)),
		optional(boxField("event-contacts", fieldContacts, "Who is there", d.Contacts)),
		optional(dayField("event-deadline", fieldDeadline, "Work due", due.Day())),
		paired(optional(textField("event-deadline-time", "deadline_time", "Due at", due.Time()))),
		optional(boxField("event-notes", fieldNotes, "Notes", d.Notes))}
	f.Fields[7].Kind = kindTime
	if e.at() != "" && (d.Outcome != "" || !schedule.OpenStatus(now.Status) || (store.NextStep{At: e.at()}).Day() < a.clock().Format(time.DateOnly)) {
		f.Fields = append(f.Fields, optional(boxField("event-outcome", fieldOutcome, "How it went", d.Outcome)),
			optional(textField("event-after", fieldAfter, "What happens next", d.NextStep)))
	}
	for _, old := range e.History {
		line := old.Title
		if old.At != "" {
			line += ", " + a.dayWords(old.At)
		}
		if old.Outcome != "" {
			line += ". " + old.Outcome
		}
		f.Earlier = append(f.Earlier, line)
	}
	return f
}

func (a *app) eventDialog(w http.ResponseWriter, r *http.Request, t *template.Template, now store.Application) {
	if e, ok := a.eventTarget(w, r, now); ok {
		draw(w, t, recordFormName, a.eventForm(r, now, e))
	}
}

func (a *app) saveEvent(w http.ResponseWriter, r *http.Request, t *template.Template, now store.Application) {
	e, ok := a.eventTarget(w, r, now)
	if !ok {
		return
	}
	f := a.eventForm(r, now, e)
	f.fill(r.PostForm)
	again := func(field, why string) { f.refuse(field, why); draw(w, t, recordFormName, f) }
	value := func(name string) string { return strings.TrimSpace(r.PostForm.Get(name)) }
	if e.stale(r, now) {
		again("", eventMoved)
		return
	}
	if value(fieldRemove) != "" && e.Ref != "" {
		a.removeEvent(w, r, t, now, e, f)
		return
	}
	d := e.EventDetails
	d.Kind, d.Title, d.Place, d.Contacts, d.Notes = value(fieldKind), value(fieldTitle), value(fieldPlace), value(fieldContacts), value(fieldNotes)
	if r.PostForm.Has(fieldOutcome) {
		d.Outcome, d.NextStep = value(fieldOutcome), value(fieldAfter)
	}
	if d.Title == "" {
		again(fieldTitle, "Say what it is.")
		return
	}
	d.At, d.Deadline = "", ""
	if value(fieldDay) != "" {
		if d.At, ok = a.readWhen(value(fieldDay), value(fieldClock)); !ok {
			again(fieldDay, notADate)
			return
		}
	}
	if value(fieldDeadline) != "" {
		if d.Deadline, ok = a.readWhen(value(fieldDeadline), value("deadline_time")); !ok {
			again(fieldDeadline, notADate)
			return
		}
	}
	at := cmp.Or(d.At, d.Deadline)
	if at == "" {
		again(fieldDay, "Choose the day.")
		return
	}
	label := "Added " + d.Title
	if e.ID != 0 || e.Ref != "" {
		label = "Edited " + d.Title
	}
	a.recordSave(w, r, t, now, recordChange{message: label + ", " + a.dayWords(at) + ".", label: label, said: "Date changed."},
		refuseIn(w, t, f), func() (undoFunc, error) { return a.saveEventAs(r, now, e, d, a.stepFor(now, e, d)) })
}

// stepFor is what an event's new details make of the next step: one that held the same
// appointment follows it, and a date still to come is booked where nothing else is.
func (a *app) stepFor(now store.Application, e recordEvent, d store.EventDetails) *tracker.NextStepChange {
	at := cmp.Or(d.At, d.Deadline)
	to := &store.NextStep{At: at, What: d.Title}
	ahead := (store.NextStep{At: at}).Day() >= a.clock().Format(time.DateOnly)
	switch {
	case now.Status == store.StatusOffer:
		return nil
	case strings.TrimSpace(d.Outcome) != "":
		if e.step != nil {
			return &tracker.NextStepChange{}
		}
		return nil
	case e.step != nil && (e.step.At != at || e.step.What != d.Title):
		return &tracker.NextStepChange{To: to}
	case e.step == nil && ahead && now.Status == store.StatusInterviewing && !schedule.NextStepBooked(now, a.clock()):
		return &tracker.NextStepChange{To: to}
	}
	return nil
}

func (a *app) removeEvent(w http.ResponseWriter, r *http.Request, t *template.Template, now store.Application, e recordEvent, f recordForm) {
	var step *tracker.NextStepChange
	if e.step != nil {
		step = &tracker.NextStepChange{}
	}
	label := "Removed " + e.Title
	a.recordSave(w, r, t, now, recordChange{message: label + ".", label: label, said: "Date removed."}, refuseIn(w, t, f), func() (undoFunc, error) {
		if e.ID == 0 {
			return a.saveMeta(r, now, tracker.EditPlan{Patch: tracker.EditPatch{NextStep: step}})
		}
		d := e.EventDetails
		d.Outcome = store.EventTakenBack
		return a.saveEventAs(r, now, e, d, step)
	})
}

// dateDialog answers a GET with the dialog form draws for one date.
func (a *app) dateDialog(form func(store.Application, recordEvent) recordForm) recordHandler {
	return func(w http.ResponseWriter, r *http.Request, t *template.Template, now store.Application) {
		if e, ok := a.eventTarget(w, r, now); ok && e.Ref != "" {
			draw(w, t, recordFormName, form(now, e))
		}
	}
}

// ---- how it went

func (a *app) outcomeForm(now store.Application, e recordEvent) recordForm {
	id := a.id(now.Folder)
	words := focused(boxField("outcome-words", fieldOutcome, "In your words", e.Outcome))
	words.Rows, words.Hint = rowsWords, "What they asked, what you would say next time, what they said happens next."
	return recordForm{Title: "How did it go with " + name(id, now) + "?", Action: a.dialogHref(eventOutcomePath, id, paramEvent, e.Ref), Hidden: e.seen(now),
		Fields: []recordField{words, paired(optional(textField("outcome-next", fieldAfter, "What happens next", e.NextStep))),
			optional(dayField("outcome-by", fieldAfterDate, "By", ""))},
		Actions: dialogActions{Commit: wordSave}}
}

func (a *app) saveOutcome(w http.ResponseWriter, r *http.Request, t *template.Template, now store.Application) {
	e, ok := a.eventTarget(w, r, now)
	if !ok {
		return
	}
	if e.Ref == "" {
		http.Error(w, gone, http.StatusNotFound)
		return
	}
	f := a.outcomeForm(now, e)
	f.fill(r.PostForm)
	again := func(field, why string) { f.refuse(field, why); draw(w, t, recordFormName, f) }
	value := func(name string) string { return strings.TrimSpace(r.PostForm.Get(name)) }
	d := e.EventDetails
	d.Outcome, d.NextStep = value(fieldOutcome), value(fieldAfter)
	var step *tracker.NextStepChange
	if e.step != nil {
		step = &tracker.NextStepChange{}
	}
	switch {
	case e.stale(r, now):
		again("", eventMoved)
		return
	case d.Outcome == "":
		again(fieldOutcome, "A few words are enough.")
		return
	case d.NextStep != "" && value(fieldAfterDate) == "":
		again(fieldAfterDate, "Say by when, so it shows on Today.")
		return
	case value(fieldAfterDate) != "":
		if d.NextStep == "" {
			again(fieldAfter, "Say what happens next.")
			return
		}
		at, ok := a.readWhen(value(fieldAfterDate), "")
		if !ok {
			again(fieldAfterDate, notADate)
			return
		}
		if now.Status != store.StatusOffer {
			step = &tracker.NextStepChange{To: &store.NextStep{At: at, What: d.NextStep}}
		}
	}
	a.recordSave(w, r, t, now, recordChange{message: "Recorded how it went: " + strings.TrimRight(e.Title, ".") + ".", label: "How it went", said: "Recorded how it went."},
		refuseIn(w, t, f), func() (undoFunc, error) { return a.saveEventAs(r, now, e, d, step) })
}

// ---- another day

func (a *app) rescheduleForm(now store.Application, e recordEvent) recordForm {
	id, when := a.id(now.Folder), store.NextStep{At: e.at()}
	day := focused(dayField("move-day", fieldDay, "New day", when.Day()))
	day.Clash = a.dialogHref(clashPath, id, paramEvent, e.Ref)
	return recordForm{Title: "Reschedule with " + name(id, now), Action: a.dialogHref(eventWhenPath, id, paramEvent, e.Ref), Hidden: e.seen(now),
		Fields: []recordField{day, timeField("move-time", fieldClock, "Time", when.Time())}, Note: tellThem, Actions: dialogActions{Commit: "Reschedule"}}
}

func (a *app) saveReschedule(w http.ResponseWriter, r *http.Request, t *template.Template, now store.Application) {
	e, ok := a.eventTarget(w, r, now)
	if !ok {
		return
	}
	if e.Ref == "" {
		http.Error(w, gone, http.StatusNotFound)
		return
	}
	f := a.rescheduleForm(now, e)
	f.fill(r.PostForm)
	again := func(field, why string) { f.refuse(field, why); draw(w, t, recordFormName, f) }
	at, ok := a.readWhen(r.PostForm.Get(fieldDay), r.PostForm.Get(fieldClock))
	switch {
	case e.stale(r, now):
		again("", eventMoved)
		return
	case !ok:
		again(fieldDay, notADate)
		return
	case at == e.at():
		again(fieldDay, "That is the day and time it already has.")
		return
	}
	d := e.EventDetails
	if d.At == "" {
		d.Deadline = at
	} else {
		d.At = at
	}
	company := name(a.id(now.Folder), now)
	change := recordChange{message: company + " is now " + a.dayWords(at) + ".", label: "Rescheduled", said: "Moved to " + a.dayWords(at) + "."}
	a.recordSave(w, r, t, now, change, refuseIn(w, t, f), func() (undoFunc, error) {
		if e.ID == 0 {
			return a.saveMeta(r, now, tracker.EditPlan{Patch: tracker.EditPatch{NextStep: &tracker.NextStepChange{To: &store.NextStep{At: at, What: e.step.What}}}})
		}
		return a.saveEventAs(r, now, e, d, a.stepFor(now, e, d))
	})
}

// clash names what else is booked on a chosen day: GET /record/event/clash?app=&day=.
func (a *app) clash(w http.ResponseWriter, r *http.Request, _ *template.Template, now store.Application) {
	w.Header().Set("Content-Type", htmlType)
	at, ok := a.readWhen(r.Form.Get(cmp.Or(r.Form.Get(paramOf), fieldDay)), "")
	if !ok {
		return
	}
	on, _, _ := strings.Cut(at, "T")
	_, _ = io.WriteString(w, template.HTMLEscapeString(echoDay(at, ok)))
	apps, err := a.applications(false)
	if err != nil {
		return
	}
	env, _ := a.env()
	var also []string
	for _, i := range a.today(apps, env).Dated {
		booked := i.Kind == tracker.DatedInterview || i.Kind == tracker.DatedAssessment || i.Kind == tracker.DatedStep
		if !booked || i.Day.Format(time.DateOnly) != on || i.App.Folder == now.Folder {
			continue
		}
		also = append(also, strings.TrimSpace(name(a.id(i.App.Folder), i.App)+" "+i.Time))
	}
	if len(also) > 0 {
		_, _ = io.WriteString(w, ` <span class="clash">`+template.HTMLEscapeString("Also that day: "+joinWords(also)+".")+"</span>")
	}
}
