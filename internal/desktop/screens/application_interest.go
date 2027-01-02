package screens

import (
	"errors"
	"html/template"
	"net/http"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

const interestPath = "/record/interest"

type interestView struct {
	AppID, Action, Problem      string
	Predicted, Owner, Effective store.Rating
	Reasoning                   string
	Options                     []store.Rating
	Chosen                      store.Rating // in the select: what was chosen, when that was refused
}

func (a *app) interest(r store.Application) interestView {
	v := interestView{
		Predicted: r.Assessment.PredictedInterest, Owner: r.OwnerInterest,
		Effective: r.EffectiveInterest(), Reasoning: r.Assessment.InterestReasoning,
	}
	if a.workspace.Imported() && !a.workspace.ArchivedApplication(r.Folder) {
		v.AppID, v.Action = a.id(r.Folder), a.path(interestPath)
		v.Options = []store.Rating{store.RatingHigh, store.RatingMedium, store.RatingLow}
		v.Chosen = v.Owner
	}
	return v
}

func (a *app) saveInterest(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		if err := q.ParseForm(); err != nil || !q.PostForm.Has("owner_interest") || !q.PostForm.Has("was") {
			http.Error(w, "Invalid Interest form.", http.StatusBadRequest)
			return
		}
		r, ok := a.chosen(q.PostForm.Get(paramApp))
		if !ok || !a.workspace.Imported() {
			http.NotFound(w, q)
			return
		}
		rating := store.Rating(q.PostForm.Get("owner_interest"))
		err := a.workspace.SetOwnerInterest(r.Folder, rating, store.Rating(q.PostForm.Get("was")))
		if current, ok := a.chosen(a.id(r.Folder)); ok {
			r = current
		}
		v := a.interest(r)
		switch {
		case errors.Is(err, store.ErrInvalidInterest), errors.Is(err, store.ErrInterestChanged):
			v.Problem = err.Error()
		case store.Made(err):
			v.Problem = a.problem(err)
			a.changedNow(a.id(r.Folder))
		case err != nil:
			v.Problem = "Owner Interest could not be saved."
		default:
			a.changedNow(a.id(r.Folder))
		}
		if err != nil && !store.Made(err) {
			v.Chosen = rating
		}
		draw(w, t, "record-interest", v)
	}
}
