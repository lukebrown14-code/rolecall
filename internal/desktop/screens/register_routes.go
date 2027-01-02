package screens

import (
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strconv"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// The lists of work beyond the lists themselves: what the ticked rows can be told to do, the
// page of records that cannot be read, and the addresses the lists had before.

const (
	bulkFollowPath  = "/bulk/followed-up"
	bulkNoReplyPath = "/bulk/no-reply"
	unreadablePath  = "/unreadable"
)

func (a *app) registerRoutes(r router, t *template.Template) {
	r.post(bulkFollowPath, func(w http.ResponseWriter, q *http.Request) { a.bulkFollowUp(w, q, t) })
	r.post(bulkNoReplyPath, func(w http.ResponseWriter, q *http.Request) { a.bulkNoReply(w, q, t) })
	a.roundRoutes(r, t)
	a.closeSearchRoutes(r, t)
	u := a.parse("templates/unreadable.html", "templates/record/icons.html")
	r.get(unreadablePath, func(w http.ResponseWriter, q *http.Request) { a.unreadablePage(w, q, u) })
	for _, old := range []string{"/drafts", "/submitted", "/pipeline"} {
		r.get(old, a.oldList(old))
	}
}

// oldList sends an address a list had before to where its Applications are now. The record it
// names, the search and the Track come along.
func (a *app) oldList(path string) http.HandlerFunc {
	places := map[string]tracker.Place{"lead": tracker.PlaceLeads, "shortlisted": tracker.PlacePreparing, keyPreparing: tracker.PlacePreparing,
		"ready": tracker.PlacePreparing, "applied": tracker.PlaceWaiting, "follow-ups": tracker.PlaceWaiting, "interviewing": tracker.PlaceTalking,
		toneOffer: tracker.PlaceTalking, "accepted": tracker.PlaceTalking, "rejected": tracker.PlaceClosed, "withdrawn": tracker.PlaceClosed, toneClosed: tracker.PlaceClosed}
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if id := q.Get(paramApp); id != "" {
			to := a.address(allScreen, listState{app: id})
			if now, ok := a.chosen(id); ok {
				to = a.home(now).Href
			}
			for _, k := range []string{paramBrief, paramFrom} {
				if v := q.Get(k); v != "" {
					to += "&" + url.Values{k: {v}}.Encode()
				}
			}
			http.Redirect(w, r, to, http.StatusSeeOther)
			return
		}
		place := places[q.Get(paramView)]
		if path == "/drafts" {
			place = tracker.PlacePreparing
		}
		for _, spec := range listSpecs {
			i := slices.IndexFunc(spec.views, func(v viewChoice) bool { return v.place == place })
			if i < 0 {
				continue
			}
			st := listState{view: spec.views[i].value, text: q.Get(paramText), track: q.Get(paramTrack)}
			if q.Get(paramView) == "follow-ups" {
				st.asks = map[string]string{tracker.AskSilent: tracker.AnswerDue}
			}
			http.Redirect(w, r, a.address(spec.screen, st), http.StatusSeeOther)
			return
		}
	}
}

// ticked reads the rows a bulk action was sent, or says why it cannot: nothing ticked, or one
// that is no longer on the list the Owner was looking at.
func (a *app) ticked(r *http.Request, before *viewed) (apps []store.Application, problem string) {
	if err := r.ParseForm(); err != nil {
		return nil, "Nothing was changed. That request could not be read."
	}
	picks := r.PostForm[fieldPick]
	if leftList(before, picks) {
		return nil, "Nothing was changed. " + noLongerListed
	}
	if apps = a.bulkSelection(picks).Apps; len(apps) == 0 {
		return nil, "Nothing was changed. Tick some rows first."
	}
	return apps, ""
}

const noLongerListed = "A row you ticked no longer matches the list. Tick the rows again."

// leftList reports a pick that the list of work the Owner is on does not hold now. A live edit can
// change what matches without the page showing it yet.
func leftList(before *viewed, picks []string) bool {
	if before == nil || before.spec == nil || before.spec == leadsList || before.state.app != "" {
		return false
	}
	return slices.ContainsFunc(picks, func(id string) bool { return !slices.Contains(before.rows, id) })
}

// bulkFollowUp is POST /bulk/followed-up: the Owner followed up with every ticked one today.
func (a *app) bulkFollowUp(w http.ResponseWriter, r *http.Request, t *template.Template) {
	before := a.viewing(r)
	apps, problem := a.ticked(r, before)
	if problem != "" {
		draw(w, t, "feedback", feedback{Message: problem})
		return
	}
	var recorded []store.Application
	var err error
	said := func() string { return "Recorded " + plural(len(recorded), "follow-up", "follow-ups") }
	undo := a.undoLog.change(func() (string, undoFunc) {
		if recorded, err = a.session.RecordFollowUps(apps); len(recorded) == 0 {
			return "", nil
		}
		return said(), a.bulkUndo(said())
	})
	a.answerBulk(w, t, before, undo, said()+".", err, "None of these is waiting on a follow-up.")
}

// bulkNoReply is POST /bulk/no-reply: every ticked one is closed as what it was, a silence.
func (a *app) bulkNoReply(w http.ResponseWriter, r *http.Request, t *template.Template) {
	before := a.viewing(r)
	apps, problem := a.ticked(r, before)
	if problem != "" {
		draw(w, t, "feedback", feedback{Message: problem})
		return
	}
	var reached []tracker.BulkMoved
	var err error
	said := func() string {
		return "Closed " + plural(wroteBulk(reached), "application", "applications") + ": no response"
	}
	undo := a.undoLog.change(func() (string, undoFunc) {
		if reached, err = a.session.CloseBulk(apps, noReply); wroteBulk(reached) == 0 {
			return "", nil
		}
		return said(), a.bulkUndo(said())
	})
	a.answerBulk(w, t, before, undo, said()+".", err, "None of these could be closed.")
}

// answerBulk answers a change to several: done when undo says it wrote, else none.
func (a *app) answerBulk(w http.ResponseWriter, t *template.Template, before *viewed, undo *undoAction, done string, err error, none string) {
	fb := feedback{Message: none, Undo: undo}
	failed := err != nil && !store.Made(err)
	if undo != nil {
		fb.Message = done
		w.Header().Set("HX-Trigger", bulkDone)
	}
	switch {
	case failed && undo == nil:
		fb.Message = "Nothing was changed. " + a.problem(err)
	case failed:
		fb.Message += " It stopped there: " + a.problem(err)
	default:
		fb.Message += a.warning(err)
	}
	a.answerChange(w, t, before, fb)
}

// ---- records that cannot be read

// unreadLink counts the records left out of All applications, or nil.
func (a *app) unreadLink(spec *listSpec, apps []store.Application) *link {
	n := 0
	for _, r := range apps {
		if r.Malformed != nil {
			n++
		}
	}
	if spec != allList || n == 0 {
		return nil
	}
	text := counted(n, "record", "records") + " can’t be read, so they are not in this list."
	if n == 1 {
		text = "One record can’t be read, so it is not in this list."
	}
	return &link{Label: text, Href: a.path(unreadablePath)}
}

type unreadablePageData struct {
	Back    link
	Count   string
	Records []*errorState
}

// PageTitle names the page in the window's title.
func (unreadablePageData) PageTitle() string { return "Can’t be read" }

func (a *app) unreadablePage(w http.ResponseWriter, r *http.Request, t *template.Template) {
	apps, err := a.applications(r.Header.Get("HX-Request") == "")
	if err != nil {
		http.Error(w, "rolecall cannot read the jobs folder in this Workspace.", http.StatusInternalServerError)
		return
	}
	data := unreadablePageData{Back: link{Label: allScreen.Name, Href: a.href(allScreen)}}
	for _, x := range apps {
		if x.Malformed == nil {
			continue
		}
		broken := a.unreadable(x)
		broken.Heading, broken.Reason, broken.Rescan = a.id(x.Folder), unreadableReason(x.Malformed), false
		data.Records = append(data.Records, broken)
	}
	data.Count = strconv.Itoa(len(data.Records)) + " of " + plural(len(apps), "record", "records") + " can’t be read."
	a.render(w, t, allScreen, data)
}
