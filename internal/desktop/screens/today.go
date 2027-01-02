package screens

import (
	"cmp"
	"html/template"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/schedule"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// Today: what is booked and what closes, then what slipped, then what is coming, with the
// follow-ups, offers and Leads beside it. internal/tracker's TodayFor decides what is on it;
// this file words it. A row the Owner finishes stays where it was, ticked, until they leave.

const (
	// todayFollowUps is how many follow-ups Today lists before it links to the rest.
	todayFollowUps = 5
	// todayMissed and todayDone cap the two lists that one busy day could make very long.
	todayMissed = 20
	todayDone   = 10
	// todayLeads is the most Leads Today names. More are counted.
	todayLeads = 3
	// openLabel goes to the Application when there is nothing better to do from here.
	openLabel = "Open"
	// offerSoon is how near, in days, an offer's answer date leads the page.
	offerSoon = 7
)

// The parts of Today, as the page's anchors name them.
const (
	partToday    = "due"
	partNext     = "next"
	partLate     = "late"
	partTomorrow = "tomorrow"
	partWeek     = "week"
	partMissed   = "missed"
	partFollowUp = "follow-ups"
)

// todayAction is one thing to do on a row: a link, a dialog (Get) or a change (Post).
type todayAction struct {
	ID, Label, Name string // Name is what a screen reader says, with the company in it
	Href, Get, Post string
	Fields          []hiddenField
	Open            string // a web address outside Rolecall
	Copy, Copied    string // text to copy, and what is said once it is ("Link copied.")
	Write           bool   // Get is a POST that answers in the dialog, as a download does
	Primary, Quiet  bool
}

// todayRow is one line of Today.
type todayRow struct {
	ID, Href, Company, Title string
	When, Sub                string
	Details                  []string
	Actions                  []todayAction
	Menu                     []todayAction
	Big, Now, Late           bool
	// Done is what happened, for a row the Owner finished on this visit. Undo is its button
	// while that change is still the last one.
	Done  string
	Undo  *undoAction
	Fresh bool // finished, or brought back, by the change this page answers

	app string // the Application's id
}

// todayGroup is one heading of the agenda.
type todayGroup struct {
	ID, Heading, Note string
	Rows              []todayRow
	Open              bool // for one that folds: it holds what the last change was about
}

// todayDay is one day of the week ahead.
type todayDay struct {
	Label string
	Rows  []todayRow
}

type todayPage struct {
	Date     string
	Sentence []phrase
	Groups   []todayGroup
	Week     []todayDay
	WeekNote string
	Later    *link
	Missed   *todayGroup
	More     int // missed ones past the cap
	Done     []todayRow

	Offers       []todayRow
	FollowUps    []todayRow
	FollowUpsDue int
	AllFollowUps string
	FollowUpDays int
	Ready        []todayRow
	Leads        []todayRow
	LeadsSummary []phrase
	// Open says what a search that ended left open. CloseSearch and Round open their dialogs.
	Open               string
	OpenCount          int
	CloseSearch, Round string
	Accepted           bool
	AddDetails         string        // where to add a name and email, when a resume would have none
	Welcome            *welcomeSteps // the whole page, while there are no Applications
}

// Dated reports that the agenda holds anything.
func (p todayPage) Dated() bool {
	return len(p.Groups) > 0 || len(p.Week) > 0 || p.Later != nil || p.Missed != nil || len(p.Done) > 0
}

// todayVisit is what the Owner has finished since they opened Today, and where each row was.
// It is one for the whole run, as Undo is.
type todayVisit struct {
	mu     sync.Mutex
	done   map[string]finishedRow // by Application id
	seen   map[string][]todayRow
	latest string // the Application the last change was about
}

// finishedRow is a change made on this visit: its place in the undo log, and whether it moved
// the Application. A move ticks the row even where the Application is still due; a changed
// date that is still on the page is simply shown.
type finishedRow struct {
	seq   uint64
	moved bool
	said  string // what was done, when the Application itself does not say it
}

func (v *todayVisit) start() {
	v.mu.Lock()
	defer v.mu.Unlock()
	v.done, v.seen, v.latest = nil, nil, ""
}

// finish keeps the Application's rows, ticked.
func (v *todayVisit) finish(app string, done finishedRow) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if v.done == nil {
		v.done = map[string]finishedRow{}
	}
	v.done[app], v.latest = done, app
}

// undone forgets what finish kept.
func (v *todayVisit) undone(app string) {
	v.mu.Lock()
	defer v.mu.Unlock()
	delete(v.done, app)
	v.latest = app
}

// hold puts the rows finished on this visit back in the places they had in a part of the
// page. finished says what became of one, or "" to let it go. The lock is held.
func (v *todayVisit) hold(part string, rows []todayRow, finished func(row todayRow) todayRow) []todayRow {
	rows = slices.DeleteFunc(slices.Clone(rows), func(r todayRow) bool {
		return v.done[r.app].moved && slices.ContainsFunc(v.seen[part], func(was todayRow) bool { return was.ID == r.ID })
	})
	out := slices.Clone(rows)
	for i, was := range v.seen[part] {
		if _, done := v.done[was.app]; !done || slices.ContainsFunc(rows, func(r todayRow) bool { return r.ID == was.ID }) {
			continue
		}
		if row := finished(was); row.Done != "" {
			out = slices.Insert(out, min(i, len(out)), row)
		}
	}
	if v.seen == nil {
		v.seen = map[string][]todayRow{}
	}
	v.seen[part] = out
	return out
}

// todayRoutes registers Today and the spine's count of what is due.
func (a *app) todayRoutes(r router) {
	t := a.todayTemplates()
	r.get(todayScreen.Path, func(w http.ResponseWriter, q *http.Request) {
		load := q.Header.Get("HX-Request") == ""
		if load {
			a.visit.start()
		}
		page, err := a.todayPage(load, false)
		if err != nil {
			http.Error(w, "rolecall cannot read the jobs folder in this Workspace.", http.StatusInternalServerError)
			return
		}
		if load {
			a.render(w, t, todayScreen, page)
			return
		}
		a.renderPart(w, t, "today", todayScreen, page)
	})
	layout := a.parse()
	r.get("/leads/count", func(w http.ResponseWriter, _ *http.Request) { draw(w, layout, "lead-count", a.leadCount()) })
	r.get("/today/count", func(w http.ResponseWriter, _ *http.Request) { draw(w, layout, "due-count", a.cachedDueToday()) })
}

func (a *app) todayTemplates() *template.Template {
	return a.parse("templates/today.html", "templates/today/*.html", "templates/empty.html")
}

// today reads what Today is drawn from. Events that cannot be read are left out.
func (a *app) today(apps []store.Application, env tracker.Env) tracker.Today {
	return tracker.TodayFor(apps, a.workEvents(), env)
}

// todayPage builds the page. fresh reads the Workspace again; answering is set when the page
// is the answer to a change, which then shows what it changed.
func (a *app) todayPage(fresh, answering bool) (todayPage, error) {
	apps, err := a.applications(fresh)
	if err != nil {
		return todayPage{}, err
	}
	env, ws := a.env()
	now := env.Now
	page := todayPage{Date: now.Format("Monday 2 January"), FollowUpDays: env.FollowUpDays}
	if len(apps) == 0 {
		page.Welcome = a.welcome()
		return page, nil
	}
	today := a.today(apps, env)
	d := todayDrawing{app: a, env: env, ws: ws, answering: answering, apps: map[string]store.Application{}}
	for _, app := range apps {
		d.apps[a.id(app.Folder)] = app
	}

	a.visit.mu.Lock()
	defer a.visit.mu.Unlock()
	d.agenda(&page, today)
	d.beside(&page, today)
	page.Done = d.doneToday(&page, apps)
	page.Sentence = d.sentence(today)
	if answering {
		a.visit.latest = ""
	}
	return page, nil
}

// todayDrawing words one drawing of Today. The visit's lock is held throughout.
type todayDrawing struct {
	app       *app
	env       tracker.Env
	ws        workspaceFacts
	apps      map[string]store.Application
	answering bool
}

func (d todayDrawing) agenda(page *todayPage, today tracker.Today) {
	now := d.env.Now
	day := store.Today(now)
	tomorrow, horizon := day.AddDate(0, 0, 1), day.AddDate(0, 0, tracker.WeekAhead)
	var todays, late, next, week []tracker.Dated
	later := 0
	for _, item := range today.Dated {
		switch {
		case item.Day.Before(day):
			late = append(late, item)
		case item.Day.Equal(day):
			todays = append(todays, item)
		case item.Day.Equal(tomorrow):
			next = append(next, item)
		case !item.Day.After(horizon):
			week = append(week, item)
		default:
			later++
		}
	}
	group := func(id, heading, note string, items []tracker.Dated, draw func(tracker.Dated) todayRow) {
		rows := make([]todayRow, 0, len(items))
		for _, item := range items {
			rows = append(rows, draw(item))
		}
		if rows = d.hold(id, rows); len(rows) > 0 {
			page.Groups = append(page.Groups, todayGroup{ID: id, Heading: heading, Note: note, Rows: rows})
		}
	}

	// The next thing to happen today takes the yellow stroke.
	up := slices.IndexFunc(todays, func(i tracker.Dated) bool { return i.Time != "" && !i.Passed(now) })
	if up < 0 {
		up = slices.IndexFunc(todays, func(i tracker.Dated) bool { return !i.Passed(now) })
	}
	at := -1
	group(partToday, wordToday, "", todays, func(i tracker.Dated) todayRow {
		at++
		row := d.row(i, true)
		row.Now = at == up
		return row
	})
	if len(todays) == 0 {
		// Nothing today: the soonest thing to come leads the page instead.
		if i := slices.IndexFunc(today.Dated, func(i tracker.Dated) bool { return i.Day.After(day) }); i >= 0 {
			first := today.Dated[i]
			// It is listed once, so it leaves the part it would have been in.
			switch {
			case len(next) > 0:
				next = next[1:]
			case len(week) > 0:
				week = week[1:]
			default:
				later--
			}
			group(partNext, "Next", lowerFirst(relative(first.Day.Format(time.DateOnly), now)), []tracker.Dated{first}, func(i tracker.Dated) todayRow {
				row := d.row(i, true)
				row.When, row.Sub = withDay(i.Day, now), datedWord(i)
				if i.Time != "" {
					row.Sub += " at " + i.Time
				}
				return row
			})
		}
	}
	small := func(i tracker.Dated) todayRow { return d.row(i, false) }
	group(partLate, "Late", "", late, small)
	group(partTomorrow, wordTomorrow, withDay(tomorrow, now), next, small)
	for _, item := range week {
		label := item.Day.Format("Monday 2")
		if n := len(page.Week); n == 0 || page.Week[n-1].Label != label {
			page.Week = append(page.Week, todayDay{Label: label})
		}
		row := small(item)
		row.When = item.Time
		if row.When == "" {
			row.When = upperFirst(datedWord(item))
		}
		last := &page.Week[len(page.Week)-1]
		last.Rows = append(last.Rows, row)
	}
	page.WeekNote = "to " + withDay(horizon, now)
	if later > 0 {
		page.Later = &link{Label: counted(later, "more date", "more dates") + " after " + withDay(horizon, now),
			Href: d.app.path(allScreen.Path)}
	}
	d.missed(page, today.Missed)
}

func (d todayDrawing) missed(page *todayPage, missed []tracker.Dated) {
	shown := missed[:min(len(missed), todayMissed)]
	rows := make([]todayRow, 0, len(shown))
	for _, item := range shown {
		row := d.row(item, false)
		row.Sub, row.Details = lowerFirst(relative(item.Day.Format(time.DateOnly), d.env.Now)), nil
		row.Actions = []todayAction{d.dismiss(item.App, row.ID), d.changeDate(item.App, row.ID, "Change date", string(tracker.KeyCloses))}
		rows = append(rows, row)
	}
	if rows = d.hold(partMissed, rows); len(rows) == 0 {
		return
	}
	note := "Nothing else closed before you applied"
	if len(missed) > 0 {
		note = counted(len(missed), "ad", "ads") + " closed before you applied"
	}
	page.Missed = &todayGroup{ID: partMissed, Heading: "Missed", Note: note, Rows: rows,
		Open: slices.ContainsFunc(rows, func(r todayRow) bool { return r.Fresh })}
	page.More = len(missed) - len(shown)
}

// row words one dated thing and offers what to do about it. main gives it the one solid
// button a thing due today has.
func (d todayDrawing) row(i tracker.Dated, main bool) todayRow {
	a, now := d.app, d.env.Now
	id := a.id(i.App.Folder)
	company := name(id, i.App)
	row := todayRow{
		ID: "dated-" + strconv.Itoa(int(i.Kind)) + "-" + id, app: id, Href: a.homeFrom(fromToday, i.App), Company: company, Title: i.Title,
		Big: main, Late: i.Day.Before(store.Today(now)), Details: d.details(i),
	}
	if i.Event != nil {
		row.ID += "-" + strconv.FormatInt(i.Event.ID, 10) + "-" + i.Day.Format(time.DateOnly)
	}
	if row.Title == "" {
		row.Title = stepName(i.App.Status)
	}
	word := datedWord(i)
	switch {
	case row.Late:
		row.When, row.Sub = day(i.Day.Format(time.DateOnly), now), word+", "+lowerFirst(relative(i.Day.Format(time.DateOnly), now))
	case i.Time != "":
		row.When, row.Sub = i.Time, word
		if main && i.Day.Equal(store.Today(now)) {
			row.Sub = untilWords(i, now)
		}
	default:
		row.When, row.Sub = relative(i.Day.Format(time.DateOnly), now), word
	}
	row.Actions = d.actions(i, row, main)
	return row
}

// datedWord is what happens then, in a word or two.
func datedWord(i tracker.Dated) string {
	switch i.Kind {
	case tracker.DatedInterview:
		return eventInterview
	case tracker.DatedAssessment:
		return "assessment due"
	case tracker.DatedReply:
		return "reply due"
	case tracker.DatedCloses:
		return "closes"
	case tracker.DatedExpiry:
		return "reaches your age limit"
	}
	return "booked"
}

// untilWords is how long there is to go to something timed today.
func untilWords(i tracker.Dated, now time.Time) string {
	if left, ahead := i.Until(now); ahead {
		left = left.Truncate(time.Minute)
		minutes := int(left.Minutes())
		hours := int(left.Hours())
		rest := minutes - hours*int(time.Hour/time.Minute)
		switch {
		case minutes == 0:
			return "starting now"
		case hours == 0:
			return "in " + strconv.Itoa(rest) + " min"
		case rest == 0:
			return "in " + strconv.Itoa(hours) + " h"
		}
		return "in " + strconv.Itoa(hours) + " h " + strconv.Itoa(rest) + " min"
	}
	if i.Underway(now) {
		left, _ := i.Until(now)
		if ago := int(-left.Minutes()); ago > 0 {
			return "started " + strconv.Itoa(ago) + " min ago"
		}
		return "starting now"
	}
	return "earlier today"
}

// details are the facts under a row's title.
func (d todayDrawing) details(i tracker.Dated) []string {
	switch i.Kind {
	case tracker.DatedInterview, tracker.DatedAssessment:
		var out []string
		if i.Place != "" {
			out = append(out, i.Place)
		}
		if who := firstNames(i.App.Contacts); who != "" {
			out = append(out, "With "+who)
		}
		return out
	case tracker.DatedCloses, tracker.DatedExpiry:
		if i.App.Status == store.StatusLead {
			facts := []string{"Fit not assessed"}
			if level := i.App.FitLevel(); level != "" {
				facts[0] = string(level) + " fit"
			}
			if pay := tracker.BriefPay(i.App.AdFacts); pay != "" {
				facts = append(facts, pay)
			}
			return []string{strings.Join(facts, ", ")}
		}
		if missing := missingNames(tracker.CoverageOf(i.App)); missing != "" {
			return []string{"Still needs a " + strings.Replace(missing, " and ", " and a ", 1) + "."}
		}
		return []string{readyWords(i.App)}
	}
	return nil
}

func readyWords(a store.Application) string {
	if a.ResumeOnly {
		return "The resume is ready."
	}
	return "Both files are ready."
}

func firstNames(contacts []store.Contact) string {
	var names []string
	for _, c := range contacts {
		if first, _, _ := strings.Cut(strings.TrimSpace(c.Name), " "); first != "" {
			names = append(names, first)
		}
	}
	return joinWords(names)
}

// actions offers the one thing to do about a row, then a quieter one.
func (d todayDrawing) actions(i tracker.Dated, row todayRow, main bool) []todayAction {
	open := todayAction{ID: "do-" + row.ID, Label: openLabel, Name: "Open " + row.Company, Href: row.Href, Primary: main}
	ref := eventRef(i)
	dialog := func(id, label, path string) todayAction {
		return todayAction{ID: id, Label: label, Name: label + " with " + row.Company, Get: d.app.dialogHref(path, row.app, paramEvent, ref)}
	}
	asks := func(id string) todayAction {
		how := dialog(id, wordHow, eventOutcomePath)
		how.Name = howName(row.Company)
		return how
	}
	reschedule := dialog("date-"+row.ID, "Reschedule", eventWhenPath)
	reschedule.Quiet = true
	if i.Kind == tracker.DatedReply {
		reschedule = d.replyDate(i.App, row.ID, "Change date")
		reschedule.Quiet = true
	}
	switch i.Kind {
	case tracker.DatedInterview, tracker.DatedAssessment:
		if i.Passed(d.env.Now) {
			how := asks(open.ID)
			how.Primary = main
			return []todayAction{how, reschedule}
		}
		brief := row.Href + "&" + paramBrief + "=" + ref
		actions := []todayAction{{ID: open.ID, Label: wordBriefing, Name: "Briefing for " + row.Company, Href: brief, Primary: main}}
		if i.Underway(d.env.Now) {
			how := asks("how-" + row.ID)
			how.Quiet = true
			return append(actions, how)
		}
		return append(actions, reschedule)
	case tracker.DatedCloses, tracker.DatedExpiry:
		switch {
		case i.App.Status == store.StatusLead:
			return []todayAction{d.move(i.App, store.StatusShortlisted, wordShortlist, wordShortlist+" "+row.Company, open.ID, main), d.dismiss(i.App, row.ID)}
		case tracker.Stage(i.App) == tracker.StageReady:
			return []todayAction{{ID: open.ID, Label: "Record as applied", Name: "Record " + row.Company + " as applied", Primary: main,
				Get: d.app.addressOf(movePath, fieldApp, row.app, fieldTo, store.StatusApplied, fieldOpened, modeOnly)},
				{ID: "open-" + row.ID, Label: openLabel, Name: open.Name, Href: row.Href, Quiet: true}}
		}
		return []todayAction{open}
	}
	return []todayAction{open, reschedule}
}

// move changes the Status at once, as the Move dialog would.
func (d todayDrawing) move(a store.Application, to, label, name, id string, main bool) todayAction {
	app := d.app.id(a.Folder)
	return todayAction{ID: id, Label: label, Name: name, Post: d.app.path(movePath), Primary: main,
		Fields: []hiddenField{{Name: fieldApp, Value: app}, {Name: fieldTo, Value: to}, {Name: fieldSeen, Value: seenAt(app, a.Status)}}}
}

func (d todayDrawing) dismiss(a store.Application, row string) todayAction {
	app := d.app.id(a.Folder)
	return todayAction{ID: "dismiss-" + row, Label: "Dismiss", Name: "Dismiss " + name(app, a), Post: d.app.path("/move/dismiss"), Quiet: true,
		Fields: []hiddenField{{Name: fieldApp, Value: app}, {Name: fieldSeen, Value: seenAt(app, a.Status)}}}
}

// changeDate opens the Edit dialog on one of the Application's dates.
func (d todayDrawing) changeDate(a store.Application, row, label, field string) todayAction {
	app := d.app.id(a.Folder)
	return todayAction{ID: "date-" + row, Label: label, Name: label + " for " + name(app, a), Quiet: true,
		Get: d.app.dialogHref(editPath, app, paramFocus, field)}
}

// replyDate asks when an offer needs its answer.
func (d todayDrawing) replyDate(a store.Application, row, label string) todayAction {
	app := d.app.id(a.Folder)
	return todayAction{ID: "date-" + row, Label: label, Name: label + " for " + name(app, a), Get: d.app.dialogHref(recordWhenPath, app, paramFor, forReply)}
}

// beside fills the column at the side.
func (d todayDrawing) beside(page *todayPage, today tracker.Today) {
	a, now := d.app, d.env.Now
	plain := func(x store.Application, part, note string) todayRow {
		id := a.id(x.Folder)
		return todayRow{ID: part + "-" + id, app: id, Href: a.homeFrom(fromToday, x), Company: name(id, x), Sub: note}
	}
	for _, x := range today.Offers {
		row := plain(x, "offer", "No reply date recorded")
		row.Actions = []todayAction{d.replyDate(x, row.ID, "Add reply date")}
		if x.NextStep != nil {
			at, days, _ := schedule.DaysFrom(x.NextStep.Day(), now)
			row.Sub = "Reply by "
			if days < 0 {
				row.Sub = "Reply was due "
			}
			row.Sub += withDay(at, now) + ", " + lowerFirst(relative(x.NextStep.Day(), now))
			row.Actions = []todayAction{{ID: "do-" + row.ID, Label: openLabel, Name: "Open the offer from " + row.Company, Href: row.Href}}
		}
		page.Offers = append(page.Offers, row)
	}

	page.Accepted, page.OpenCount = today.Ending.Accepted(), len(today.Sent)+len(today.Unsent)
	if page.OpenCount > 0 {
		page.CloseSearch = a.path(closeSearchPath)
		var left []string
		if n := len(today.Sent); n > 0 {
			left = append(left, counted(n, "application", "applications")+" you sent")
		}
		if n := len(today.Unsent); n > 0 {
			said := counted(n, "application", "applications")
			if len(left) > 0 {
				said = lowerFirst(counted(n, "other", "others"))
			}
			left = append(left, said+" you never sent")
		}
		page.Open = strings.Join(left, ", and ") + ". Rolecall has stopped asking about them."
	}

	follow := make([]todayRow, 0, len(today.FollowUps))
	for _, f := range today.FollowUps {
		follow = append(follow, d.followUp(f))
	}
	follow = d.hold(partFollowUp, follow)
	page.FollowUpsDue = len(today.FollowUps)
	if page.FollowUpsDue > maxNamed {
		page.Round = a.path(roundPath)
	}
	page.FollowUps = follow[:min(len(follow), todayFollowUps)]
	if len(follow) > todayFollowUps {
		page.AllFollowUps = a.address(waitingScreen, listState{asks: map[string]string{tracker.AskSilent: tracker.AnswerDue}})
	}

	for _, x := range today.Ready[:min(len(today.Ready), todayFollowUps)] {
		page.Ready = append(page.Ready, plain(x, "ready", readyWords(x)+" "+closesWords(x, now)))
	}
	if len(today.Leads) <= todayLeads {
		for _, x := range today.Leads {
			page.Leads = append(page.Leads, plain(x, "lead", x.Title+". "+closesWords(x, now)))
		}
	} else {
		page.LeadsSummary = d.leadsSummary(today.Leads)
	}
	if profile, err := a.workspace.ReadMasterProfile(); err == nil {
		if _, missing := store.ContactFields(string(profile.Bytes())); len(missing) > 0 {
			page.AddDetails = a.path(profileScreen.Path)
		}
	}
}

func closesWords(a store.Application, now time.Time) string {
	if at, _, ok := schedule.DaysFrom(a.Closes, now); ok {
		return "Closes " + withDay(at, now)
	}
	return "No closing date"
}

// isNew reports an Application added since yesterday.
func (d todayDrawing) isNew(x store.Application) bool {
	if len(x.StatusLog) == 0 {
		return false
	}
	day, ok := store.LocalDay(x.StatusLog[0].At, d.env.Now.Location())
	return ok && schedule.DaysBetween(day, store.Today(d.env.Now)) <= 1
}

func (d todayDrawing) leadsSummary(leads []store.Application) []phrase {
	now := d.env.Now
	soon, added := 0, 0
	for _, x := range leads {
		if at, ok := schedule.Deadline(x, d.env.Rules); ok && schedule.DaysBetween(store.Today(now), at) <= schedule.SoonDays {
			soon++
		}
		if d.isNew(x) {
			added++
		}
	}
	out := []phrase{{Text: counted(len(leads), "Lead", "Leads"), Href: d.app.path(leadsScreen.Path)}}
	if soon > 0 {
		out = append(out, phrase{Text: ", " + strconv.Itoa(soon) + " closing within a week"})
	}
	out = append(out, phrase{Text: "."})
	if added > 0 {
		out = append(out, phrase{Text: " "},
			phrase{Text: counted(added, "is", "are") + " new since yesterday", Href: d.app.address(leadsScreen, listState{sort: sortNewest})}, phrase{Text: "."})
	}
	return out
}

func (d todayDrawing) followUp(f tracker.FollowUp) todayRow {
	a := d.app
	id := a.id(f.App.Folder)
	company := name(id, f.App)
	since := "you applied"
	switch {
	case schedule.FollowedUpLater(f.App, d.env.Now.Location()):
		since = "you followed up"
	case f.App.Status == store.StatusInterviewing:
		since = "the last step"
	}
	row := todayRow{ID: "follow-" + id, app: id, Href: a.homeFrom(fromToday, f.App), Company: company,
		Sub: plural(schedule.DaysBetween(f.Since, store.Today(d.env.Now)), "day", "days") + " since " + since}
	row.Actions = []todayAction{{ID: "do-" + row.ID, Label: "Followed up", Name: "Followed up with " + company,
		Post: a.path("/move/followed-up"), Fields: []hiddenField{{Name: fieldApp, Value: id}}}}
	closed := d.move(f.App, store.StatusRejected, "No reply. Close it", "No reply from "+company+". Close it", "quiet-"+row.ID, false)
	closed.Fields = append(closed.Fields, hiddenField{Name: fieldCloseReason, Value: store.CloseReasons[0]})
	later := todayAction{ID: "date-" + row.ID, Label: "Remind me later…", Name: "Remind me later about " + company,
		Get: a.dialogHref(recordWhenPath, id, paramFor, forLater)}
	row.Menu = []todayAction{
		{ID: "no-" + row.ID, Label: "They said no…", Name: company + " said no", Get: a.addressOf(movePath, fieldApp, id, fieldTo, store.StatusRejected, fieldOpened, modeOnly)},
		later, closed,
	}
	return row
}

// hold keeps what was finished on this visit in its place, and marks what the last change was
// about, so that focus follows it.
func (d todayDrawing) hold(part string, rows []todayRow) []todayRow {
	visit := &d.app.visit
	for i := range rows {
		rows[i].Fresh = d.answering && visit.latest == rows[i].app
	}
	undo := d.app.undoLog.current()
	return visit.hold(part, rows, func(row todayRow) todayRow {
		now, there := d.apps[row.app]
		row.Done = ""
		if there {
			row.Done = cmp.Or(visit.done[row.app].said, d.finished(now))
		}
		row.Undo = nil
		if undo != nil && undo.seq == visit.done[row.app].seq {
			row.Undo = undo
		}
		row.Fresh = d.answering && visit.latest == row.app
		return row
	})
}

// finished says what has become of an Application the Owner did something about, as it is
// now, or "" for one with nothing left to say.
func (d todayDrawing) finished(a store.Application) string {
	now := d.env.Now
	again := ""
	if f, ok := tracker.FollowUpFor(a, d.app.eventsOf(a), d.env); ok {
		again = " Follow up from " + withDay(f.Due, now) + "."
	}
	if followed, ok := store.LocalDay(a.FollowedUp, now.Location()); ok && followed.Equal(store.Today(now)) && schedule.FollowUpStatus(a.Status) {
		return "Followed up." + strings.Replace(again, "Follow up from", "Next due", 1)
	}
	if changed := schedule.LastChange(a); changed != nil {
		if on, ok := store.LocalDay(changed.At, now.Location()); !ok || !on.Equal(store.Today(now)) {
			return "Date changed."
		}
	}
	switch a.Status {
	case store.StatusApplied:
		return "Applied." + again
	case store.StatusShortlisted:
		return "Shortlisted."
	case store.StatusDraft:
		return "Moved to " + preparingScreen.Name + "."
	case store.StatusInterviewing:
		return "They want to talk."
	case store.StatusOffer:
		return "They made an offer."
	case store.StatusAccepted:
		return "You accepted."
	case store.StatusRejected:
		if a.CloseReason == store.CloseReasons[0] {
			return "Closed. No reply."
		}
		return "Closed."
	case store.StatusWithdrawn:
		return "You withdrew."
	case store.StatusDismissed:
		return "Dismissed."
	}
	return ""
}

// doneToday is what was finished earlier today, less what the page still shows in place.
func (d todayDrawing) doneToday(page *todayPage, apps []store.Application) []todayRow {
	shown := map[string]bool{}
	mark := func(rows []todayRow) {
		for _, r := range rows {
			shown[r.app] = shown[r.app] || r.Done != ""
		}
	}
	for _, g := range page.Groups {
		mark(g.Rows)
	}
	if page.Missed != nil {
		mark(page.Missed.Rows)
	}
	mark(page.FollowUps)

	now := d.env.Now
	onToday := func(at string) bool {
		day, ok := store.LocalDay(at, now.Location())
		return ok && day.Equal(store.Today(now))
	}
	type done struct {
		row todayRow
		at  string
	}
	var all []done
	for _, a := range apps {
		id := d.app.id(a.Folder)
		// An ad a Search rule turned away is not the Owner's doing.
		if a.Malformed != nil || a.Filtered() || shown[id] {
			continue
		}
		at := ""
		if log := schedule.EffectiveLog(a); len(log) > 1 && onToday(log[len(log)-1].At) {
			at = log[len(log)-1].At
		}
		if onToday(a.FollowedUp) && schedule.FollowUpStatus(a.Status) {
			at = max(at, a.FollowedUp)
		}
		if at == "" {
			continue
		}
		all = append(all, done{at: at, row: todayRow{ID: "done-" + id, app: id, Href: d.app.homeFrom(fromToday, a), Company: name(id, a), Done: d.finished(a)}})
	}
	slices.SortStableFunc(all, func(a, b done) int { return strings.Compare(b.at, a.at) })
	var out []todayRow
	for _, x := range all[:min(len(all), todayDone)] {
		out = append(out, x.row)
	}
	return out
}
