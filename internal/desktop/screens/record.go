package screens

import (
	"cmp"
	"net/url"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/schedule"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// One Application on its own page. It opens from a list, which its address still names, so Back
// and Previous and Next follow that list. The top says the one date that matters and what the
// Application wants next; the rest is everything kept about it.

// recordMoment is the date in the margin: Top is a day, a time or a word, and Sub what it is.
type recordMoment struct {
	Top, Sub string
	Now      bool // today or tomorrow: it takes the yellow stroke
	Late     bool
	None     bool // there is no date
	Ended    bool // ruled off twice
}

// recordPager is the place of an Application in the list it was opened from.
type recordPager struct {
	At, Of         int
	Previous, Next *link
}

// recordPay is what the job pays. Offered is what the employer offered, and Advertised the ad's.
type recordPay struct {
	Offered, Advertised string
	// Found is a figure in the Owner's own notes that they have not recorded as the offer.
	Found *todayAction
	Said  string
}

// recordPage is what templates/record.html draws.
type recordPage struct {
	ID    string
	Back  link
	Pager *recordPager
	// Missing and Broken are set instead of the rest, for an Application that is not there or
	// cannot be read.
	Missing *emptyState
	Broken  *errorState

	Company, Title string
	Moment         recordMoment
	Line           string
	Notices        []string
	// Twin is another Application for what looks like the same job.
	Twin       *link
	TwinStatus string
	// Chased is set once the Owner has followed up today: it is said, not offered again.
	Chased     bool
	ChasedUndo *undoAction
	Actions    []todayAction
	Edit       todayAction
	Menu       []todayAction

	Status, Stage string // Stage is the class that colours the Status
	ChangeStatus  string
	Fit           string
	SetFit        string // takes a Fit, for an Application with nothing else to judge it by
	Fits          []choice
	Interest      interestView
	Pay           recordPay
	// Place is where and on what terms, under PlaceLabel.
	Place, PlaceLabel, Track string
	AddFacts                 *todayAction
	From                     string

	Stops []recordStop
	Ended bool
	Began string

	Blocks []string
	Open   *recordOpen
	Dates  recordDates
	Notes  recordNotes
	Why    recordFit
	Ad     recordAd
	Side   recordSide

	Brief *briefing
}

// The parts of a record's main column, in the order the Status puts them.
const (
	blockFit   = "fit"
	blockAd    = "ad"
	blockNotes = "notes"
	blockDates = "dates"
)

// recordDrawing words one drawing of a record.
type recordDrawing struct {
	todayDrawing
	r      store.Application
	id     string
	who    string // the employer
	spec   *listSpec
	state  listState // the record's address
	events []store.ApplicationEvent
	// removed are events added by mistake, which only the full history shows.
	removed []store.ApplicationEvent
	dated   []tracker.Dated
	// left is what accepting this job left open, and over reports that another job ended the
	// search this one was part of.
	left leftOpen
	over bool
	// compare puts an offer beside the other jobs still being talked about.
	compare *todayAction
	frozen  bool // in the archive, or not imported: nothing but Status and Edit can change
}

// recordPage draws the Application an address names, or says why it cannot. ids is the list it
// was opened from.
func (a *app) recordPage(spec *listSpec, state listState, apps []store.Application, ids []string, env tracker.Env, ws workspaceFacts) *recordPage {
	p := &recordPage{ID: state.app, Back: a.backFrom(spec, state, 0)}
	folder := a.folderOf(state.app)
	at := slices.IndexFunc(apps, func(r store.Application) bool { return folder != "" && r.Folder == folder })
	if at < 0 {
		p.Missing = &emptyState{Heading: "That application is not here",
			Text:    "The address points to an Application this Workspace does not have. It may have been renamed or deleted.",
			Actions: []link{{Label: searchScreen.Name, Href: a.path(searchScreen.Path)}}}
		return p
	}
	r := apps[at]
	if p.Pager = a.pagerFor(spec, state, ids); p.Pager != nil {
		p.Back = a.backFrom(spec, state, p.Pager.At-1)
	}
	if r.Malformed != nil {
		p.Broken = a.unreadable(r)
		// The store's reason names the rule the line broke, never the file's text (ADR-0005).
		p.Broken.Reason = unreadableReason(r.Malformed)
		return p
	}
	d := recordDrawing{todayDrawing: todayDrawing{app: a, env: env, ws: ws}, r: r, id: state.app, who: cmp.Or(r.Company, name(state.app, r)), spec: spec, state: state,
		compare: a.compareLink(apps), frozen: !a.workspace.Imported() || a.workspace.ArchivedApplication(r.Folder)}
	if a.workspace.Imported() {
		d.events, _ = a.workspace.ApplicationEvents(d.id)
	}
	d.events = slices.DeleteFunc(d.events, func(e store.ApplicationEvent) bool {
		if e.TakenBack() {
			d.removed = append(d.removed, e)
		}
		return e.TakenBack()
	})
	d.dated = tracker.DatedFor(r, d.events, env)
	ending := tracker.EndingFor(apps, env.Now)
	if d.over = ending.Over(r); ending.Accepted() && ending.Won.Folder == r.Folder {
		d.left.Sent, d.left.Unsent = ending.Left(apps)
	}
	p.Company, p.Title = d.who, r.Title
	if state.brief != "" {
		p.Brief = d.briefing(state.brief)
		if p.Brief != nil {
			return p
		}
	}
	d.head(p)
	d.twin(p, apps)
	d.facts(p)
	p.Stops, p.Ended, p.Began = d.run()
	d.body(p)
	d.stillOpen(p)
	p.Side = d.side()
	return p
}

// backFrom is the way out of a record: Today or Search when it was opened from there, else its
// list, at the page that holds the row at this place in it. shell.js then finds the row.
func (a *app) backFrom(spec *listSpec, state listState, at int) link {
	switch state.from {
	case fromToday:
		return link{Label: todayScreen.Name, Href: a.path(todayScreen.Path)}
	case fromSearch:
		return link{Label: searchScreen.Name, Href: a.href(searchScreen)}
	}
	state.app, state.brief, state.page = "", "", at/pageRows+1
	return link{Label: spec.screen.Name, Href: a.address(spec.screen, state)}
}

// pagerFor finds Previous and Next in the list as it was when the Application was last in it, so
// that a change that takes it out of the list does not lose the Owner's place.
func (a *app) pagerFor(spec *listSpec, state listState, ids []string) *recordPager {
	if state.from != "" {
		return nil
	}
	list := state
	list.app, list.brief = "", ""
	ids = a.lists.order(spec.screen.Path+"?"+list.query(), ids, state.app)
	at := slices.Index(ids, state.app)
	if at < 0 || len(ids) < 2 {
		return nil
	}
	p := &recordPager{At: at + 1, Of: len(ids)}
	beside := func(i int) *link {
		if i < 0 || i >= len(ids) {
			return nil
		}
		list.app = ids[i]
		label := ids[i]
		if x, ok := a.chosen(ids[i]); ok {
			label = name(ids[i], x)
		}
		return &link{Label: label, Href: a.address(spec.screen, list)}
	}
	p.Previous, p.Next = beside(at-1), beside(at+1)
	return p
}

// webAddress is s when it is an http or https address, else "": meta.yml's url is text
// from an ad, and only a web link is one to follow.
func webAddress(s string) string {
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "https" && u.Scheme != "http") || u.Host == "" {
		return ""
	}
	return s
}

// relative is how far from today a date is, "Tomorrow", "In 2 days", "3 days ago", or "".
func relative(date string, now time.Time) string {
	_, days, ok := schedule.DaysFrom(date, now)
	switch {
	case !ok:
		return ""
	case days == 0:
		return wordToday
	case days == 1:
		return wordTomorrow
	case days == -1:
		return "Yesterday"
	case days > 0:
		return "In " + strconv.Itoa(days) + " days"
	}
	return strconv.Itoa(-days) + " days ago"
}

func (d recordDrawing) today() time.Time { return store.Today(d.env.Now) }

// statusDay is the day the Application reached its Status.
func (d recordDrawing) statusDay() (time.Time, bool) {
	return store.LocalDay(tracker.EntryAt(schedule.LastChange(d.r)), d.env.Now.Location())
}

// sentDay is the day it was sent.
func (d recordDrawing) sentDay() (time.Time, bool) {
	return store.LocalDay(tracker.EntryAt(schedule.AppliedDate(d.r)), d.env.Now.Location())
}

// passed is the first booked thing that has gone by and was never written up, next the first
// still to come. A close date is neither.
func (d recordDrawing) passed() *tracker.Dated {
	return d.first(func(i tracker.Dated) bool { return i.Passed(d.env.Now) })
}

func (d recordDrawing) next() *tracker.Dated {
	return d.first(func(i tracker.Dated) bool { return !i.Passed(d.env.Now) })
}

func (d recordDrawing) first(want func(tracker.Dated) bool) *tracker.Dated {
	i := slices.IndexFunc(d.dated, func(i tracker.Dated) bool {
		return i.Kind != tracker.DatedCloses && i.Kind != tracker.DatedExpiry && want(i)
	})
	if i < 0 {
		return nil
	}
	return &d.dated[i]
}

// followUp is the day a follow-up falls due, and whether that has come.
func (d recordDrawing) followUp() (on time.Time, due, ok bool) {
	if d.over {
		return time.Time{}, false, false
	}
	f, ok := tracker.FollowUpFor(d.r, d.events, d.env)
	return f.Due, ok && f.IsDue(d.env.Now), ok
}

// chasedToday reports that the Owner followed up today.
func (d recordDrawing) chasedToday() bool {
	on, ok := store.LocalDay(d.r.FollowedUp, d.env.Now.Location())
	return ok && on.Equal(d.today()) && schedule.FollowUpStatus(d.r.Status)
}

// refused reports a close reason that says the employer turned the Owner down.
func refused(reason string) bool {
	return reason != "" && !slices.Contains([]string{noReply, closeRoleClosed, store.CloseReasonTookOffer}, reason)
}

// The close reasons this page words apart.
const (
	noReply         = "no-response"
	closeRoleClosed = "role-closed"
	closeSalary     = "salary"
)

// dayAndMonth is a day in the margin, whose year, when it is another one, is in the words under it.
const dayAndMonth = "2 Jan"

// moment is the one date that matters on the record.
func (d recordDrawing) moment() recordMoment {
	r, now, today := d.r, d.env.Now, d.today()
	on := func(at time.Time, word string) recordMoment {
		days := schedule.DaysBetween(today, at)
		if days == 0 {
			return recordMoment{Top: wordToday, Sub: word, Now: true}
		}
		sub := word + ", " + strings.ReplaceAll(lowerFirst(relative(at.Format(time.DateOnly), now)), " ", " ")
		if at.Year() != now.Year() {
			sub = strconv.Itoa(at.Year()) + ", " + sub
		}
		return recordMoment{Top: at.Format(dayAndMonth), Sub: sub, Now: days == 1}
	}
	// What has happened is dated, even when it was today: the date and the words under it read as
	// one phrase.
	did := func(at time.Time, word string) recordMoment {
		m := on(at, word)
		m.Top, m.Now = at.Format(dayAndMonth), false
		return m
	}
	was := func(word string) recordMoment {
		if at, ok := d.statusDay(); ok {
			return did(at, word)
		}
		return recordMoment{Top: r.Status, Sub: word, None: true}
	}
	late := func(m recordMoment, late bool) recordMoment { m.Late = late; return m }
	ended := func(m recordMoment) recordMoment { m.Ended = true; return m }
	switch {
	case r.Filtered():
		return was("set aside")
	case r.Status == store.StatusDismissed:
		return was("you dismissed it")
	case r.Status == store.StatusRejected && refused(r.CloseReason):
		return ended(was("they said no"))
	case r.Status == store.StatusRejected:
		return ended(was(toneClosed))
	case r.Status == store.StatusWithdrawn:
		return ended(was("you withdrew"))
	case r.Status == store.StatusAccepted:
		return was("you accepted")
	case r.Unsent():
		i := slices.IndexFunc(d.dated, func(i tracker.Dated) bool { return i.Kind == tracker.DatedCloses || i.Kind == tracker.DatedExpiry })
		if i < 0 {
			sub := "none in the ad"
			if r.ClosesUnclear {
				sub = "the ad is unclear"
			}
			return recordMoment{Top: "No date", Sub: sub, None: true}
		}
		at, word := d.dated[i], "ad closes"
		switch gone := at.Passed(now); {
		case at.Kind == tracker.DatedExpiry && gone:
			word = "past your age limit"
		case at.Kind == tracker.DatedExpiry:
			word = datedWord(at)
		case gone:
			word = "ad closed"
		}
		return late(on(at.Day, word), at.Passed(now))
	case r.Status == store.StatusOffer && d.reply() == nil:
		return recordMoment{Top: store.StatusOffer, Sub: "no reply date", None: true}
	case r.Status == store.StatusOffer:
		at := d.reply().Day
		return late(on(at, "reply due"), at.Before(today))
	}
	if gone := d.passed(); gone != nil {
		if gone.Day.Equal(today) {
			return recordMoment{Top: cmp.Or(gone.Time, wordToday), Sub: datedWord(*gone) + ", earlier today"}
		}
		return late(on(gone.Day, datedWord(*gone)), gone.Kind != tracker.DatedInterview)
	}
	if next := d.next(); next != nil {
		switch {
		case next.Day.Equal(today) && next.Time != "":
			return recordMoment{Top: next.Time, Sub: datedWord(*next) + ", " + untilWords(*next, now), Now: true}
		case next.Time != "":
			return on(next.Day, datedWord(*next)+" at "+next.Time)
		}
		return on(next.Day, datedWord(*next))
	}
	if since, ok := tracker.LastContact(r, d.events, now); ok && schedule.FollowUpStatus(r.Status) {
		if days := schedule.DaysBetween(since, today); days > 0 {
			return recordMoment{Top: plural(days, "day", "days"), Sub: "silent"}
		}
		switch {
		case d.chasedToday():
			return did(today, "you followed up")
		case r.Status == store.StatusApplied:
			return did(today, "you sent it")
		}
	}
	if r.Status == store.StatusInterviewing {
		return was("interviewing")
	}
	return was("last change")
}

// reply is when an offer needs its answer, or nil.
func (d recordDrawing) reply() *tracker.Dated {
	i := slices.IndexFunc(d.dated, func(i tracker.Dated) bool { return i.Kind == tracker.DatedReply })
	if i < 0 {
		return nil
	}
	return &d.dated[i]
}

// line is what the record wants, in a sentence. The date itself is in the margin.
func (d recordDrawing) line() string {
	r, now := d.r, d.env.Now
	switch {
	case r.Filtered():
		why := cmp.Or(r.FilterNote, tracker.FilterReasonLabel(r.FilterReason))
		return "A search rule set this aside. " + upperFirst(strings.TrimRight(why, ". ")) + ". Restore it, and no rule will set it aside again."
	case r.Status == store.StatusDismissed:
		return "Restore it if you change your mind."
	case store.ClosedStatus(r.Status):
		return d.endedLine()
	case r.Status == store.StatusAccepted:
		switch n := len(d.left.Sent); {
		case n > 0:
			return "You accepted this. " + counted(n, "other application is", "other applications are") + " still open."
		case len(d.left.Unsent) > 0:
			return "You accepted this. Nothing else you sent is open."
		}
		return "You accepted this. Nothing else is open."
	case r.Status == store.StatusOffer:
		return d.offerLine()
	case r.Unsent():
		return d.unsentLine()
	}
	on, due, waiting := d.followUp()
	if gone := d.passed(); gone != nil {
		if gone.Kind == tracker.DatedInterview {
			return "The interview has passed. How did it go?"
		}
		return cmp.Or(gone.Title, stepName(r.Status)) + ". Not recorded as done."
	}
	if next := d.next(); next != nil {
		title := strings.TrimRight(cmp.Or(next.Title, stepName(r.Status)), ". ") + "."
		switch {
		case next.Underway(now):
			return title + " It has started, and your briefing is still here."
		case next.Kind == tracker.DatedInterview:
			return title + " " + d.rehearsal(*next)
		}
		return title
	}
	switch {
	case due:
		return "A follow-up has been due since " + withDay(on, now) + "."
	case waiting && r.Status == store.StatusInterviewing:
		return "Nothing is booked. Follow up from " + withDay(on, now) + " if you hear nothing."
	case waiting:
		return "Follow up from " + withDay(on, now) + " if you hear nothing."
	}
	return "Nothing is booked."
}

// rehearsal says how ready the Owner is for an interview.
func (d recordDrawing) rehearsal(next tracker.Dated) string {
	met := 0
	for _, e := range d.events {
		if strings.TrimSpace(e.Outcome) != "" {
			met++
		}
	}
	out := "This is the first time you talk"
	if met == 1 {
		out = "You have talked once before"
	} else if met > 1 {
		out = "You have talked " + strconv.Itoa(met) + " times before"
	}
	if prep := d.preparation(next.Event); prep != nil && len(prep.Practice) > 0 {
		return out + ", and the briefing has " + lowerFirst(counted(len(prep.Practice), "question", "questions")) + " to rehearse."
	}
	return out + ", and nothing is written to rehearse."
}

func (d recordDrawing) endedLine() string {
	r := d.r
	known := map[string]string{noReply: " with no response", "after-screen": " after the first screen", "after-interview": " after an interview",
		closeRoleClosed: " when the role closed", closeSalary: " over salary", store.CloseReasonTookOffer: " after taking another offer"}
	out := "Ended"
	switch {
	case r.Status == store.StatusWithdrawn:
		out = "You withdrew"
	case refused(r.CloseReason):
		out = "They said no"
	}
	out += known[r.CloseReason]
	if sent, ok := d.sentDay(); ok {
		if end, ok := d.statusDay(); ok && end.After(sent) {
			out += ", " + plural(schedule.DaysBetween(sent, end), "day", "days") + " after you applied"
		}
	}
	out += "."
	switch {
	case r.CloseReason == "" && r.Status == store.StatusRejected:
		out += " No reason recorded."
	case r.CloseReason != "" && r.CloseReason != "other" && known[r.CloseReason] == "":
		out += " Your reason: " + strings.TrimRight(tracker.CloseReasonLabel(r.CloseReason), ". ") + "."
	}
	return out
}

func (d recordDrawing) offerLine() string {
	out := "They offered you the job"
	if on, ok := d.statusDay(); ok {
		out += " on " + withDay(on, d.env.Now)
	}
	if pay := offerPay(d.r); pay != "" {
		out += ", at " + pay
	}
	out += "."
	if d.reply() == nil {
		out += " Add the date they want your reply by."
	}
	return out
}

func (d recordDrawing) unsentLine() string {
	r := d.r
	if schedule.Passed(r, d.env.Rules, d.env.Now) {
		if schedule.ClosesPassed(r, d.env.Now) {
			return "You had not applied. Change the date if it was extended."
		}
		return "The ad is older than your age limit. Apply soon, or dismiss it."
	}
	ready := tracker.Stage(r) == tracker.StageReady
	if r.Status != store.StatusLead {
		if ready {
			return readyWords(r)
		}
		if missing := missingNames(tracker.CoverageOf(r)); missing != "" {
			return "Still needs a " + strings.Replace(missing, " and ", " and a ", 1) + "."
		}
		return "The files are here. Check them before you send them."
	}
	out := "Nobody has judged your fit yet."
	if level := r.FitLevel(); level != "" {
		out = string(level) + " fit."
		if strings.TrimSpace(r.Assessment.Gaps) != "" {
			out = string(level) + " fit, with gaps to read."
		}
	}
	switch {
	case ready:
		return out + " The files are ready."
	case r.ResumeHasText || r.AttachedResume != nil || r.ResumeBuilt:
		return out + " The resume is started."
	}
	return out + " Nothing is written for it."
}

// offerPay is the recorded offer in words, "$172,000 a year", or "".
func offerPay(r store.Application) string {
	if r.OfferPay == nil {
		return ""
	}
	return tracker.FullPay(store.AdFacts{PayMin: r.OfferPay, PayUnit: cmp.Or(r.PayUnit, store.PayYear), Currency: r.Currency})
}

// offerNote finds a figure on a line of the notes that speaks of an offer.
var offerNote = regexp.MustCompile(`(?i)offer[^\n]*?\$\s?(\d{2,3},\d{3})|\$\s?(\d{2,3},\d{3})[^\n]*?offer`)

func (d recordDrawing) pay() recordPay {
	r := d.r
	p := recordPay{Offered: offerPay(r), Advertised: queuePay(r.AdFacts, d.ws)}
	if d.frozen {
		return p
	}
	if figure := d.app.offerInNote(r); figure != "" {
		p.Said, p.Found = "$"+figure+" in your note.", d.app.recordOffer(d.id, figure, "use-offer")
	}
	return p
}

// offerInNote is the pay the notes speak of for an offer that has none recorded, or "".
func (a *app) offerInNote(r store.Application) string {
	if r.Status != store.StatusOffer || r.OfferPay != nil {
		return ""
	}
	text, _ := a.readingText(r.Folder, fileNotes)
	found := offerNote.FindStringSubmatch(string(text))
	if found == nil {
		return ""
	}
	return cmp.Or(found[1], found[2])
}

func (a *app) recordOffer(id, figure, button string) *todayAction {
	return &todayAction{ID: button, Label: "Record $" + figure, Name: "Record $" + figure + " as the offer", Post: a.path(offerPayPath),
		Fields: []hiddenField{{Name: fieldApp, Value: id}, {Name: string(tracker.KeyOfferPay), Value: strings.ReplaceAll(figure, ",", "")}}}
}

// The words a closed record and an offer share as a tone, a filter and a count.
const (
	toneClosed    = "closed"
	toneDismissed = "dismissed"
	toneOffer     = "offer"

	wordLinkedIn   = "LinkedIn"
	wordGitHub     = "GitHub"
	sourceLinkedIn = "linkedin"
)

// stageClass is the colour of a Status.
func stageClass(status string) string {
	switch status {
	case store.StatusLead:
		return "lead"
	case store.StatusShortlisted, store.StatusDraft:
		return "prep"
	case store.StatusApplied:
		return "sent"
	case store.StatusInterviewing:
		return "talk"
	case store.StatusOffer, store.StatusAccepted:
		return toneOffer
	case store.StatusDismissed:
		return "aside"
	}
	return toneClosed
}

func (d recordDrawing) head(p *recordPage) {
	r := d.r
	p.Moment, p.Line = d.moment(), d.line()
	switch r.SubmissionState {
	case store.SubmissionPrepared:
		p.Notices = append(p.Notices, "Review or cancel the prepared submission in your AI client.")
	case store.SubmissionVerify:
		p.Notices = append(p.Notices, "Check the submission with your AI client before applying again.")
	}
	if p.Chased = d.chasedToday(); p.Chased {
		p.ChasedUndo = d.app.undoLog.followUpOf(d.id)
	}
	p.Actions, p.Menu = d.headActions()
	p.Edit = d.dialog("edit-record", "Edit", "Edit "+d.who, editPath)
	p.Edit.Quiet = true
}

// twin finds another Application of the same employer under the same title.
func (d recordDrawing) twin(p *recordPage, apps []store.Application) {
	same := func(a, b string) bool { return strings.EqualFold(strings.TrimSpace(a), strings.TrimSpace(b)) }
	if d.r.Company == "" {
		return
	}
	i := slices.IndexFunc(apps, func(o store.Application) bool {
		return o.Malformed == nil && o.Folder != d.r.Folder && same(o.Company, d.r.Company) && same(o.Title, d.r.Title)
	})
	if i >= 0 {
		p.Twin, p.TwinStatus = &link{Label: d.who, Href: d.app.home(apps[i]).Href}, apps[i].Status
	}
}

// stillOpen lists who may still expect the Owner, on the job they accepted.
func (d recordDrawing) stillOpen(p *recordPage) {
	sent := d.left.Sent
	if len(sent) == 0 {
		return
	}
	events := d.app.workEvents()
	p.Open = &recordOpen{Count: len(sent)}
	for _, x := range sent[:min(len(sent), stillOpenShown)] {
		p.Open.Rows = append(p.Open.Rows, d.app.openRow(x, events[x.Folder], d.env, true))
	}
	if more := len(sent) - len(p.Open.Rows); more > 0 {
		p.Open.More = &link{Label: counted(more, "more is", "more are") + " in " + waitingScreen.Name, Href: d.app.path(waitingScreen.Path)}
	}
}

// recordOpen is the Still open part of a job the Owner accepted.
type recordOpen struct {
	Count int
	Rows  []openRow
	More  *link
}

func (d recordDrawing) facts(p *recordPage) {
	r, now := d.r, d.env.Now
	p.Status, p.Stage, p.ChangeStatus = r.Status, stageClass(r.Status), d.app.dialogHref(movePath, d.id)
	p.Fit, p.Interest, p.Pay, p.Track = string(r.FitLevel()), d.app.interest(r), d.pay(), tracker.TrackLabel(r.Track)
	terms := strings.ReplaceAll(tracker.TermText(r.AdFacts), " · ", ", ")
	where := slices.DeleteFunc([]string{r.Location, r.WorkArrangement, terms}, func(part string) bool { return part == "" })
	p.Place, p.PlaceLabel = upperFirst(strings.Join(where, ", ")), "Where"
	if r.Location == "" && r.WorkArrangement == "" && terms != "" {
		p.PlaceLabel = "Terms"
	}
	var from []string
	if r.Recruiter != "" && !strings.EqualFold(r.Recruiter, r.Company) {
		from = append(from, "through "+r.Recruiter)
	}
	switch source := strings.TrimSpace(r.Source); {
	case source == "" && r.AddedBy == "":
	case source == "" || source == "by hand" || source == "manual":
		from = append(from, "added by hand")
	default:
		from = append(from, "found on "+cmp.Or(sourceNames[strings.ToLower(source)], source))
	}
	if r.Posted != "" {
		from = append(from, "posted "+day(r.Posted, now))
	}
	if len(from) > 0 {
		p.From = upperFirst(strings.Join(from, ", ")) + "."
	}
	if !d.bare() {
		return
	}
	// A job typed in by hand starts almost empty: one place to add the rest.
	if !d.frozen {
		p.SetFit, p.Fits = d.app.dialogHref(setFitPath, d.id), fitChoices
	}
	var missing []string
	if p.Pay.Advertised == "" {
		missing = append(missing, "pay")
	}
	if r.Location == "" {
		missing = append(missing, "place")
	}
	if r.Closes == "" && r.Unsent() {
		missing = append(missing, "closing date")
	}
	if len(missing) > 0 {
		add := d.dialog("add-facts", "Add "+orWords(missing), "Add "+orWords(missing)+" for "+d.who, editPath)
		add.Quiet = true
		p.AddFacts = &add
	}
}

// sourceNames are how the job boards write their own names.
var sourceNames = map[string]string{sourceLinkedIn: wordLinkedIn, "seek": "SEEK", "indeed": "Indeed", "jora": "Jora"}

// orWords is "A", "A or B", "A, B or C".
func orWords(words []string) string {
	last := len(words) - 1
	if last < 1 {
		return strings.Join(words, "")
	}
	return strings.Join(words[:last], ", ") + " or " + words[last]
}

// bare reports an Application with no ad kept and no reasons given for its Fit.
func (d recordDrawing) bare() bool {
	r := d.r
	return !r.JDHasText && !r.GapsHasText && !r.HasFit && r.Assessment.FitEvidence == ""
}

func (d recordDrawing) body(p *recordPage) {
	early := d.r.Status == store.StatusLead || d.r.Status == store.StatusShortlisted || d.r.Status == store.StatusDismissed
	switch {
	case d.bare():
		p.Blocks = []string{blockDates, blockNotes, blockAd}
	case early:
		p.Blocks = []string{blockFit, blockAd, blockNotes, blockDates}
	default:
		p.Blocks = []string{blockDates, blockNotes, blockFit, blockAd}
	}
	p.Dates, p.Notes, p.Why = d.dates(), d.notes(), d.why()
	p.Ad = d.ad(early || d.bare() || d.r.Status == store.StatusDraft)
}
