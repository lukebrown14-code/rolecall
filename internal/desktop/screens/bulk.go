package screens

import (
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/schedule"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// W6: moving or dismissing several Applications at once. The selection is the page's own:
// the list draws one checkbox per row, the dialog is sent the ids it holds, and nothing is
// remembered here. Which Statuses a batch can reach, what it would skip and the move itself
// are internal/tracker's (BulkTargets, PlanBulk, SkipWhy, MoveBulk); this file draws the
// question, reads the answer and redraws the list the Owner was on.

// fieldPick carries one selected Application id. It may be sent several times.
const fieldPick = "pick"

// fieldSeen is the Status the dialog was showing each pick at, so the answer can name one
// that moved while it was open.
const fieldSeen = "seen"

// bulkDone is the event the page clears its selection on, once a batch has been made.
const bulkDone = "rolecall:bulk"

// bulkRoutes registers the one dialog for several Applications. It reuses the single Move's
// parts (templates/application/move-dialog.html): the targets, the not-Ready confirmation and the list
// of what is skipped.
func (a *app) bulkRoutes(r router, t *template.Template) {
	r.get("/bulk/move", func(w http.ResponseWriter, q *http.Request) { a.bulkDialog(w, q, t) })
	r.post("/bulk/move", func(w http.ResponseWriter, q *http.Request) { a.bulkMove(w, q, t) })
}

// bulkPick is one selected Application as the dialog names it: Name and Status it shows,
// Why it will not move ("" when it will) and Booked for one whose appointment a bulk move
// leaves as it is.
type bulkPick struct {
	ID     string
	Name   string
	Status string
	Why    string
	Booked bool

	app store.Application // the Application, for internal/tracker's rules
}

// bulkSelection is the ids a form sent, read one by one. Picks keeps every id in the order
// it came, so the dialog can say what becomes of each; Apps is only those that can be read,
// for internal/tracker's rules.
type bulkSelection struct {
	Picks []bulkPick
	Apps  []store.Application
}

// bulkSelection reads ids as the form sent them: each is resolved with the store's one
// check, a repeated or empty one is dropped, and one that names nothing here is kept with
// the reason, so the dialog can say so.
func (a *app) bulkSelection(ids []string) bulkSelection {
	var out bulkSelection
	seen := map[string]bool{}
	for _, id := range ids {
		if id == "" || seen[id] {
			continue
		}
		seen[id] = true
		pick := bulkPick{ID: id, Name: id, Status: "unknown"}
		folder := a.folderOf(id)
		if folder == "" || !store.MetaInJobs(a.workspace.Root(), folder) {
			pick.Why = "not in this Workspace"
			out.Picks = append(out.Picks, pick)
			continue
		}
		read, err := a.workspace.Rescan(folder)
		switch {
		case err != nil:
			pick.Why = a.problem(err)
			out.Picks = append(out.Picks, pick)
			continue
		case read == nil:
			pick.Why = "its folder is gone"
			out.Picks = append(out.Picks, pick)
			continue
		}
		pick.Name = name(id, *read)
		if read.Status != "" && read.Malformed == nil {
			pick.Status = read.Status
		}
		pick.app = *read
		out.Picks = append(out.Picks, pick)
		out.Apps = append(out.Apps, *read)
	}
	return out
}

// bulkForm is the Move dialog of several Applications.
type bulkForm struct {
	Title   string
	Targets []choice
	Target  string
	Picks   []bulkPick
	// Seen is what the dialog is showing each pick at, carried back so the answer can name
	// a row that moved while it was open.
	Seen string
	// NotReady and Booked are whole sentences about the batch, "" when they do not apply.
	NotReady    string
	Booked      string
	AppliedNote string
	Focus       string
	Actions     dialogActions
}

// bulkFormFor draws the batch dialog and previews a move after the Owner chooses a target.
func (a *app) bulkFormFor(sel bulkSelection, target string) bulkForm {
	targets := tracker.BulkTargets(sel.Apps)
	if !slices.Contains(targets, target) {
		target = ""
	}
	form := bulkForm{Target: target, Picks: sel.Picks, Seen: bulkSeen(sel.Picks)}
	for _, t := range targets {
		form.Targets = append(form.Targets, choice{Value: t, Label: stageTarget(t)})
	}
	booked := 0
	for i := range form.Picks {
		p := &form.Picks[i]
		if p.Why != "" {
			continue
		}
		if target != "" || p.app.Malformed != nil {
			p.Why = tracker.SkipWhy(p.app, target)
		}
		if schedule.NextStepBooked(p.app, a.clock()) {
			p.Booked = true
			booked++
		}
	}
	form.Title = "Move " + plural(len(sel.Picks), "application", "applications")
	if target == store.StatusApplied {
		plan := tracker.PlanBulk(sel.Apps, target)
		if n := len(plan.Apps); n > 0 {
			form.AppliedNote = "Submit each application outside Rolecall before marking it as Applied."
			form.Actions.Commit = "Mark " + plural(n, "application", "applications") + " as applied"
		} else {
			form.AppliedNote = "No selected applications can move to Applied."
		}
		if n := plan.NotReady; n > 0 {
			form.NotReady = plural(n, "of these has Documents that are not Ready", "of these have Documents that are not Ready")
		}
	} else if target != "" {
		form.Actions.Commit = "Confirm move"
	}
	if booked > 0 {
		form.Booked = plural(booked, "of these has a booked appointment", "of these have booked appointments")
	}
	return form
}

// bulkDialog is GET /bulk/move?pick=…, with to= the target to show. It writes nothing.
func (a *app) bulkDialog(w http.ResponseWriter, r *http.Request, t *template.Template) {
	sel := a.bulkSelection(r.URL.Query()[fieldPick])
	if len(sel.Picks) == 0 {
		draw(w, t, "feedback", feedback{Message: "Nothing was changed · select some Applications first."})
		return
	}
	if len(sel.Apps) == 0 {
		draw(w, t, "feedback", feedback{Message: "Nothing was changed · " + strings.Join(bulkReasons(sel.Picks), ", ") + "."})
		return
	}
	draw(w, t, "bulk-dialog", a.bulkFormFor(sel, r.URL.Query().Get(fieldTo)))
}

// bulkMove is POST /bulk/move: the chosen Status, with the ids the dialog held. Each id is
// read again, so one whose Status changed while the dialog was open is passed over.
func (a *app) bulkMove(w http.ResponseWriter, r *http.Request, t *template.Template) {
	before := a.viewing(r)
	if err := r.ParseForm(); err != nil {
		draw(w, t, "feedback", feedback{Message: "Nothing was changed · that request could not be read."})
		return
	}
	// A live edit can change a filter match without changing the Status
	// carried by the dialog. Ask for a fresh selection before moving any row.
	if before != nil && before.spec == pipelineList {
		visible := make(map[string]bool, len(before.rows))
		for _, id := range before.rows {
			visible[id] = true
		}
		for _, id := range r.PostForm[fieldPick] {
			if !visible[id] {
				draw(w, t, "feedback", feedback{Message: "Nothing was moved · a selection no longer matches the Pipeline filters. Select the rows again."})
				return
			}
		}
	}
	sel := a.bulkSelection(r.PostForm[fieldPick])
	to := r.PostFormValue(fieldTo)
	if len(sel.Picks) == 0 {
		draw(w, t, "feedback", feedback{Message: "Nothing was changed · select some Applications first."})
		return
	}
	if len(sel.Apps) == 0 || !slices.Contains(tracker.BulkTargets(sel.Apps), to) {
		draw(w, t, "feedback", feedback{Message: "Nothing was changed · that is not a Status these can move to."})
		return
	}
	force := r.PostFormValue(fieldForce) != ""
	// The selection as the dialog read it, so one that moved while it was open is passed
	// over and named, not moved from wherever it is now.
	asRead := bulkAsRead(sel, seenStatuses(r.PostFormValue(fieldSeen)))
	var (
		reached []tracker.BulkMoved
		moveErr error
		label   string
	)
	undo := a.undoLog.change(func() (string, undoFunc) {
		reached, moveErr = a.session.MoveBulk(asRead.Apps, to, force)
		if wroteBulk(reached) == 0 {
			return "", nil
		}
		label = bulkLabel(wroteBulk(reached), to)
		return label, a.bulkUndo(label)
	})

	form := a.bulkFormFor(asRead, to)
	var notReady *tracker.NotReadyError
	switch {
	case errors.As(moveErr, &notReady):
		form.Actions.Error = notReady.Error() + ". Tick the box to move them anyway."
		form.Focus = focusForce
		draw(w, t, "bulk-dialog", form)
		return
	case wroteBulk(reached) == 0:
		why := "every selected Application had already changed since the dialog was drawn."
		if moveErr != nil {
			why = a.problem(moveErr)
		}
		draw(w, t, "feedback", feedback{Message: "Nothing was moved · " + why})
		return
	}
	w.Header().Set("HX-Trigger", bulkDone)
	a.answerChange(w, t, before, feedback{Message: a.bulkMessage(form.Picks, to, reached, moveErr), Undo: undo})
}

// bulkSeen is what the dialog is showing each pick at, as one field. It is url.Values' own
// encoding, so an id or a Status cannot break it.
func bulkSeen(picks []bulkPick) string {
	q := url.Values{}
	for _, p := range picks {
		q.Add(p.ID, p.Status)
	}
	return q.Encode()
}

// seenStatuses reads what the dialog was showing, by id. Anything unreadable is ignored.
func seenStatuses(field string) map[string]string {
	q, err := url.ParseQuery(field)
	if err != nil {
		return nil
	}
	out := map[string]string{}
	for id, v := range q {
		if len(v) > 0 {
			out[id] = v[0]
		}
	}
	return out
}

// bulkAsRead is the selection as the dialog read it: each app is given the Status the
// dialog showed (shownAt), so internal/tracker's session, told where its caller read it, passes
// over one that moved on and says so.
func bulkAsRead(sel bulkSelection, seen map[string]string) bulkSelection {
	out := bulkSelection{Picks: make([]bulkPick, len(sel.Picks))}
	for i, p := range sel.Picks {
		if p.Why == "" {
			p.app, _ = shownAt(p.app, p.ID, seen)
			out.Apps = append(out.Apps, p.app)
		}
		out.Picks[i] = p
	}
	return out
}

// bulkUndo takes back the batch MoveBulk just made, which is one change on the Session.
func (a *app) bulkUndo(label string) undoFunc {
	depth := a.session.UndoCount()
	return func() (string, error) {
		if a.session.UndoCount() != depth {
			return "", lostUndo(label + " · Not undone · another change was made after it.")
		}
		result, err := a.session.Undo()
		if errors.Is(err, tracker.ErrNothingToUndo) || len(result.Items) == 0 {
			return "", lostUndo(label + " · Not undone · there is nothing left to undo.")
		}
		var moved int
		for _, u := range result.Items {
			if u.Gone || u.Changed {
				moved++
			}
		}
		if err != nil && !store.Made(err) {
			return "", errors.New(label + " · Only part of the batch was undone: " + a.problem(err) + ". Undo again to finish.")
		}
		if moved > 0 {
			return "", lostUndo(label + " · Not undone · " + plural(moved, "one Application had", "some Applications had") + " moved on since." + a.warning(err))
		}
		return "", err
	}
}

// bulkMessage says what a batch did, and what it could not: how many moved, which changed
// since the dialog was drawn, what was skipped and why, and what failed.
func (a *app) bulkMessage(picks []bulkPick, to string, reached []tracker.BulkMoved, err error) string {
	var changed []string
	for _, m := range reached {
		if m.Changed {
			changed = append(changed, name(a.id(m.App.Folder), m.App))
		}
	}
	message := bulkLabel(wroteBulk(reached), to)
	for _, m := range reached {
		if m.SetAside != "" {
			message += " · the earlier sent copy of " + name(a.id(m.App.Folder), m.App) + " is now in " + m.SetAside
		}
	}
	if len(changed) > 0 {
		message += " · " + strings.Join(changed, ", ") + " changed since it was listed"
	}
	if reasons := bulkReasons(picks); len(reasons) > 0 {
		message += " · skipped: " + strings.Join(reasons, ", ")
	}
	if err != nil && !store.Made(err) {
		message += " · stopped: " + a.problem(err)
	}
	return message + a.warning(err)
}

// bulkReasons is why each skipped pick would not move, in the order they were selected and
// without repeats. A pick's Why is filled when the dialog is drawn.
func bulkReasons(picks []bulkPick) (out []string) {
	for _, p := range picks {
		if p.Why == "" || slices.Contains(out, p.Why) {
			continue
		}
		out = append(out, p.Why)
	}
	return out
}

// wroteBulk is how many of a batch's Applications actually moved.
func wroteBulk(reached []tracker.BulkMoved) (n int) {
	for _, m := range reached {
		if m.Wrote {
			n++
		}
	}
	return n
}

// bulkLabel names a batch for the Undo button: "Moved 2 applications to Dismissed".
func bulkLabel(moved int, to string) string {
	return "Moved " + plural(moved, "application", "applications") + " to " + to
}
