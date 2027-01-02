package screens

import (
	"errors"
	"html/template"
	"net/http"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

const maxPreparationFormBytes = 512 * 1024

const interviewPreparationPath = "/record/interviews/preparation"

const preparationNotSaved = "Could not save preparation. Try again."

type eventPreparationView struct {
	AppID        string
	ID, Revision int64
	CanPrepare   bool
	Latest       *store.InterviewPreparationVersion
	Previous     []store.InterviewPreparationVersion
	Problem      string
	Draft        *store.InterviewPractice
	Questions    string
}

func (a *app) saveInterviewPreparation(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !a.workspace.Imported() {
			http.NotFound(w, r)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, maxPreparationFormBytes)
		if err := r.ParseForm(); err != nil {
			http.Error(w, "Could not read the preparation form.", http.StatusBadRequest)
			return
		}
		values := r.PostForm
		id := values.Get("app")
		folder, err := a.workspace.ResolveApplicationID(id)
		if err != nil || a.workspace.ArchivedApplication(folder) {
			http.Error(w, gone, http.StatusNotFound)
			return
		}
		event, err := readEventForm(values)
		if err != nil || event.ID <= 0 || event.Revision <= 0 {
			http.Error(w, "Could not read the event revision.", http.StatusBadRequest)
			return
		}
		item := store.InterviewPractice{
			Question: values.Get("question"), Example: values.Get("example"), Evidence: values.Get("evidence"),
			Gap: values.Get("gap"), Rationale: values.Get("rationale"),
		}
		questions := values.Get("employer_questions")
		prep := store.InterviewPreparation{Practice: []store.InterviewPractice{item}}
		for _, question := range strings.Split(questions, "\n") {
			if question = strings.TrimSpace(question); question != "" {
				prep.QuestionsForEmployer = append(prep.QuestionsForEmployer, question)
			}
		}
		_, err = a.workspace.SaveInterviewPreparation(id, event.ID, event.Revision, prep)
		view := a.applicationEvents(id)
		if store.Made(err) {
			view.PreparationSaved, view.Problem = true, a.problem(err)
		} else if err == nil {
			view.PreparationSaved = true
		} else if !view.Loaded {
			http.Error(w, preparationNotSaved, http.StatusInternalServerError) // the page keeps the form
			return
		} else {
			var input *store.EventInputError
			p := view.Preparations[event.ID]
			switch {
			case errors.Is(err, store.ErrApplicationEventConflict), errors.Is(err, store.ErrApplicationEventMissing):
				view.Problem = err.Error()
			case errors.As(err, &input):
				p.Problem = input.Reason
			default:
				p.Problem = preparationNotSaved
			}
			if p.ID == 0 { // the event is no longer there
				p.AppID, p.ID, p.Revision = id, event.ID, event.Revision
			}
			p.Draft, p.Questions = &item, questions
			view.Preparations[event.ID] = p
		}
		draw(w, t, "application-events", view)
	}
}
