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

	fieldReplyDay = "reply_day"
	fieldSentOn   = "sent_on"
	// fieldOpened says how the dialog was opened: modeOnly for the one Status a button named, and
	// modeReply for the Owner's answer to an offer.
	fieldOpened = "opened"
	modeOnly    = "only"
	modeReply   = "reply"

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
	r.get(movePath, func(w http.ResponseWriter, q *http.Request) { a.moveDialog(w, q, t) })
	r.get("/move/when", a.moveWhen)
	r.post(movePath, func(w http.ResponseWriter, q *http.Request) { a.move(w, q, t) })
	r.post(correctPath, func(w http.ResponseWriter, q *http.Request) { a.correct(w, q, t) })
	r.post("/move/dismiss", func(w http.ResponseWriter, q *http.Request) { a.dismiss(w, q, t) })
	r.post("/move/followed-up", func(w http.ResponseWriter, q *http.Request) { a.followedUp(w, q, t) })
}

// The values of the Move dialog's parts. The targets, the close reason and the sent files
// each stand alone, for a dialog about several Applications too.

// moveOption is one Status a move can go to, and what it means. Href draws the dialog again
// for it.
type moveOption struct {
	Status, Href, Means string
	Checked             bool
}

// moveTargets are the Statuses offered: the likely next steps, then the others behind a
// disclosure, open when the chosen one is in it.
type moveTargets struct {
	Likely, Other []moveOption
	OtherOpen     bool
}

var statusMeans = map[string]string{
	store.StatusLead: "Worth a look; not decided", store.StatusShortlisted: "You mean to apply", store.StatusDraft: "Preparing documents",
	store.StatusApplied: "You sent it", store.StatusInterviewing: "They asked to talk", store.StatusOffer: "They made an offer",
	store.StatusAccepted: "You said yes", store.StatusRejected: "They said no, or never replied", store.StatusWithdrawn: "You pulled out",
	store.StatusDismissed: "Not pursuing; kept and restorable",
}

// replyMeans are the two answers to an offer.
var replyMeans = map[string]string{store.StatusAccepted: "You said yes", store.StatusWithdrawn: "You said no"}

// targetsOf marks chosen among likely and other; href is the dialog's own address.
func targetsOf(likely, other []string, chosen, href string) moveTargets {
	mark := func(statuses []string) (out []moveOption) {
		for _, s := range statuses {
			out = append(out, moveOption{Status: s, Means: statusMeans[s], Href: href, Checked: s == chosen})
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
	// Mode is how the dialog was opened (fieldOpened). Back is the Status it would return to had
	// this one been recorded by mistake, or "".
	Mode, Back string
	// Seen is the Status the dialog shows, carried back as the bulk dialog carries its
	// picks', so a move of one that changed since is refused. ReasonSeen is the close
	// reason it opened with, so one changed since is not written over.
	Seen, ReasonSeen string
	Targets          moveTargets
	Sent             *sentPlan
	ApplicationID    *field
	Reason           *closeReasonInput
	Appointment      *appointmentInput
	Booked           string // the offer's reply date, which this answers and so clears
	// More is what the new Status wants to know, all of it optional, under MoreHead.
	MoreHead string
	More     []recordField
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
	mode, target := values.Get(fieldOpened), values.Get(fieldTo)
	if mode == modeReply && now.Status == store.StatusOffer {
		likely, other = []string{store.StatusAccepted, store.StatusWithdrawn}, nil
	}
	if !slices.Contains(all, target) {
		target = "" // nothing is chosen for the Owner
	}
	f := moveForm{Title: "Change the Status of " + company, App: id, Current: now.Status, Target: target, Mode: mode, Seen: seenAt(id, now.Status),
		Targets: targetsOf(likely, other, target, a.path(movePath)), Actions: dialogActions{Commit: wordSave, Error: refusal}}
	if target != "" {
		f.Actions.Commit = "Move to " + target
	}
	switch {
	case mode == modeReply:
		f.Title, f.Actions.Commit = "Your reply to "+company, wordSave
		for i := range f.Targets.Likely {
			f.Targets.Likely[i].Means = replyMeans[f.Targets.Likely[i].Status]
		}
	case mode == modeOnly && target == store.StatusRejected:
		f.Title, f.Actions.Commit = company+" said no", wordSave
	case target == "":
		if back, ok := tracker.CorrectTo(now); ok {
			f.Back = back
		}
	}
	if f.ReasonSeen = values.Get(fieldReasonSeen); !values.Has(fieldReasonSeen) && store.ClosedStatus(now.Status) {
		f.ReasonSeen = now.CloseReason
	}
	if refusal == "" {
		f.Focus = focusTarget
	}
	if target == store.StatusApplied {
		f.Actions.Commit = wordApplied
		if mode == modeOnly {
			f.Title = "Record " + company + " as applied"
		}
		plan := sentPlanOf(now)
		f.Sent = &plan
		f.ApplicationID = &field{ID: "move-application-id", Name: fieldApplicationID, Optional: true, Label: "Employer’s application ID",
			Value: values.Get(fieldApplicationID)}
	}
	if store.ClosedStatus(target) {
		reason := values.Get(fieldCloseReason)
		if !values.Has(fieldCloseReason) && store.ClosedStatus(now.Status) {
			reason = now.CloseReason
		}
		f.Reason = closeReasonOf(reason)
	}
	f.MoreHead, f.More = a.moreFor(now, target)
	shown := make(map[string]bool, len(f.More))
	for i := range f.More {
		x := &f.More[i]
		x.Value, shown[x.Name] = values.Get(x.Name), true
	}
	type typed struct {
		name  string
		shown bool
	}
	fields := []typed{{fieldApplicationID, f.ApplicationID != nil}, {fieldCloseReason, f.Reason != nil}}
	for _, n := range moreNames {
		fields = append(fields, typed{n, shown[n]})
	}
	for _, typed := range fields {
		value := values.Get(typed.name)
		f.Typed = f.Typed || value != ""
		if value != "" && !typed.shown {
			f.Carried = append(f.Carried, hiddenField{Name: typed.name, Value: value})
		}
	}
	if f.Booked = replyGiven(now, target); f.Booked == "" && schedule.NextStepBooked(now, a.clock()) {
		step := now.NextStep
		env, _ := a.env()
		in := &appointmentInput{
			Label: join([]string{day(step.Day(), env.Now), step.Time(), step.What}), Seen: seenStep(step), Plan: values.Get(fieldPlan),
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

// moreNames are the fields moreFor can ask.
var moreNames = []string{fieldDay, fieldClock, fieldTitle, fieldPlace, fieldReplyDay, fieldSentOn, string(tracker.KeyOfferPay), fieldNote}

// moreFor is what the new Status wants to know, asked in the same place.
func (a *app) moreFor(now store.Application, to string) (head string, fields []recordField) {
	if !a.keepsEvents(now) {
		return "", nil
	}
	switch to {
	case store.StatusApplied:
		if schedule.AppliedDate(now) != nil {
			return "", nil // the day it was first sent is known
		}
		return "", []recordField{hinted(past(optional(dayField("move-sent-on", fieldSentOn, "Sent on", ""))), "Leave it empty if you sent it today.")}
	case store.StatusInterviewing:
		if schedule.NextStepBooked(now, a.clock()) {
			return "", nil // the appointment is asked about instead
		}
		when := dayField("move-talk-day", fieldDay, "Day", "")
		when.Clash = a.dialogHref(clashPath, a.id(now.Folder))
		clock := timeField("move-talk-time", fieldClock, "Time", "")
		clock.Optional = false
		what := paired(textField("move-talk-what", fieldTitle, "What it is", ""))
		what.Placeholder = "Phone screen"
		return "When do you talk?", []recordField{when, clock, what, paired(textField("move-talk-place", fieldPlace, "Place or link", ""))}
	case store.StatusOffer:
		pay := paired(textField("move-offer-pay", string(tracker.KeyOfferPay), "Offered pay, a year", ""))
		pay.Placeholder = "172,000"
		return "The offer", []recordField{hinted(dayField("move-reply-day", fieldReplyDay, "Reply by", ""), "Leave it empty if they gave no date."), pay}
	}
	if store.ClosedStatus(to) {
		return "", []recordField{optional(boxField("move-note", fieldNote, "A note for later", ""))}
	}
	return "", nil
}

// moveExtra is what the Owner told the dialog beside the Status: each part is saved after the
// move, and taken back with it.
type moveExtra struct {
	event *store.EventDetails
	pay   string
	note  string
	// sentOn is the earlier day it was sent, saved with the move itself.
	sentOn string
	// step books what was told, in place of anything booked before.
	step *tracker.NextStepChange
	// was is the appointment booked before the move and now what the Owner chose for it, nil
	// when it is cleared.
	was, now *store.NextStep
}

// readMore reads moreFor's fields. why is set, with the field it is about, for one that cannot
// be read.
func (a *app) readMore(r *http.Request, now store.Application, to string) (x moveExtra, why, about string) {
	value := func(name string) string { return strings.TrimSpace(r.PostForm.Get(name)) }
	_, asked := a.moreFor(now, to)
	if len(asked) == 0 {
		return x, "", ""
	}
	switch to {
	case store.StatusApplied:
		if value(fieldSentOn) == "" {
			return x, "", ""
		}
		today := store.Today(a.clock()).Format(time.DateOnly)
		at, ok := a.readPast(value(fieldSentOn))
		switch {
		case !ok || len(at) != len(time.DateOnly):
			return x, notADate, fieldSentOn
		case at > today:
			return x, "That day has not come yet.", fieldSentOn
		case at < today:
			x.sentOn = at
		}
	case store.StatusInterviewing:
		if value(fieldDay) == "" {
			if value(fieldClock)+value(fieldTitle)+value(fieldPlace) != "" {
				return x, "Say which day.", fieldDay
			}
			return x, "", ""
		}
		at, ok := a.readWhen(value(fieldDay), value(fieldClock))
		if !ok {
			return x, notADate, fieldDay
		}
		x.event = &store.EventDetails{Kind: eventInterview, Title: cmp.Or(value(fieldTitle), labelInterview), At: at, Place: value(fieldPlace)}
		x.step = &tracker.NextStepChange{To: &store.NextStep{At: at, What: x.event.Title}}
	case store.StatusOffer:
		if value(fieldReplyDay) != "" {
			at, ok := a.readWhen(value(fieldReplyDay), "")
			if !ok {
				return x, notADate, fieldReplyDay
			}
			x.step = &tracker.NextStepChange{To: &store.NextStep{At: at, What: replyStep}}
		}
		x.pay = strings.NewReplacer(",", "", "$", "", " ", "").Replace(value(string(tracker.KeyOfferPay)))
		if n, err := strconv.ParseFloat(x.pay, 64); x.pay != "" && (err != nil || n <= 0) {
			return x, "Pay is a number, such as 172,000.", string(tracker.KeyOfferPay)
		}
	default:
		x.note = value(fieldNote)
	}
	return x, "", ""
}

// saveMore saves what readMore read, for an Application that has just moved.
func (a *app) saveMore(r *http.Request, id string, x moveExtra) (undoFunc, error) {
	now, problem := a.current(id)
	if problem != "" {
		return nil, errors.New(problem)
	}
	var backs []undoFunc
	var errs []error
	add := func(back undoFunc, err error) { backs, errs = append(backs, back), append(errs, err) }
	if x.was != nil {
		add(a.keepAppointment(r, now, x.was, x.now))
	}
	if x.event != nil {
		add(a.saveEventAs(r, now, recordEvent{}, *x.event, nil))
	}
	if x.pay != "" {
		add(a.saveMeta(r, now, one(tracker.KeyOfferPay, x.pay)))
	}
	if x.note != "" {
		notes, err := a.workspace.ReadNotes(now.Folder)
		if err != nil {
			add(nil, err)
		} else {
			before, wrote, err := a.workspace.AddNote(now.Folder, a.clock().Format(fullDate), x.note, notes.Revision())
			var back undoFunc
			if err == nil || store.Made(err) {
				back = a.notesBack(now.Folder, before, wrote)
			}
			add(back, err)
		}
	}
	return backwards(backs...), errors.Join(errs...)
}

// keepsEvents reports that now's dates can be kept as events.
func (a *app) keepsEvents(now store.Application) bool {
	return a.workspace.Imported() && !a.workspace.ArchivedApplication(now.Folder)
}

// keepAppointment does to the event that holds the appointment was what the move did to the
// next step. An offer's next step is its answer, so an appointment still to come gets an event.
func (a *app) keepAppointment(r *http.Request, now store.Application, was, to *store.NextStep) (undoFunc, error) {
	events, err := a.workspace.ApplicationEvents(a.id(now.Folder))
	if err != nil {
		return nil, err
	}
	i := slices.IndexFunc(events, func(e store.ApplicationEvent) bool { return e.Outcome == "" && mirrors(was, cmp.Or(e.At, e.Deadline)) })
	if i < 0 {
		if now.Status != store.StatusOffer || to == nil {
			return nil, nil
		}
		return a.saveEventAs(r, now, recordEvent{}, store.EventDetails{Kind: eventInterview, Title: cmp.Or(to.What, labelInterview), At: to.At}, nil)
	}
	e := recordEvent{ApplicationEvent: events[i]}
	details := e.EventDetails
	switch {
	case to == nil && store.ClosedStatus(now.Status):
		return nil, nil // the record says it is not happening
	case to == nil:
		details.Outcome = "Cancelled"
	case to.At == was.At && to.What == was.What:
		return nil, nil
	default:
		details.Title = cmp.Or(to.What, details.Title)
		if details.At != "" {
			details.At = to.At
		} else {
			details.Deadline = to.At
		}
	}
	return a.saveEventAs(r, now, e, details, nil)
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

// replyDate reports a next step that is only the day an offer needs its answer.
func replyDate(step store.NextStep) bool {
	return step.Time() == "" && strings.HasPrefix(strings.ToLower(step.What), "reply")
}

// replyGiven is now's appointment when it is only the day an offer needs an answer, and to answers
// it. The move takes it away without asking; any other appointment is the Owner's to decide.
func replyGiven(now store.Application, to string) string {
	answered := to == store.StatusAccepted || to == store.StatusWithdrawn
	if now.Status != store.StatusOffer || !answered || now.NextStep == nil || !replyDate(*now.NextStep) {
		return ""
	}
	return seenStep(now.NextStep)
}

// bookingChoice reads what the Owner chose for now's appointment. refusal is set when the
// move must not be made yet; newAt marks that it is about the new date.
func (a *app) bookingChoice(now store.Application, r *http.Request) (change *tracker.NextStepChange, refusal string, newAt bool) {
	plan := r.PostFormValue(fieldPlan)
	booked := schedule.NextStepBooked(now, a.clock())
	if step := replyGiven(now, r.PostFormValue(fieldTo)); booked && step != "" && step == r.PostFormValue(fieldBooked) {
		return &tracker.NextStepChange{}, "", false
	}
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
	before := a.viewing(r)
	now, problem := a.current(r.PostFormValue(fieldApp))
	if problem != "" {
		a.answerChange(w, t, before, feedback{Message: problem})
		return
	}
	id := a.id(now.Folder)
	company, to := name(id, now), r.PostFormValue(fieldTo)
	shown, seen := shownAt(now, id, seenStatuses(r.PostFormValue(fieldSeen)))
	already := feedback{Message: company + " · Already " + now.Status + ". Nothing more was written."}
	switch {
	case to == now.Status:
		a.answerChange(w, t, before, already)
		return
	case !seen:
		a.answerChange(w, t, before, feedback{Message: unseen})
		return
	case shown.Status != now.Status:
		a.answerChange(w, t, before, feedback{Message: changedElsewhere("Not moved", now.Status, company)})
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
		for i := range f.More {
			if f.More[i].Name == focus {
				f.More[i].Error, f.Actions.Error = why, ""
			}
		}
		f.Focus = focus
		draw(w, t, "move-dialog", f)
	}
	if to == "" {
		refuse("Choose a Status first.", focusTarget)
		return
	}
	if likely, other := offered(now); !slices.Contains(likely, to) && !slices.Contains(other, to) {
		refuse(company+" can’t move to that Status. Only Leads and Drafts can be dismissed.", focusTarget)
		return
	}
	more, why, about := a.readMore(r, now, to)
	if why != "" {
		refuse(why, about)
		return
	}
	booking, newAt := more.step, false
	if booking == nil || schedule.NextStepBooked(now, a.clock()) {
		booking, why, newAt = a.bookingChoice(now, r)
	}
	if why != "" {
		focus := focusPlan
		if newAt {
			focus = fieldNewAt
		}
		refuse(why, focus)
		return
	}
	cleared := booking != nil && booking.To == nil
	moved := booking != nil && booking.To != nil && more.step == nil
	if a.keepsEvents(now) && schedule.NextStepBooked(now, a.clock()) {
		more.was, more.now = now.NextStep, now.NextStep
		if booking != nil {
			more.now = booking.To
		}
		if to == store.StatusOffer { // whose next step is the day it needs an answer
			booking = &tracker.NextStepChange{}
		}
	}
	if more.step != nil {
		booking = more.step
	}
	options := tracker.MoveOptions{
		Force:         r.PostFormValue(fieldForce) != "",
		ApplicationID: strings.TrimSpace(r.PostFormValue(fieldApplicationID)),
		SentOn:        more.sentOn,
		NextStep:      booking,
	}
	if to != store.StatusApplied {
		options.Force, options.ApplicationID = false, "" // the dialog asks for these on Applied only
	}

	var result store.MoveResult
	var err, reasonErr, moreErr error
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
		moveBack := a.sessionUndo(company)
		if more.event == nil && more.pay == "" && more.note == "" && more.was == nil {
			return company + " · Moved to " + to, moveBack
		}
		var back undoFunc
		back, moreErr = a.saveMore(r, id, more)
		return company + " · Moved to " + to, backwards(moveBack, back)
	})

	var changed *tracker.ChangedError
	var notReady *tracker.NotReadyError
	switch {
	case result.Wrote:
	case errors.As(err, &notReady):
		refuse(notReady.Error()+". Tick the box to mark it Applied anyway.", focusForce)
		return
	case errors.As(err, &changed) && changed.Status == to:
		a.answerChange(w, t, before, feedback{Message: company + " · Already " + to + ". Nothing more was written."})
		return
	case errors.As(err, &changed):
		a.answerChange(w, t, before, feedback{Message: changedElsewhere("Not moved", changed.Status, company)})
		return
	case err != nil:
		refuse("Not moved · "+a.problem(err), focusTarget)
		return
	default:
		a.answerChange(w, t, before, already)
		return
	}

	message, said := company+" · Moved to "+to, ""
	if more.sentOn != "" {
		message += " · sent " + a.dayWords(more.sentOn)
		said = "Applied " + a.dayWords(more.sentOn) + "."
	}
	if result.KeptSent {
		message += " (earlier sent copy kept, as it has the same files)"
	}
	if result.SetAside != "" {
		message += " · the earlier sent copy is now in " + result.SetAside
	}
	switch {
	case err != nil && !store.Made(err):
		message += " · the appointment was not changed: " + a.problem(err)
	case more.step != nil && to == store.StatusOffer:
		message += " · reply by " + a.dayWords(more.step.To.At)
	case more.step != nil:
		message += " · " + a.dayWords(more.step.To.At)
	case cleared:
		message += " · appointment cleared"
	case moved:
		message += " · appointment moved"
	}
	if reasonErr != nil && !store.Made(reasonErr) {
		message += " · close reason not saved: " + a.problem(reasonErr)
	}
	if moreErr != nil && !store.Made(moreErr) {
		message += " · not all you typed was saved: " + a.problem(moreErr)
	}
	message += cmp.Or(a.warning(reasonErr), a.warning(err), a.warning(moreErr))
	a.answerChange(w, t, before, feedback{Message: message, Undo: undo, moved: id, said: said})
}

const correctPath = "/move/correct"

// correct is POST /move/correct: the Status was recorded by mistake, so it goes back to the one
// before. The history keeps both.
func (a *app) correct(w http.ResponseWriter, r *http.Request, t *template.Template) {
	before := a.viewing(r)
	now, problem := a.current(r.PostFormValue(fieldApp))
	if problem != "" {
		a.answerChange(w, t, before, feedback{Message: problem})
		return
	}
	id := a.id(now.Folder)
	company := name(id, now)
	shown, seen := shownAt(now, id, seenStatuses(r.PostFormValue(fieldSeen)))
	switch {
	case !seen:
		a.answerChange(w, t, before, feedback{Message: unseen})
		return
	case shown.Status != now.Status:
		a.answerChange(w, t, before, feedback{Message: changedElsewhere("Not put back", now.Status, company)})
		return
	}
	var to string
	var err error
	undo := a.undoLog.changeOf(undoTarget{moved: id}, func() (string, undoFunc) {
		if to, err = a.session.Correct(shown); to == "" {
			return "", nil
		}
		return company + " · Put back to " + to, a.sessionUndo(company)
	})
	if to == "" {
		a.answerChange(w, t, before, feedback{Message: company + " · Not put back · " + a.problem(cmp.Or(err, tracker.ErrNothingToCorrect))})
		return
	}
	a.answerChange(w, t, before, feedback{Message: company + " is back at " + to + ". The history shows both steps." + a.warning(err), Undo: undo, moved: id})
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
		a.answerChange(w, t, before, feedback{Message: problem})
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
		a.answerChange(w, t, before, feedback{Message: company + " · Follow-up not recorded · " + a.problem(err)})
	case !recorded:
		a.answerChange(w, t, before, feedback{Message: company + " · A follow-up is already recorded today."})
	default:
		message := company + " · Follow-up recorded"
		if before != nil && before.today && !a.followUpsLeft(id) {
			message += " · All follow-ups recorded"
		}
		message += a.warning(err)
		a.answerChange(w, t, before, feedback{Message: message, Undo: undo, changed: id})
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
	return len(tracker.TodayFor(apps, nil, env).FollowUps) > 0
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

// viewed is the page the Owner was on when they made a change: Today, an Application's own, or a
// list and the rows it showed.
type viewed struct {
	today bool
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
	if u.Path == a.path(todayScreen.Path) {
		return &viewed{today: true}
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
	if v.state.app == "" {
		v.rows = a.buildList(v.spec, v.state, apps, env, ws).ids
	}
	return v
}

// moveAnswer is a POST's reply: the list as it is now, out of band, and the message.
type moveAnswer struct {
	Page     *page
	Today    *page // the same, for a change made on Today
	Feedback feedback
}

// answerChange writes a POST's reply: the page the Owner was on, redrawn, and the message. An
// Application stays open when a change takes it out of its list. The reply's own target is left
// empty, which closes the dialog.
func (a *app) answerChange(w http.ResponseWriter, t *template.Template, before *viewed, fb feedback) {
	draw(w, t, "move-answer", a.redrawn(before, fb))
}

// redrawn is the page the Owner was on as it is after a change, and the message.
func (a *app) redrawn(before *viewed, fb feedback) moveAnswer {
	a.dropSnapshot(fb.moved)
	// The watcher tells every page of a write. Telling them here too would have this page
	// ask for its old address while this reply is still on its way.
	if !a.hub.watching {
		a.hub.broadcast(fullRefresh)
	}
	answer := moveAnswer{Feedback: fb}
	if before == nil {
		return answer
	}
	done := finishedRow{moved: fb.moved != "", said: fb.said}
	about := cmp.Or(fb.changed, fb.moved)
	kept := about != "" && fb.Undo != nil // its row says what happened, with its own Undo
	if kept {
		done.seq = fb.Undo.seq
	}
	if before.today {
		if kept {
			a.visit.finish(about, done)
		}
		if today, err := a.todayPage(false, true); err == nil {
			answer.Today = &page{Screen: todayScreen, Data: today, OOB: true}
			answer.Feedback.Quiet = fb.Undo != nil
		}
		return answer
	}
	if kept = kept && before.spec == waitingList && slices.Contains(before.rows, about); kept {
		a.held.finish(about, done, before.rows)
	}
	apps, err := a.applications(false)
	if err != nil {
		return answer
	}
	env, ws := a.env()
	if before.spec == leadsList && fb.moved != "" {
		before.state.nextLead(before.rows, fb.moved)
	}
	data := a.buildList(before.spec, before.state, apps, env, ws)
	if len(data.ids) == 0 && before.spec == leadsList && before.state.asks[tracker.AskFit] == tracker.AnswerWeak {
		delete(before.state.asks, tracker.AskFit) // the last of those with low Fit or Interest went
		data = a.buildList(before.spec, before.state, apps, env, ws)
	}
	a.held.seen()
	answer.Page = &page{Screen: before.spec.screen, Data: data, OOB: true}
	switch {
	case kept:
		answer.Feedback.Quiet = true
	case fb.moved != "" && slices.Contains(before.rows, fb.moved):
		// A Lead dismissed is now in Dismissed, which the message says already.
		if where := a.listedElsewhere(fb.moved, data.ids); where == nil || where.Label != wordDismissed {
			answer.Feedback.Where = where
		}
	}
	return answer
}

// nextLead goes on from a Lead just decided to the one after it, or the one before it at the end of
// the list. A summary that was open opens there.
func (st *listState) nextLead(rows []string, decided string) {
	at := slices.Index(rows, decided)
	if at < 0 || len(rows) < 2 {
		return
	}
	if at++; at == len(rows) {
		at -= 2
	}
	st.latest = rows[at]
	if st.open == decided {
		st.open = st.latest
	}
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
	if view == nil || view.today || view.state.app != "" {
		return nil
	}
	return a.listedElsewhere(id, view.rows)
}
