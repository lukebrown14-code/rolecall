package screens

import (
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

const applicationEventsPath = "/record/interviews"

const eventNotSaved = "Could not save the event. Try again."

type eventForm struct {
	AppID        string
	ID, Revision int64
	Details      store.EventDetails
	// The times as their fields hold them. Details joins each, which a time with no date does
	// not survive.
	Schedule, Deadline eventTime
	Refused            bool // typed, and not saved
}

// eventTime is the date field and the time field of one moment.
type eventTime struct{ Day, Time string }

func eventTimeOf(at string) eventTime {
	step := store.NextStep{At: at}
	return eventTime{Day: step.Day(), Time: step.Time()}
}

// at is the moment as the store keeps it.
func (t eventTime) at() string {
	if t.Time == "" {
		return t.Day
	}
	return t.Day + "T" + t.Time
}

type applicationEventsView struct {
	AppID            string
	Events           []store.ApplicationEvent
	Draft            *eventForm
	Problem          string
	Saved            bool
	Loaded           bool
	Preparations     map[int64]eventPreparationView
	PreparationSaved bool
}

func (v applicationEventsView) Form(event store.ApplicationEvent) eventForm {
	if v.Draft != nil && v.Draft.ID == event.ID {
		return *v.Draft
	}
	return eventForm{AppID: v.AppID, ID: event.ID, Revision: event.Revision, Details: event.EventDetails,
		Schedule: eventTimeOf(event.At), Deadline: eventTimeOf(event.Deadline)}
}

func (v applicationEventsView) NewForm() eventForm {
	return v.Form(store.ApplicationEvent{})
}

// lostDraft is what was typed about an event that is no longer there. It is still drawn.
type lostDraft struct {
	Event       *eventForm
	Preparation *eventPreparationView
}

func (v applicationEventsView) Lost() *lostDraft {
	isEvent := func(id int64) bool {
		return slices.ContainsFunc(v.Events, func(event store.ApplicationEvent) bool { return event.ID == id })
	}
	if v.Draft != nil && v.Draft.ID != 0 && !isEvent(v.Draft.ID) {
		return &lostDraft{Event: v.Draft}
	}
	for id, preparation := range v.Preparations {
		if !isEvent(id) {
			return &lostDraft{Preparation: &preparation}
		}
	}
	return nil
}

func (a *app) applicationEvents(id string) applicationEventsView {
	view := applicationEventsView{AppID: id}
	events, err := a.workspace.ApplicationEvents(id)
	if err != nil {
		view.Problem = "Could not load events. Reload the Application and try again."
		return view
	}
	view.Events, view.Loaded = events, true
	view.Preparations = make(map[int64]eventPreparationView, len(events))
	now := time.Now()
	for _, event := range events {
		preparation := eventPreparationView{AppID: id, ID: event.ID, Revision: event.Revision, CanPrepare: event.CanPrepare(now)}
		versions, err := a.workspace.InterviewPreparations(id, event.ID)
		switch {
		case err != nil:
			preparation.Problem = "Could not load preparation. Reload the Application and try again."
		case len(versions) > 0:
			preparation.Latest, preparation.Previous = &versions[0], versions[1:]
		}
		view.Preparations[event.ID] = preparation
	}
	return view
}

func (a *app) saveApplicationEvent(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !a.workspace.Imported() {
			http.NotFound(w, r)
			return
		}
		if err := r.ParseForm(); err != nil {
			http.Error(w, "Could not read the event form.", http.StatusBadRequest)
			return
		}
		id := r.PostForm.Get("app")
		if folder, err := a.workspace.ResolveApplicationID(id); err != nil || a.workspace.ArchivedApplication(folder) {
			http.Error(w, gone, http.StatusNotFound)
			return
		}
		form, err := readEventForm(r.PostForm)
		if err != nil {
			http.Error(w, "Could not read the event revision.", http.StatusBadRequest)
			return
		}
		form.AppID, form.Refused = id, true // in every view that draws it again
		_, err = a.workspace.SaveApplicationEvent(id, form.ID, form.Revision, form.Details)
		view := a.applicationEvents(id)
		if !view.Loaded && err != nil && !store.Made(err) {
			http.Error(w, eventNotSaved, http.StatusInternalServerError) // the page keeps the form
			return
		}
		if view.Loaded {
			var input *store.EventInputError
			switch {
			case err == nil:
				view.Saved = true
			case store.Made(err):
				view.Saved, view.Problem = true, a.problem(err)
			case errors.As(err, &input):
				view.Problem, view.Draft = input.Reason, &form
			case errors.Is(err, store.ErrApplicationEventConflict), errors.Is(err, store.ErrApplicationEventMissing):
				// The form keeps the revision it was read at, so sending it again is refused again.
				view.Problem, view.Draft = err.Error(), &form
			default:
				view.Problem, view.Draft = eventNotSaved, &form
			}
		}
		draw(w, t, "application-events", view)
	}
}

func readEventForm(values url.Values) (eventForm, error) {
	var form eventForm
	var err error
	if text := values.Get("event_id"); text != "" {
		form.ID, err = strconv.ParseInt(text, 10, 64)
		if err != nil {
			return form, err
		}
	}
	if text := values.Get("revision"); text != "" {
		form.Revision, err = strconv.ParseInt(text, 10, 64)
		if err != nil {
			return form, err
		}
	}
	form.Schedule = eventTime{Day: values.Get("date"), Time: values.Get("time")}
	form.Deadline = eventTime{Day: values.Get("deadline_date"), Time: values.Get("deadline_time")}
	form.Details = store.EventDetails{
		Kind: values.Get("kind"), Title: values.Get("title"), At: form.Schedule.at(), Place: values.Get("place"),
		Contacts: values.Get("contacts"), Notes: values.Get("notes"), Deadline: form.Deadline.at(),
		Outcome: values.Get("outcome"), NextStep: values.Get("next_step"),
	}
	return form, nil
}
