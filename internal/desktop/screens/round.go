package screens

import (
	"html/template"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/schedule"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// Going through the follow-ups that are due, one company at a time, in a dialog. The dialog
// carries where it is, so nothing is kept here: the ids, one letter for what was done about each
// so far, and the change its Undo takes back.

const (
	roundPath = "/round"

	fieldRoundDo = "do"
	fieldTally   = "tally"
	fieldLast    = "last"

	// The letters of a tally, each also what the button that does it sends.
	didFollow = "f"
	didLater  = "l"
	didNo     = "n"
	didQuiet  = "q"
	didSkip   = "-"

	roundUndo = "undo"
	roundWhy  = "why"

	remindIn = 3 // days
)

// roundView is the dialog at one company, or at the end when Company is nil.
type roundView struct {
	IDs, Tally string
	Last       uint64 // the change Undo takes back, 0 for none
	LastName   string
	At, Of     int
	Error      string

	Company *roundCompany
	Summary string
	// Why asks after one that said no, so that it never slows the next.
	Why *closeReasonInput
}

type roundCompany struct {
	link
	Title, Silent, Since string
	Person, Email, Ad    string
	Note                 string
	Seen                 string // the Status on show, which a press is refused without
}

func (a *app) roundRoutes(r router, t *template.Template) {
	r.get(roundPath, func(w http.ResponseWriter, _ *http.Request) {
		var ids []string
		if apps, err := a.applications(false); err == nil {
			env, _ := a.env()
			for _, f := range a.today(apps, env).FollowUps {
				ids = append(ids, a.id(f.App.Folder))
			}
		}
		if len(ids) == 0 {
			draw(w, t, "feedback", feedback{Message: "No follow-up is due."})
			return
		}
		draw(w, t, "round", a.roundAt(ids, "", 0, ""))
	})
	r.post(roundPath, func(w http.ResponseWriter, q *http.Request) { a.roundStep(w, q, t) })
}

// roundAt draws the next company still due after those the tally covers.
func (a *app) roundAt(ids []string, tally string, last uint64, refusal string) roundView {
	env, _ := a.env()
	v := roundView{IDs: strings.Join(ids, "\n"), Last: last, Of: len(ids), Error: refusal}
	for v.Company == nil && len(tally) < len(ids) {
		id := ids[len(tally)]
		now, problem := a.current(id)
		f, ok := tracker.FollowUp{}, false
		if problem == "" {
			f, ok = tracker.FollowUpFor(now, a.eventsOf(now), env)
		}
		if !ok || !f.IsDue(env.Now) {
			tally += didSkip // it was dealt with somewhere else
			continue
		}
		c := roundCompany{link: link{Label: name(id, now), Href: a.home(now).Href}, Title: now.Title,
			Silent: plural(schedule.DaysBetween(f.Since, store.Today(env.Now)), "day", "days"), Since: tracker.ShortDate(f.Since, env.Now), Ad: webAddress(now.URL), Seen: seenAt(id, now.Status)}
		if len(now.Contacts) > 0 {
			c.Person, c.Email = now.Contacts[0].Name, now.Contacts[0].Email
		}
		if now.HasNotes {
			b, _ := a.readingText(now.Folder, fileNotes)
			c.Note = lastLine(string(untitled(b)))
		}
		v.Company = &c
	}
	v.Tally, v.At = tally, min(len(tally)+1, len(ids))
	if i := lastDone(tally); i >= 0 && last > 0 {
		if now, problem := a.current(ids[i]); problem == "" {
			v.LastName = name(ids[i], now)
			if tally[i:i+1] == didNo {
				v.Why = closeReasonOf(now.CloseReason)
			}
		}
	}
	if v.Company == nil {
		v.Summary = roundSummary(tally)
	}
	return v
}

// lastDone is the place of the last thing done in a tally, or -1.
func lastDone(tally string) int {
	return strings.LastIndexFunc(tally, func(r rune) bool { return string(r) != didSkip })
}

// roundSummary is "3 followed up, 1 closed, 2 left as they were.".
func roundSummary(tally string) string {
	var out []string
	for _, x := range []struct {
		n    int
		said string
	}{{strings.Count(tally, didFollow), "followed up"}, {strings.Count(tally, didLater), "put off"},
		{strings.Count(tally, didNo) + strings.Count(tally, didQuiet), toneClosed}} {
		if x.n > 0 {
			out = append(out, strconv.Itoa(x.n)+" "+x.said)
		}
	}
	if len(out) == 0 {
		return "Nothing changed."
	}
	if left := strings.Count(tally, didSkip); left == 1 {
		out = append(out, "1 left as it was")
	} else if left > 1 {
		out = append(out, strconv.Itoa(left)+" left as they were")
	}
	return strings.Join(out, ", ") + "."
}

// roundAnswer is the dialog at its next company, and the page behind it redrawn.
type roundAnswer struct {
	Round  roundView
	Change *moveAnswer
	Spent  bool // nothing is left to undo
}

func (a *app) roundStep(w http.ResponseWriter, r *http.Request, t *template.Template) {
	before := a.viewing(r)
	ids := strings.Split(strings.ReplaceAll(r.PostFormValue("ids"), "\r", ""), "\n")
	tally := r.PostFormValue(fieldTally)
	do := r.PostFormValue(fieldRoundDo)
	last, _ := strconv.ParseUint(r.PostFormValue(fieldLast), 10, 64)
	if undo := a.undoLog.current(); undo == nil || undo.seq != last {
		last = 0 // another change was made since, so it is no longer this dialog's to take back
	}
	done := lastDone(tally)
	if len(tally) > len(ids) || strings.Trim(tally, didFollow+didLater+didNo+didQuiet+didSkip) != "" {
		draw(w, t, "feedback", feedback{Message: "Nothing was changed. Start again from the list."})
		return
	}
	answer := func(tally string, last uint64, refusal string, fb *feedback) {
		out := roundAnswer{Round: a.roundAt(ids, tally, last, refusal)}
		if fb != nil {
			fb.Quiet = true // the dialog says it
			change := a.redrawn(before, *fb)
			change.Feedback.Quiet, change.Feedback.Where = true, nil
			out.Change, out.Spent = &change, a.undoLog.current() == nil
		}
		draw(w, t, "round-answer", out)
	}
	switch {
	case do == roundUndo && last > 0 && done >= 0:
		label, _, err := a.undoLog.run(last)
		if err != nil {
			answer(tally, last, err.Error(), nil)
			return
		}
		a.takenBack(before, ids[done])
		a.dropSnapshot(ids[done])
		answer(tally[:done], 0, "", &feedback{Message: "Undone · " + label})
	case do == roundWhy && last > 0 && done >= 0 && tally[done:done+1] == didNo:
		undo, err := a.roundReason(ids[done], r.PostFormValue(fieldCloseReason))
		if undo == nil {
			answer(tally, last, err, nil)
			return
		}
		answer(tally, undo.seq, err, &feedback{Message: undo.Label, Undo: undo, moved: ids[done]})
	case do == didSkip && len(tally) < len(ids):
		answer(tally+didSkip, 0, "", nil)
	case len(tally) < len(ids) && slices.Contains([]string{didFollow, didLater, didNo, didQuiet}, do):
		fb, problem := a.roundDo(r, ids[len(tally)], do)
		if fb.Undo == nil {
			answer(tally, last, problem, nil)
			return
		}
		answer(tally+do, fb.Undo.seq, problem, &fb)
	default:
		answer(tally, last, "", nil)
	}
}

// roundDo makes the one change a button asks for. With no Undo nothing was made, and problem says
// why; with one it is a warning.
func (a *app) roundDo(r *http.Request, id, do string) (fb feedback, problem string) {
	now, problem := a.current(id)
	if problem != "" {
		return fb, problem
	}
	if !schedule.FollowUpStatus(now.Status) || r.PostFormValue(fieldSeen) != seenAt(id, now.Status) {
		return fb, changedElsewhere("Nothing was changed", now.Status, name(id, now))
	}
	company := name(id, now)
	target := undoTarget{moved: id}
	switch do {
	case didFollow:
		target = undoTarget{followedUp: id}
	case didLater:
		target = undoTarget{edited: id}
	}
	var err error
	said := ""
	undo := a.undoLog.changeOf(target, func() (string, undoFunc) {
		label, wrote := "", false
		switch do {
		case didFollow:
			label = company + " · Follow-up recorded"
			wrote, err = a.session.RecordFollowUp(now)
		case didLater:
			at := store.Today(a.clock()).AddDate(0, 0, remindIn).Format(time.DateOnly)
			label, said = company+" · Reminder set", "Reminder set for "+a.dayWords(at)+"."
			step := store.NextStep{At: at, What: labelChase}
			var back undoFunc
			back, err = a.saveMeta(r, now, tracker.EditPlan{Patch: tracker.EditPatch{NextStep: &tracker.NextStepChange{To: &step}}})
			if back != nil {
				return label, back
			}
		default:
			label = company + " · Moved to " + store.StatusRejected
			var result store.MoveResult
			result, err = a.session.Move(now, store.StatusRejected, tracker.MoveOptions{})
			if wrote = result.Wrote; wrote && do == didQuiet {
				if _, why := a.session.SetCloseReason([]store.Application{now}, noReply); why != nil {
					err = why
				}
			}
		}
		if !wrote {
			return "", nil
		}
		return label, a.sessionUndo(company)
	})
	switch {
	case err != nil:
		problem = upperFirst(a.problem(err))
	case undo == nil:
		problem = "Nothing was changed. " + company + " may already have a follow-up today."
	}
	fb = feedback{Undo: undo, said: said}
	if undo != nil {
		fb.Message = undo.Label
	}
	if target.moved != "" {
		fb.moved = id
	} else {
		fb.changed = id
	}
	return fb, problem
}

// roundReason records why one that said no did. Undo then takes back the whole of it, as it is
// part of the same change.
func (a *app) roundReason(id, reason string) (*undoAction, string) {
	now, problem := a.current(id)
	if problem != "" {
		return nil, problem
	}
	if now.Status != store.StatusRejected {
		return nil, changedElsewhere("Not saved", now.Status, name(id, now))
	}
	var written []string
	var err error
	undo := a.undoLog.changeOf(undoTarget{moved: id}, func() (string, undoFunc) {
		if written, err = a.session.SetCloseReason([]store.Application{now}, reason); len(written) == 0 {
			return "", nil
		}
		return name(id, now) + " · Moved to " + store.StatusRejected, a.sessionUndo(name(id, now))
	})
	if err != nil {
		problem = upperFirst(a.problem(err))
	}
	return undo, problem
}

// ---- the end of a search

const (
	closeSearchPath = "/close-search"
	stillOpenShown  = 20
)

// leftOpen is what accepting a job left open.
type leftOpen struct {
	Won          store.Application
	Sent, Unsent []store.Application
}

// closeSearchView is the dialog that closes everything else.
type closeSearchView struct {
	Won, Does string
	Tell      []openRow
	IDs       []string
	Actions   dialogActions
}

// openRow is one Application a search left open.
type openRow struct {
	link
	Sub, Email, Person string
	Withdraw           todayAction
}

func (a *app) closeSearchRoutes(r router, t *template.Template) {
	r.get(closeSearchPath, func(w http.ResponseWriter, _ *http.Request) {
		left, ok := a.searchLeft()
		if !ok {
			draw(w, t, "feedback", feedback{Message: "Nothing else is open."})
			return
		}
		draw(w, t, "close-search", a.closeSearchForm(left))
	})
	r.post(closeSearchPath, func(w http.ResponseWriter, q *http.Request) { a.closeSearch(w, q, t) })
}

func (a *app) searchLeft() (leftOpen, bool) {
	apps, err := a.applications(false)
	if err != nil {
		return leftOpen{}, false
	}
	ending := tracker.EndingFor(apps, a.clock())
	sent, unsent := ending.Left(apps)
	return leftOpen{Won: ending.Won, Sent: sent, Unsent: unsent}, len(sent)+len(unsent) > 0
}

func (a *app) closeSearchForm(left leftOpen) closeSearchView {
	v := closeSearchView{Won: name(a.id(left.Won.Folder), left.Won), Actions: dialogActions{Commit: wordCloseSearch}}
	var does []string
	if n := len(left.Sent); n > 0 {
		does = append(does, "withdraw from the "+strconv.Itoa(n)+" you sent")
	}
	if n := len(left.Unsent); n > 0 {
		does = append(does, "dismiss the "+strconv.Itoa(n)+" you never sent")
	}
	v.Does = strings.Join(does, " and ")
	env, _ := a.env()
	events := a.workEvents()
	for _, x := range left.Sent {
		if x.Status != store.StatusApplied {
			v.Tell = append(v.Tell, a.openRow(x, events[x.Folder], env, false))
		}
	}
	for _, x := range slices.Concat(left.Sent, left.Unsent) {
		v.IDs = append(v.IDs, a.id(x.Folder))
	}
	return v
}

// openRow words one Application left open. full says its Status first and offers to withdraw.
func (a *app) openRow(x store.Application, events []store.ApplicationEvent, env tracker.Env, full bool) openRow {
	id := a.id(x.Folder)
	row := openRow{link: link{Label: name(id, x), Href: a.home(x).Href}}
	next := ""
	for _, i := range tracker.DatedFor(x, events, env) {
		if !i.Passed(env.Now) && i.Kind != tracker.DatedCloses && i.Kind != tracker.DatedExpiry {
			next = strings.TrimRight(i.Title, ". ") + ", " + withDay(i.Day, env.Now)
			break
		}
	}
	switch {
	case full && next != "":
		row.Sub = x.Status + ". " + next
	case full:
		row.Sub = x.Status
		if since, ok := tracker.LastContact(x, events, env.Now); ok {
			if days := schedule.DaysBetween(since, store.Today(env.Now)); days > 0 {
				row.Sub += ", silent for " + plural(days, "day", "days")
			} else {
				row.Sub += ", in touch today"
			}
		}
	case x.Status == store.StatusOffer:
		row.Sub = "Made you an offer"
	case next != "":
		row.Sub = next
	default:
		row.Sub = x.Status
	}
	if len(x.Contacts) > 0 {
		row.Person, row.Email = x.Contacts[0].Name, x.Contacts[0].Email
		if !full && row.Person != "" {
			row.Sub += ". " + row.Person
		}
	}
	if row.Person == "" {
		row.Person = row.Label
	}
	// The dialog asks what becomes of anything booked; without, it is one step.
	row.Withdraw = todayAction{ID: "withdraw-" + id, Label: "Withdraw", Name: "Withdraw from " + row.Label,
		Get: a.addressOf(movePath, fieldApp, id, fieldTo, store.StatusWithdrawn, fieldOpened, modeOnly, fieldCloseReason, store.CloseReasonTookOffer)}
	if !schedule.NextStepBooked(x, env.Now) {
		row.Withdraw.Get, row.Withdraw.Post = "", a.path(movePath)
		row.Withdraw.Fields = []hiddenField{{Name: fieldApp, Value: id}, {Name: fieldTo, Value: store.StatusWithdrawn}, {Name: fieldSeen, Value: seenAt(id, x.Status)},
			{Name: fieldCloseReason, Value: store.CloseReasonTookOffer}}
	}
	return row
}

// closeSearch is POST /close-search. Only those the dialog counted are closed.
func (a *app) closeSearch(w http.ResponseWriter, r *http.Request, t *template.Template) {
	before := a.viewing(r)
	_ = r.ParseForm()
	left, _ := a.searchLeft()
	other := func(x store.Application) bool { return !slices.Contains(r.PostForm[fieldPick], a.id(x.Folder)) }
	sent, unsent := slices.DeleteFunc(left.Sent, other), slices.DeleteFunc(left.Unsent, other)
	var reached []tracker.BulkMoved
	var err error
	const label = "Closed the search"
	undo := a.undoLog.change(func() (string, undoFunc) {
		if reached, err = a.session.CloseSearch(sent, unsent); wroteBulk(reached) == 0 {
			return "", nil
		}
		return label, a.bulkUndo(label)
	})
	withdrew := 0
	for _, m := range reached {
		if m.Wrote && !m.App.Unsent() {
			withdrew++
		}
	}
	var did []string
	if withdrew > 0 {
		did = append(did, "withdrew from "+strconv.Itoa(withdrew))
	}
	if n := wroteBulk(reached) - withdrew; n > 0 {
		did = append(did, "dismissed "+strconv.Itoa(n))
	}
	a.answerBulk(w, t, before, undo, "Search closed. "+upperFirst(strings.Join(did, ", "))+".", err, "Nothing else is open.")
}

const wordCloseSearch = "Close the search"
