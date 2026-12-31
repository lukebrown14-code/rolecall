package screens

import (
	"fmt"
	"html/template"
	"net/http"
	"net/url"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

const profileExperienceKeep = "/profile/experience/keep"

type profileExperience struct {
	Totals         []experienceView
	Revision, Keep string
}

type experienceView struct {
	store.ExperienceTotal
	Supported, PartTime string
}

func (a *app) profileExperience(part profilePart, read *profileRead) *profileExperience {
	view := &profileExperience{
		Revision: read.revision,
		Keep:     a.addressOf(profileExperienceKeep, profileSectionParam, part.Heading),
	}
	for _, total := range store.ExperienceTotals(read.text, a.clock()) {
		view.Totals = append(view.Totals, experienceView{
			ExperienceTotal: total,
			Supported:       experienceRange(total.MinMonths, total.MaxMonths),
			PartTime:        experienceRange(total.PartTimeMin, total.PartTimeMax),
		})
	}
	return view
}

func experienceRange(minimum, maximum int) string {
	if minimum == maximum {
		return count(maximum, "month")
	}
	return fmt.Sprintf("%d–%d months", minimum, maximum)
}

func (a *app) keepExperience(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		if err := q.ParseForm(); err != nil {
			http.Error(w, "Could not read the experience form", http.StatusBadRequest)
			return
		}
		at := url.Values{profileSectionParam: {q.URL.Query().Get(profileSectionParam)}}
		if err := a.workspace.KeepExperienceTotal(q.PostForm.Get("experience_key"), q.PostForm.Get("experience_revision"), a.clock()); err != nil {
			draw(w, t, "feedback", feedback{Message: a.problem(err)})
			return
		}
		a.answerProfile(w, t, at, feedback{Message: "Figure kept"})
	}
}
