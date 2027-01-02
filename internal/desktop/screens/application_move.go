package screens

import (
	"cmp"
	"errors"
	"html/template"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/schedule"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// The Status changes of a record: the Move dialog, Dismiss, Followed up today and their
// Undo. internal/tracker's Session decides what is allowed and makes every change; this file
// draws the question, reads the answer and redraws the list the Owner was on.

// The fields a move's forms send.
const (
	fieldApp           = "app"
	fieldTo            = "to"
	fieldForce         = "force"
	fieldCloseReason   = "close_reason"
	fieldReasonSeen    = "close_reason_seen" // the close reason as the dialog showed it
	fieldApplicationID = "application_id"
	fieldPlan          = "plan"
	fieldBooked        = "booked" // the appointment as the dialog showed it
	fieldNewAt         = "new_at"
	fieldNewWhat       = "new_what"

	planKeep       = "keep"
	planReschedule = "reschedule"
	planClear      = "clear"
)

// notInWorkspace answers an id that names no Application here.
const notInWorkspace = "Nothing was changed · that Application is not in this Workspace."

// unseen answers a move or Dismiss whose form did not say what Status it showed, so whether
// the Application moved on since cannot be told.
const unseen = "Nothing was changed · that form is out of date. Reload the page and try again."

// moveRoutes registers the Status changes. t draws the list screens, whose parts a change
// answers with.
func (a *app) moveRoutes(r router, t *template.Template) {
	r.get("/move", func(w http.ResponseWriter, q *http.Request) { a.moveDialog(w, q, t) })
	r.get("/move/when", a.moveWhen)
	r.post("/move", func(w http.ResponseWriter, q *http.Request) { a.move(w, q, t) })
	r.post("/move/dismiss", func(w http.ResponseWriter, q *http.Request) { a.dismiss(w, q, t) })
	r.post("/move/followed-up", func(w http.ResponseWriter, q *http.Request) { a.followedUp(w, q, t) })
}

// CanDismiss reports that the record takes Dismiss, a Lead or Draft.
func (v recordView) CanDismiss() bool { return v.App != nil && v.App.Unsent() }

// CanFollowUp reports that the record takes a follow-up.
func (v recordView) CanFollowUp() bool { return v.App != nil && schedule.FollowUpStatus(v.App.Status) }

// Seen is the Status the record shows, as Dismiss carries it back (moveForm.Seen).
func (v recordView) Seen() string { return seenAt(v.ID, v.App.Status) }

// FollowUpIsDue reports that the record's main date is a follow-up that is due.
func (v recordView) FollowUpIsDue() bool { return v.Timing.Heading == followUpDue }

// The values of the Move dialog's parts. The targets, the close reason and the sent files
// each stand alone, for a dialog about several Applications too.

// moveOption is one Status a move can go to. Href draws the dialog again for it.
type moveOption struct {
	Status, Href, Label string
	Checked             bool
}

// moveTargets are the Statuses offered: the likely next steps, then the others behind a
// disclosure, open when the chosen one is in it.
type moveTargets struct {
	Likely, Other []moveOption
	OtherOpen     bool
}

func stageTarget(status string) string {
	if status == store.StatusDraft {
		return status
	}
	if store.ClosedStatus(status) {
		return "Closed · " + status
	}
	return tracker.Stage(store.Application{Status: status})
}

// targetsOf marks chosen among likely and other; href is the dialog's own address.
func targetsOf(likely, other []string, chosen, href string) moveTargets {
	mark := func(statuses []string) (out []moveOption) {
		for _, s := range statuses {
			out = append(out, moveOption{Status: s, Label: stageTarget(s), Href: href, Checked: s == chosen})
		}
		return out
	}
	return moveTargets{Likely: mark(likely), Other: mark(other), OtherOpen: slices.Contains(other, chosen)}
}

// closeReasonInput is the optional close reason, with the suggested ones.
type closeReasonInput struct {
	Value     string
	Suggested []choice
}

func closeReasonOf(value string) *closeReasonInput {
	in := &closeReasonInput{Value: value}
	for _, r := range store.CloseReasons {
		in.Suggested = append(in.Suggested, choice{Value: r, Label: tracker.CloseReasonLabel(r)})
	}
	return in
}

// sentFiles lists what a move to Applied copies for one kind of file.
type sentFiles struct {
	Document string
	Names    []string
}

// sentPlan is what a move to Applied would record for one Application. Kept means a sent/
// is there already: it stays when it has the same files.
type sentPlan struct {
	Kept     bool
	Files    []sentFiles
	Missing  string // the Documents with no file, in words
	NotReady bool   // the Owner is asked first
}

func sentPlanOf(a store.Application) sentPlan {
	p := sentPlan{Kept: a.HasSent, NotReady: tracker.NeedsForce(a, store.StatusApplied)}
	coverage := tracker.CoverageOf(a)
	p.Missing = missingNames(coverage)
	documents := coverage.Documents
	if a.ResumeOnly && (a.AttachedCoverLetter != nil || a.CoverLetterBuilt) {
		documents = append(documents, tracker.DocumentCoverage{Document: store.AttachedCoverLetter, Attached: a.AttachedCoverLetter})
	}
	listed := make(map[string]bool)
	for i, d := range documents {
		files := sentFiles{Document: documentLabels[d.Document]}
		if i >= coverage.Need() {
			files.Document += " · Optional"
		}
		if d.Attached != nil {
			files.Names = append(files.Names, store.DisplayText(d.Attached.Name)+" · attached")
		}
		if name := a.CurrentBuiltPDF(d.Document); name != "" {
			files.Names = append(files.Names, store.DisplayText(name)+" · built PDF")
			listed[name] = true
		}
		p.Files = append(p.Files, files)
	}
	other := sentFiles{Document: "Other PDFs"}
	for _, name := range a.PDFsToFreeze() {
		if !listed[name] {
			other.Names = append(other.Names, store.DisplayText(name))
		}
	}
	if len(other.Names) > 0 {
		p.Files = append(p.Files, other)
	}
	return p
}

// appointmentInput asks what becomes of a booked next step. Nothing is preselected.
type appointmentInput struct {
	Label, Seen, Plan string
	At, What          field
	Echo              string // the new date as understood
}

// seenStep is a next step as the dialog carries it, to tell whether it changed since.
func seenStep(n *store.NextStep) string { return n.At + " " + n.What }

// moveForm is the Move dialog of one Application.
type moveForm struct {
	Title, App, Current, Target string
	// Seen is the Status the dialog shows, carried back as the bulk dialog carries its
	// picks', so a move of one that changed since is refused. ReasonSeen is the close
	// reason it opened with, so one changed since is not written over.
	Seen, ReasonSeen string
	Targets          moveTargets
	Sent             *sentPlan
	Force            bool // ticked by the Owner, and something else was refused
	ApplicationID    *field
	Reason           *closeReasonInput
	Appointment      *appointmentInput
	// Carried is what was typed for another target, kept until that one is chosen again.
	Carried []hiddenField
	Typed   bool // carried text that closing asks about
	Focus   string
	Actions dialogActions
}

// Where the dialog puts the cursor: the chosen Status, else what a refusal asks for. A
// field with an error of its own takes it itself.
const (
	focusTarget = "target"
	focusForce  = "force"
	focusPlan   = "plan"
)

// offered is where a can move from the dialog: internal/tracker's targets, the likely next
// steps first, less any its bulk rules leave this Application out of (Dismissed, once it
// is sent).
func offered(a store.Application) (likely, other []string) {
	targets, n := tracker.MoveTargets(a)
	for i, t := range targets {
		if len(tracker.PlanBulk([]store.Application{a}, t).Apps) == 0 {
			continue
		}
		if i < n {
			likely = append(likely, t)
		} else {
			other = append(other, t)
		}
	}
	return likely, other
}

// moveFormFor draws the dialog for a, with values as the Owner left them and the target
// they chose, else the first. refusal says why the last try was refused.
func (a *app) moveFormFor(now store.Application, values url.Values, refusal string) moveForm {
	id := a.id(now.Folder)
	company := name(id, now)
	likely, other := offered(now)
	all := slices.Concat(likely, other)
	target := values.Get(fieldTo)
	if !slices.Contains(all, target) && len(all) > 0 {
		target = all[0]
	}
	f := moveForm{Title: "Move " + company, App: id, Current: now.Status, Target: target, Seen: seenAt(id, now.Status),
		Targets: targetsOf(likely, other, target, a.path("/move")), Actions: dialogActions{Commit: "Move to " + target, Error: refusal}}
	if f.ReasonSeen = values.Get(fieldReasonSeen); !values.Has(fieldReasonSeen) && store.ClosedStatus(now.Status) {
		f.ReasonSeen = now.CloseReason
	}
	if refusal == "" {
		f.Focus = focusTarget
	}
	if target == store.StatusApplied {
		f.Actions.Commit = "Mark as applied"
		plan := sentPlanOf(now)
		f.Sent = &plan
		f.ApplicationID = &field{ID: "move-application-id", Name: fieldApplicationID, Label: "Employer’s application ID · optional",
			Value: values.Get(fieldApplicationID)}
	}
	if store.ClosedStatus(target) {
		reason := values.Get(fieldCloseReason)
		if !values.Has(fieldCloseReason) && store.ClosedStatus(now.Status) {
			reason = now.CloseReason
		}
		f.Reason = closeReasonOf(reason)
	}
	for _, typed := range []struct {
		name  string
		shown bool
	}{{fieldApplicationID, f.ApplicationID != nil}, {fieldCloseReason, f.Reason != nil}} {
		value := values.Get(typed.name)
		f.Typed = f.Typed || value != ""
		if value != "" && !typed.shown {
			f.Carried = append(f.Carried, hiddenField{Name: typed.name, Value: value})
		}
	}
	// One no longer booked is still asked about while a new date for it is being typed.
	if booked := schedule.NextStepBooked(now, a.clock()); booked || values.Get(fieldPlan) == planReschedule {
		step := &store.NextStep{}
		env, _ := a.env()
		label, seen := "No longer booked", ""
		if booked {
			step = now.NextStep
			label, seen = join([]string{day(step.Day(), env.Now), step.Time(), step.What}), seenStep(step)
		}
		in := &appointmentInput{
			Label: label, Seen: seen, Plan: values.Get(fieldPlan),
			At:   field{ID: "move-new-at", Name: fieldNewAt, Label: "New date and time", Value: values.Get(fieldNewAt), Hint: tracker.DateHint},
			What: field{ID: "move-new-what", Name: fieldNewWhat, Label: "What", Value: values.Get(fieldNewWhat)},
		}
		if !values.Has(fieldNewAt) {
			in.At.Value = strings.Replace(step.At, "T", " ", 1)
		}
		if !values.Has(fieldNewWhat) {
			in.What.Value = step.What
		}
		in.Echo = echoStep(in.At.Value, env.Now)
		f.Appointment = in
	}
	return f
}

// current reads the Application an id names, as it is on disk now. problem says why it
// cannot be changed, without quoting any file.
func (a *app) current(id string) (now store.Application, problem string) {
	folder := a.folderOf(id)
	if folder == "" || !store.MetaInJobs(a.workspace.Root(), folder) {
		return store.Application{}, notInWorkspace
	}
	read, err := a.workspace.Rescan(folder)
	switch {
	case err != nil:
		return store.Application{}, "Nothing was changed · " + a.problem(err)
	case read == nil:
		return store.Application{}, "Nothing was changed · its folder is gone."
	case read.Malformed != nil:
		return store.Application{}, "Nothing was changed · " + a.problem(read.Malformed)
	}
	return *read, ""
}

// problem is an error in words to show: a file that cannot be read is named, never quoted.
func (a *app) problem(err error) string {
	var parse *store.ParseError
	if errors.As(err, &parse) {
		file, line := a.unreadableAt(store.Application{Malformed: parse})
		if line > 0 {
			return "can’t read " + file + " · line " + strconv.Itoa(line)
		}
		return "can’t read " + file
	}
	return store.DisplayText(err.Error())
}

// warning ends the message of a change that was made with the outcome err: what the Owner should
// know of it, or nothing.
func (a *app) warning(err error) string {
	if !store.Made(err) {
		return ""
	}
	return " · " + a.problem(err)
}

// moveDialog is GET /move?app=…, with to= the target to show. It writes nothing.
func (a *app) moveDialog(w http.ResponseWriter, r *http.Request, t *template.Template) {
	q := r.URL.Query()
	now, problem := a.current(q.Get(fieldApp))
	if problem != "" {
		draw(w, t, "feedback", feedback{Message: problem})
		return
	}
	draw(w, t, "move-dialog", a.moveFormFor(now, q, ""))
}

// moveWhen is GET /move/when?new_at=…: the typed date as understood, or nothing.
func (a *app) moveWhen(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", htmlType)
	// Only a parsed date and our own words reach the page.
	_, _ = io.WriteString(w, template.HTMLEscapeString(echoStep(r.URL.Query().Get(fieldNewAt), a.clock())))
}

// echoStep is a typed date and time as internal/tracker reads it, "19 Dec 2026 · 15:00 · In 5
// days", or "".
func echoStep(typed string, now time.Time) string {
	at, ok := tracker.ParseNextStepAt(typed, now)
	if !ok {
		return ""
	}
	step := store.NextStep{At: at}
	date, err := time.Parse(time.DateOnly, step.Day())
	if err != nil {
		return ""
	}
	return join([]string{date.Format("2 Jan 2006"), step.Time(), relative(step.Day(), now)})
}

// bookingChoice reads what the Owner chose for now's appointment. refusal is set when the
// move must not be made yet; newAt marks that it is about the new date.
func (a *app) bookingChoice(now store.Application, r *http.Request) (change *tracker.NextStepChange, refusal string, newAt bool) {
	plan := r.PostFormValue(fieldPlan)
	booked := schedule.NextStepBooked(now, a.clock())
	if booked {
		switch {
		case r.PostFormValue(fieldBooked) != seenStep(now.NextStep):
			return nil, "The appointment changed since this was opened. Check it and choose again.", false
		case plan != planKeep && plan != planReschedule && plan != planClear:
			return nil, "Choose Keep, Reschedule or Clear for the appointment.", false
		}
	}
	switch plan {
	case planClear:
		return &tracker.NextStepChange{}, "", false
	case planReschedule:
		at, ok := tracker.ParseNextStepAt(r.PostFormValue(fieldNewAt), a.clock())
		if !ok {
			return nil, "Enter a real date, with a time if there is one: " + tracker.DateHint + " · fri 9:00", true
		}
		step := store.NextStep{At: at, What: strings.TrimSpace(r.PostFormValue(fieldNewWhat))}
		if booked && step.At == now.NextStep.At && step.What == now.NextStep.What {
			return nil, "Enter a different date, time or note, or choose Keep.", true
		}
		return &tracker.NextStepChange{To: &step}, "", false
	}
	return nil, "", false
}

// move is POST /move: the Status the dialog chose, with what goes along with it. The
// Application is read again first, and one whose Status changed while the dialog was open
// is left as it is and named, as a bulk move leaves it: the Session is given the Status the
// dialog showed, so a change made after this read is refused too.
func (a *app) move(w http.ResponseWriter, r *http.Request, t *template.Template) {
	if tooMuchText(w, r) {
		return
	}
	before := a.viewing(r)
	// A move with nothing left to do here closes the dialog, unless text would go with it.
	stop := func(message string) {
		if typedInMove(r.PostForm) {
			keepForm(w, message)
			return
		}
		a.answerChange(w, t, before, feedback{Message: message})
	}
	now, problem := a.current(r.PostFormValue(fieldApp))
	if problem != "" {
		stop(problem)
		return
	}
	id := a.id(now.Folder)
	company, to := name(id, now), r.PostFormValue(fieldTo)
	shown, seen := shownAt(now, id, seenStatuses(r.PostFormValue(fieldSeen)))
	already := company + " · Already " + now.Status + ". Nothing more was written."
	switch {
	case to == now.Status:
		stop(already)
		return
	case !seen:
		stop(unseen)
		return
	case shown.Status != now.Status:
		stop(changedElsewhere("Not moved", now.Status, company))
		return
	}
	refuse := func(why, focus string) {
		if current, problem := a.current(id); problem == "" {
			now = current
		}
		f := a.moveFormFor(now, r.PostForm, why)
		if focus == fieldNewAt && f.Appointment != nil {
			f.Appointment.At.Error = why
		}
		f.Focus, f.Force = focus, r.PostFormValue(fieldForce) != ""
		draw(w, t, "move-dialog", f)
	}
	if likely, other := offered(now); !slices.Contains(likely, to) && !slices.Contains(other, to) {
		refuse(company+" can’t move to that Status. Only Leads and Drafts can be dismissed.", focusTarget)
		return
	}
	booking, why, newAt := a.bookingChoice(now, r)
	if why != "" {
		focus := focusPlan
		if newAt {
			focus = fieldNewAt
		}
		refuse(why, focus)
		return
	}
	options := tracker.MoveOptions{
		Force:         r.PostFormValue(fieldForce) != "",
		ApplicationID: strings.TrimSpace(r.PostFormValue(fieldApplicationID)),
		NextStep:      booking,
	}
	if to != store.StatusApplied {
		options.Force, options.ApplicationID = false, "" // the dialog asks for these on Applied only
	}

	var result store.MoveResult
	var err, reasonErr error
	undo := a.undoLog.changeOf(undoTarget{moved: id}, func() (string, undoFunc) {
		result, err = a.session.Move(shown, to, options)
		if !result.Wrote {
			return "", nil
		}
		if store.ClosedStatus(to) && r.PostForm.Has(fieldCloseReason) {
			was := ""
			if store.ClosedStatus(now.Status) {
				was = now.CloseReason
			}
			// A reason left as the dialog showed it is not the Owner's to write: one changed
			// since stays.
			reason := strings.TrimSpace(r.PostFormValue(fieldCloseReason))
			if reason != was && reason != r.PostFormValue(fieldReasonSeen) {
				_, reasonErr = a.session.SetCloseReason([]store.Application{now}, reason)
			}
		}
		return company + " · Moved to " + to, a.sessionUndo(company)
	})

	var changed *tracker.ChangedError
	var notReady *tracker.NotReadyError
	switch {
	case result.Wrote:
	case errors.As(err, &notReady):
		refuse(notReady.Error()+". Tick the box to mark it Applied anyway.", focusForce)
		return
	case errors.As(err, &changed) && changed.Status == to:
		stop(company + " · Already " + to + ". Nothing more was written.")
		return
	case errors.As(err, &changed):
		stop(changedElsewhere("Not moved", changed.Status, company))
		return
	case err != nil:
		refuse("Not moved · "+a.problem(err), focusTarget)
		return
	default:
		stop(already)
		return
	}

	message := company + " · Moved to " + to
	if result.KeptSent {
		message += " (earlier sent copy kept, as it has the same files)"
	}
	if result.SetAside != "" {
		message += " · the earlier sent copy is now in " + result.SetAside
	}
	switch {
	case err != nil && !store.Made(err):
		message += " · the appointment was not changed: " + a.problem(err)
	case booking != nil && booking.To == nil:
		message += " · appointment cleared"
	case booking != nil:
		message += " · appointment moved"
	}
	if reasonErr != nil && !store.Made(reasonErr) {
		message += " · close reason not saved: " + a.problem(reasonErr)
	}
	message += cmp.Or(a.warning(reasonErr), a.warning(err))
	a.answerChange(w, t, before, feedback{Message: message, Undo: undo, moved: id})
}

// typedInMove reports whether the Move dialog sent text that closing it would lose.
func typedInMove(form url.Values) bool {
	return form.Get(fieldApplicationID) != "" || form.Get(fieldCloseReason) != form.Get(fieldReasonSeen) ||
		form.Get(fieldPlan) == planReschedule
}

// changedElsewhere is the answer to a change refused because another program changed the
// Application since the Owner saw it: what was not done, where it is now and whose it is.
func changedElsewhere(notDone, status, company string) string {
	if status == "" {
		return notDone + " · its folder is gone · " + company
	}
	return notDone + " · changed to " + status + " elsewhere · " + company
}

// seenAt is the seen field of a form that shows the Application id at status: the bulk
// dialog's encoding, for one.
func seenAt(id, status string) string { return url.Values{id: {status}}.Encode() }

// shownAt is a as a form showed it: at the Status its seen field carries for id, so that
// internal/tracker's Session, told where the Owner saw it, refuses one that moved on. ok is false
// when the form carried none for id. A malformed one is left as it is: the store refuses it
// either way.
func shownAt(a store.Application, id string, seen map[string]string) (shown store.Application, ok bool) {
	was, ok := seen[id]
	if ok && a.Malformed == nil {
		a.Status = was
	}
	return a, ok
}

// dismiss is POST /move/dismiss: a Lead or Draft to Dismissed at once. One with an
// appointment gets the Move dialog instead, which asks what becomes of it.
func (a *app) dismiss(w http.ResponseWriter, r *http.Request, t *template.Template) {
	before := a.viewing(r)
	now, problem := a.current(r.PostFormValue(fieldApp))
	if problem != "" {
		a.answerChange(w, t, before, feedback{Message: problem})
		return
	}
	id := a.id(now.Folder)
	company := name(id, now)
	shown, seen := shownAt(now, id, seenStatuses(r.PostFormValue(fieldSeen)))
	already := feedback{Message: company + " · Already Dismissed. Nothing more was written."}
	switch {
	case now.Status == store.StatusDismissed:
		a.answerChange(w, t, before, already)
		return
	case !seen:
		a.answerChange(w, t, before, feedback{Message: unseen})
		return
	case shown.Status != now.Status:
		a.answerChange(w, t, before, feedback{Message: changedElsewhere("Not dismissed", now.Status, company)})
		return
	}
	if now.Unsent() && schedule.NextStepBooked(now, a.clock()) {
		w.Header().Set("HX-Retarget", "#dialog-body")
		w.Header().Set("HX-Reswap", "innerHTML")
		draw(w, t, "move-dialog", a.moveFormFor(now, url.Values{fieldTo: {store.StatusDismissed}}, ""))
		return
	}
	var result store.MoveResult
	var err error
	undo := a.undoLog.changeOf(undoTarget{moved: id}, func() (string, undoFunc) {
		result, err = a.session.Dismiss(shown)
		if !result.Wrote {
			return "", nil
		}
		return company + " · Dismissed", a.sessionUndo(company)
	})
	var changed *tracker.ChangedError
	switch {
	case result.Wrote:
		a.answerChange(w, t, before, feedback{Message: company + " · Dismissed" + a.warning(err), Undo: undo, moved: id})
	case errors.As(err, &changed) && changed.Status == store.StatusDismissed, err == nil:
		a.answerChange(w, t, before, already)
	case errors.As(err, &changed):
		a.answerChange(w, t, before, feedback{Message: changedElsewhere("Not dismissed", changed.Status, company)})
	default:
		a.answerChange(w, t, before, feedback{Message: company + " · Not dismissed · " + a.problem(err)})
	}
}

// followedUp is POST /move/followed-up: the Owner followed up today.
func (a *app) followedUp(w http.ResponseWriter, r *http.Request, t *template.Template) {
	before := a.viewing(r)
	id := r.PostFormValue(fieldApp)
	now, problem := a.current(id)
	if problem != "" {
		a.answerChange(w, t, before, feedback{Message: problem, failedFollowUp: id})
		return
	}
	company := name(a.id(now.Folder), now)
	var recorded bool
	var err error
	undo := a.undoLog.changeOf(undoTarget{followedUp: id}, func() (string, undoFunc) {
		recorded, err = a.session.RecordFollowUp(now)
		if !recorded {
			return "", nil
		}
		return company + " · Follow-up recorded", a.sessionUndo(company)
	})
	switch {
	case err != nil && !store.Made(err):
		a.answerChange(w, t, before, feedback{failedFollowUp: id, Message: company + " · Follow-up not recorded · " + a.problem(err)})
	case !recorded:
		a.answerChange(w, t, before, feedback{Message: company + " · A follow-up is already recorded today."})
	default:
		message := company + " · Follow-up recorded"
		if before != nil && before.spec == todayList && !a.followUpsLeft(id) {
			message += " · All follow-ups recorded"
		}
		message += a.warning(err)
		a.answerChange(w, t, before, feedback{Message: message, Undo: undo})
	}
}

// followUpsLeft reports that Today still holds a follow-up.
func (a *app) followUpsLeft(changedID string) bool {
	a.dropSnapshot(changedID)
	apps, err := a.applications(false)
	if err != nil {
		return true // nothing is claimed about what could not be read
	}
	env, _ := a.env()
	return slices.ContainsFunc(tracker.TodayFor(apps, env).Due, func(i tracker.TodayItem) bool { return i.Kind == tracker.TodayFollowUp })
}

// sessionUndo takes back the Session's last change, which is the one just made about who.
// It is called while that change is being recorded.
func (a *app) sessionUndo(who string) undoFunc {
	depth := a.session.UndoCount()
	return func() (string, error) {
		if a.session.UndoCount() != depth {
			return "", lostUndo(who + " · Not undone · another change was made after it.")
		}
		result, err := a.session.Undo()
		if errors.Is(err, tracker.ErrNothingToUndo) || len(result.Items) == 0 {
			return "", lostUndo(who + " · Not undone · there is nothing left to undo.")
		}
		u := result.Items[0]
		switch {
		case u.Gone:
			return "", lostUndo(who + " · Not undone · its folder is gone.")
		case u.Changed && u.FollowUp:
			return "", lostUndo(who + " · Not undone · another follow-up was recorded since.")
		case u.Changed && u.Edit:
			return "", lostUndo(who + " · Not undone · " + u.ChangedFile + " changed since you saved it.")
		case u.Changed:
			return "", lostUndo(who + " · Not undone · it was moved, or its sent copy changed, since the move.")
		case store.Made(err):
			return "", err
		case err != nil && u.Wrote:
			return "", errors.New(who + " · The Status is back, but not all of it was undone: " + a.problem(err) + ". Undo again to finish.")
		case err != nil:
			return "", errors.New(who + " · Not undone · " + a.problem(err))
		case u.SentSetAside:
			return "its sent copy set aside", nil
		}
		return "", nil
	}
}

// viewed is the list the Owner was on when they made a change, and the rows it showed.
type viewed struct {
	spec  *listSpec
	state listState
	rows  []string // Application ids, in the order shown
}

// viewing reads the list the Owner is on from the address htmx sends with a request, before
// the change is made. It is nil for any other address.
func (a *app) viewing(r *http.Request) *viewed {
	u, err := url.Parse(r.Header.Get("HX-Current-URL"))
	if err != nil {
		return nil
	}
	i := slices.IndexFunc(listSpecs, func(s *listSpec) bool { return a.path(s.screen.Path) == u.Path })
	if i < 0 {
		return nil
	}
	apps, err := a.applications(false)
	if err != nil {
		return nil
	}
	v := &viewed{spec: listSpecs[i], state: listSpecs[i].readState(u.Query())}
	env, ws := a.env()
	data := a.buildList(v.spec, v.state, apps, env, ws, listParts{Queue: true}, false)
	v.rows = rowIDs(data)
	v.state.app, v.state.auto = data.Record, data.Head.Auto
	return v
}

func rowIDs(data listPageData) (ids []string) {
	for _, row := range slices.Concat(data.Rows, data.Expired) {
		ids = append(ids, row.App)
	}
	if data.ClosedOpen {
		for _, row := range data.Closed {
			ids = append(ids, row.App)
		}
	}
	return ids
}

// neighbour is the row to choose when chosen has left the list: the first after it in the
// old order that is still there, else the nearest before it, else "".
func neighbour(was, is []string, chosen string) string {
	at := slices.Index(was, chosen)
	if at < 0 {
		return ""
	}
	for _, id := range was[at+1:] {
		if slices.Contains(is, id) {
			return id
		}
	}
	for i := at - 1; i >= 0; i-- {
		if slices.Contains(is, was[i]) {
			return was[i]
		}
	}
	return ""
}

// moveAnswer is a POST's reply: the list as it is now, out of band, and the message.
type moveAnswer struct {
	Page     *page
	Feedback feedback
}

// answerChange writes a POST's reply: the list the Owner was on with its filters, the next
// sensible row chosen when theirs has left it, and the message. The reply's own target is
// left empty, which closes the dialog.
func (a *app) answerChange(w http.ResponseWriter, t *template.Template, before *viewed, fb feedback) {
	a.dropSnapshot(fb.moved)
	// The watcher tells every page of a write. Telling them here too would have this page
	// ask for its old address while this reply is still on its way.
	if !a.hub.watching {
		a.hub.broadcast(fullRefresh)
	}
	answer := moveAnswer{Feedback: fb}
	if before != nil {
		apps, err := a.applications(false)
		if err == nil {
			env, ws := a.env()
			state := before.state
			data := a.buildList(before.spec, state, apps, env, ws, wholeList, false)
			if ids := rowIDs(data); state.app != "" && !slices.Contains(ids, state.app) {
				if next := neighbour(before.rows, ids, state.app); next != "" {
					state.app, state.auto = next, false
					data = a.buildList(before.spec, state, apps, env, ws, wholeList, false)
				}
			}
			if fb.failedFollowUp != "" && data.Record == fb.failedFollowUp && data.Pane.CanFollowUp() {
				data.Pane.FollowUpError = fb.Message
				answer.Feedback.Message = ""
			}
			answer.Page = &page{Screen: before.spec.screen, Data: data, OOB: true}
			if id := fb.moved; id != "" && slices.Contains(before.rows, id) {
				answer.Feedback.Where = a.listedElsewhere(id, rowIDs(data))
			}
		}
	}
	draw(w, t, "move-answer", answer)
}

// listedElsewhere is where the Application id is listed now, when rows, the list the Owner
// is on, do not hold it; nil when they do or it cannot be read.
func (a *app) listedElsewhere(id string, rows []string) *link {
	if slices.Contains(rows, id) {
		return nil
	}
	now, problem := a.current(id)
	if problem != "" {
		return nil
	}
	where := a.home(now)
	return &where
}

// undoneTo is where an Undo put the Application id, when the list the Owner is on (r's
// page, read after the Undo) does not hold it; nil for any other.
func (a *app) undoneTo(r *http.Request, id string) *link {
	if id == "" {
		return nil
	}
	view := a.viewing(r)
	if view == nil {
		return nil
	}
	return a.listedElsewhere(id, view.rows)
}
