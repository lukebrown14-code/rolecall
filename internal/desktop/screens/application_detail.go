package screens

import (
	"cmp"
	"errors"
	"html/template"
	"net/http"
	"os"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/lukebrown14-code/rolecall/internal/schedule"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// The Application detail inside the record pane (templates/application/detail.html): the header's
// facts, the reading tabs, the side rail's sent copies, files and people, and the dialogs
// they open. The open tab is in the address, beside the chosen Application.

// paramTab is the address parameter of the open reading tab; the first tab has no value.
const paramTab = "tab"

// The reading tabs, in the design's order.
const (
	tabOverview   = "overview"
	tabJD         = "jd"
	tabFit        = "fit"
	tabGaps       = "gaps"
	tabNotes      = "notes"
	tabActivity   = "activity"
	tabInterviews = "interviews"
)

var readingTabs = []struct{ id, label string }{
	{tabOverview, "Overview"}, {tabJD, "Description"}, {tabFit, "Fit"},
	{tabGaps, "Gaps"}, {tabNotes, "Notes"}, {tabActivity, "Activity"}, {tabInterviews, "Interviews"},
}

// The Markdown files of an Application a screen reads, as the side rail lists them.
const (
	fileJD     = "jd.md"
	fileFit    = "fit.md"
	fileGaps   = "gaps.md"
	fileResume = "resume.md"
	fileLetter = "cover-letter.md"
	fileNotes  = "notes.md"
)

var markdownFiles = []string{fileJD, fileFit, fileGaps, fileResume, fileLetter, fileNotes, "prep.md", "follow-up.md", "answers.md"}

const (
	noJD        = "No job description recorded."
	noReasoning = "No reasoning recorded."
	noNotes     = "No notes yet."
	// recentEvents is how many of the history the Overview shows.
	recentEvents = 3
	// gone answers a request for an Application or a file that is not there any more.
	gone = "That is not there any more. Reload the page."
)

// readTab is the tab an address names, or "" for the first and for one there is none of.
func readTab(value string) string {
	for _, t := range readingTabs[1:] {
		if t.id == value {
			return value
		}
	}
	return ""
}

// document is one file as a reading tab shows it: its HTML, or a line saying why not.
type document struct {
	HTML  template.HTML
	Empty string
}

// detailView is what templates/application/detail.html draws beside recordView.
type detailView struct {
	Facts  string // the header's line of terms and pay
	Ad     string // opens the ad's facts
	Agenda string // opens the day of the record's main date, "" when there is none
	Tabs   tabStrip
	To     map[string]string // each tab's address, by its id

	// Overview: a role not yet sent shows what it is and how it fits; a sent one what to
	// do and what happened.
	Sent       bool
	Excerpt    document
	Assessment store.RoleAssessment
	Interest   interestView
	LegacyFit  string
	FitHead    string
	Fit        document
	Gap        document
	Recent     []timelineEvent
	Latest     *noteView
	// OldDetails are the lines of meta.yml that Rolecall does not use, shown as plain text,
	// or OldDetailsProblem why they cannot be read.
	OldDetails, OldDetailsProblem string

	// The other tabs: Doc is the tab's file, History the Activity tab's lines.
	Doc     document
	History []timelineEvent
	Events  applicationEventsView
	AddNote string // opens the Add note dialog
	// Open is the "Open in editor" button for the open tab's file, nil for a tab that
	// shows no Markdown file (Overview, Activity).
	Open *editorButton

	// Primary is the action for the current Status, beside the record's main date.
	Primary *railPrimary

	Handoff   string
	Prompts   []copyPrompt
	Submitted *submittedView
	Files     filesView
	People    []personView
}

// railPrimary is the action beside the facts. It goes to a reading tab (Tab) or opens a dialog
// (Dialog); the template draws whichever is set.
type railPrimary struct {
	ID, Label   string
	Tab, Dialog string
}

// primaryOf is the action for r's Status. Files and follow-ups supply their own actions.
func (a *app) primaryOf(r store.Application, d *detailView, id string, followUpDue bool) *railPrimary {
	if store.ClosedStatus(r.Status) {
		return &railPrimary{ID: "record-change-status", Label: "Change status", Dialog: a.dialogHref("/move", id)}
	}
	switch r.Status {
	case store.StatusLead:
		if d.Tabs.Current == tabJD || d.Tabs.Current == tabFit {
			return &railPrimary{ID: "record-start-draft", Label: "Start draft →", Dialog: a.dialogHref("/move", id, fieldTo, store.StatusDraft)}
		}
		return &railPrimary{ID: "record-review", Label: "Review opportunity →", Tab: d.To[tabJD]}
	case store.StatusApplied, store.StatusOffer:
		if followUpDue {
			return nil
		}
		label := "Add next step"
		if r.NextStep != nil && r.NextStep.At != "" {
			label = "Edit next step"
		}
		return &railPrimary{ID: "record-next-step", Label: label, Dialog: a.dialogHref(editPath, id, paramFocus, string(tracker.KeyNextAt))}
	case store.StatusInterviewing:
		if tab := d.To[tabInterviews]; tab != "" && d.Tabs.Current != tabInterviews {
			events, err := a.workspace.ApplicationEvents(id)
			if err != nil {
				return nil
			}
			now := time.Now()
			if i := slices.IndexFunc(events, func(e store.ApplicationEvent) bool {
				return strings.TrimSpace(e.Outcome) == "" && e.CanPrepare(now)
			}); i >= 0 {
				return &railPrimary{ID: "record-prepare", Label: "Prepare for interview →",
					Tab: tab + "#application-event-" + strconv.FormatInt(events[i].ID, 10)}
			}
		}
	case store.StatusDismissed:
		return &railPrimary{ID: "record-restore", Label: "Restore lead", Dialog: a.dialogHref("/move", id)}
	}
	return nil
}

// gotoLink is a link from one reading tab to another.
type gotoLink struct{ Tab, Label, Href string }

// Goto is the link to a tab, under a label.
func (d *detailView) Goto(tab, label string) gotoLink { return gotoLink{tab, label, d.To[tab]} }

// noteView is one note as it is shown.
type noteView struct {
	Heading string
	Body    template.HTML
}

// personView is one Person of the Application. Href is how to reach them, when that is a
// link.
type personView struct{ Name, Detail, Reach, Href, Initials string }

type timelineEvent struct {
	At, Date, Label, Detail string
	Files                   []submittedRow
}

func (e timelineEvent) Text() string { return join([]string{e.Date, e.Label, e.Detail}) }

// dialogHref is the address of a dialog or an action about one Application.
func (a *app) dialogHref(path, id string, more ...string) string {
	return a.addressOf(path, append([]string{paramApp, id}, more...)...)
}

// chosen is the Application an address names, read now, or false for one that is not
// there, cannot be read or leads outside jobs/. The id is hostile.
func (a *app) chosen(id string) (store.Application, bool) {
	folder := a.folderOf(id)
	if folder == "" || !store.MetaInJobs(a.workspace.Root(), folder) {
		return store.Application{}, false
	}
	r, err := a.workspace.ScanFolder(folder)
	if err != nil || r == nil || r.Malformed != nil {
		return store.Application{}, false
	}
	return *r, true
}

// detail is the record pane's content for r, on the screen and state that show it.
func (a *app) detail(r store.Application, env tracker.Env, ws workspaceFacts, spec *listSpec, state listState, when timing) *detailView {
	if r.Malformed != nil {
		return nil
	}
	id := a.id(r.Folder)
	d := &detailView{Facts: adLine(r, ws), Ad: a.dialogHref("/record/ad", id), To: map[string]string{},
		AddNote: a.dialogHref("/record/note", id), People: peopleOf(r), Handoff: a.dialogHref(handoffPath, id),
		Prompts: promptsForApplication(id)}
	if r.SubmissionState == store.SubmissionPrepared {
		d.Facts = "Review or cancel the prepared submission in your Harness. " + d.Facts
	}
	if r.SubmissionState == store.SubmissionVerify {
		d.Facts = "Check the submission with your Harness before applying again. " + d.Facts
	}
	if day := when.Day; day != "" {
		d.Agenda = a.dialogHref("/record/agenda", id, "day", day)
	}

	notes, notesProblem := a.readingText(r.Folder, fileNotes)
	written := notesIn(notes)
	shown := tabOverview
	d.Tabs = tabStrip{Label: "Application sections", Target: "#record-body"}
	for _, t := range readingTabs {
		if t.id == tabInterviews && (!a.workspace.Imported() || a.workspace.ArchivedApplication(r.Folder)) {
			continue
		}
		// Gaps appears only once it is written, but an address that asks for it is still
		// answered below, by name, rather than falling back to Overview without a word (D21).
		if t.id == tabGaps && !r.GapsHasText && state.tab != tabGaps {
			continue
		}
		there := state
		there.app, there.auto, there.tab = id, false, readTab(t.id)
		tab := readingTab{ID: t.id, Label: t.label, Href: a.address(spec.screen, there)}
		if t.id == tabNotes {
			tab.Count = len(written)
		}
		if state.tab == t.id {
			shown = t.id
		}
		d.To[t.id] = tab.Href
		d.Tabs.Tabs = append(d.Tabs.Tabs, tab)
	}
	d.Tabs.Current = shown
	if name, ok := editorTabFiles[shown]; ok {
		d.Open = a.openButton(id, editKindPage, name, "", 0)
	}

	d.Sent = !r.Unsent() && r.Status != store.StatusDismissed
	sent := a.sentCopy(r)
	d.Submitted = a.submitted(id, sent, env)
	d.Files = a.files(r, id, sent)
	history := historyOf(r, env)
	switch shown {
	case tabOverview:
		a.overview(d, r, history, env)
		if lines, err := a.workspace.OldDetails(r.Folder); err != nil {
			d.OldDetailsProblem = "meta.yml can’t be read. A link is not followed."
		} else {
			d.OldDetails = store.DocumentText(strings.Join(lines, "\n"))
		}
		if len(written) > 0 {
			last := written[len(written)-1] // a note is added at the end
			d.Latest = &noteView{Heading: last.Heading, Body: prose([]byte(last.Body))}
		}
	case tabJD:
		d.Doc = a.document(r.Folder, fileJD, fileJD+" is gone")
	case tabFit:
		d.FitHead = "Fit · " + r.FitLevel().String()
		d.LegacyFit = r.Fit
		d.Assessment = r.Assessment
		d.Interest = a.interest(r)
		if r.HasFit || r.Assessment.Fit == "" {
			d.Doc = a.document(r.Folder, fileFit, fileFit+" is gone")
		}
		if !r.HasFit {
			d.Open = nil
		}
		d.Gap = a.gap(r)
	case tabGaps:
		d.Doc = a.document(r.Folder, fileGaps, fileGaps+" is gone")
	case tabNotes:
		if !r.HasNotes {
			d.Open = nil
		}
		switch {
		case notesProblem != "":
			d.Doc = document{Empty: notesProblem}
		case strings.TrimSpace(string(notes)) == "":
			d.Doc = document{Empty: noNotes}
		default:
			d.Doc = document{HTML: prose(notes)}
		}
	case tabActivity:
		d.History = history
	case tabInterviews:
		d.Events = a.applicationEvents(id)
	}

	d.Primary = a.primaryOf(r, d, id, when.Heading == followUpDue)

	return d
}

// overview fills the first tab.
func (a *app) overview(d *detailView, r store.Application, history []timelineEvent, env tracker.Env) {
	if d.Sent {
		if sent := d.Submitted; sent != nil && sent.At != "" && len(sent.Rows) > 0 {
			i := slices.IndexFunc(history, func(e timelineEvent) bool {
				d, ok := store.LocalDay(e.At, env.Now.Location())
				return ok && d.Format(time.DateOnly) <= sent.At
			})
			if i < 0 {
				i = len(history)
			}
			date := sent.Date
			if spansYears(schedule.EffectiveLog(r), env.Now) {
				if t, ok := store.LocalDay(sent.At, env.Now.Location()); ok {
					date = t.Format(fullDate)
				}
			}
			history = slices.Insert(history, i, timelineEvent{At: sent.At, Date: date, Label: "Submitted files", Files: sent.Rows})
		}
		d.Recent = history[:min(len(history), recentEvents)]
		return
	}
	d.Excerpt = excerpt(a.readingText(r.Folder, fileJD))
	if d.Excerpt.HTML == "" && d.Excerpt.Empty == "" {
		d.Excerpt.Empty = noJD
	}
	d.FitHead = "Fit · " + r.FitLevel().String()
	if r.Assessment.Fit != "" {
		d.Fit = excerpt([]byte(r.Assessment.FitEvidence), "")
	} else {
		d.Fit = excerpt(a.readingText(r.Folder, fileFit))
	}
	if d.Fit.HTML == "" && d.Fit.Empty == "" {
		d.Fit.Empty = noReasoning
	}
	d.Gap = a.gap(r)
}

// gap is the start of gaps.md, led by the word, or nothing when there is none.
func (a *app) gap(r store.Application) document {
	if !r.GapsHasText {
		return document{}
	}
	text, problem := a.readingText(r.Folder, fileGaps)
	if problem != "" {
		return document{Empty: problem}
	}
	block := firstParagraph(text)
	if isParagraph(block) {
		block = append([]byte("**Gap** · "), block...)
	} else {
		block = append([]byte("**Gap**\n\n"), block...)
	}
	return document{HTML: prose(block)}
}

// readingText is a file's text, and a line to show instead when there is a file that
// cannot be shown. A missing one is no text and no line.
func (a *app) readingText(folder, name string) (text []byte, problem string) {
	text, err := a.workspace.ReadText(folder, name)
	switch {
	case err == nil:
		return text, ""
	case errors.Is(err, os.ErrNotExist):
		return nil, ""
	case errors.Is(err, store.ErrTextTooLarge):
		return nil, name + " is too large to show here."
	}
	return nil, name + " can’t be read. A link is not followed."
}

// document is a whole file for a tab, or empty's words when it has none. A reader names its
// file, so a tab whose file is not there says so rather than falling back to another tab
// without a word (D21).
func (a *app) document(folder, name, empty string) document {
	text, problem := a.readingText(folder, name)
	switch {
	case problem != "":
		return document{Empty: problem}
	case strings.TrimSpace(string(text)) == "":
		return document{Empty: empty}
	}
	return document{HTML: prose(text)}
}

// excerpt is the first paragraph of what readingText gave.
func excerpt(text []byte, problem string) document {
	if problem != "" {
		return document{Empty: problem}
	}
	block := firstParagraph(text)
	if len(block) == 0 {
		return document{}
	}
	return document{HTML: prose(block)}
}

// adLine is what the header says of the ad beside its link.
func adLine(r store.Application, ws workspaceFacts) string {
	pay := queuePay(r.AdFacts, ws)
	recruiter := ""
	if r.Recruiter != "" && !strings.EqualFold(r.Recruiter, r.Company) {
		recruiter = "via " + r.Recruiter
	}
	return join([]string{tracker.TermText(r.AdFacts), pay, recruiter})
}

// adWord words an ad-fact value the meta.yml reader keeps as one token: "not-offered" as
// "Not offered". The reference shows each value in words, not its stored spelling.
func adWord(value string) string {
	words := strings.NewReplacer("-", " ", "_", " ").Replace(value)
	if words == "" {
		return ""
	}
	return strings.ToUpper(words[:1]) + words[1:]
}

func closeReason(r store.Application) string {
	if label := tracker.CloseReasonLabel(r.CloseReason); label != "" {
		return label
	}
	return "No reason recorded"
}

// historyOf is the timeline, newest first: each Status of status_log, undone moves taken
// out, and the last follow-up the Owner recorded. When the stops span years every one
// carries its year, so two stops on the same day of different years never read alike (D3).
func historyOf(r store.Application, env tracker.Env) []timelineEvent {
	log := schedule.EffectiveLog(r)
	years := spansYears(log, env.Now)
	date := func(at string) string {
		if years {
			if t, ok := store.LocalDay(at, env.Now.Location()); ok {
				return t.Format(fullDate)
			}
		}
		return day(at, env.Now)
	}
	events := make([]timelineEvent, 0, len(log)+1)
	for i, e := range log {
		at := date(e.At)
		if e.Approx {
			at = "About " + at
		}
		reason := ""
		if i == len(log)-1 && store.ClosedStatus(e.Status) && r.CloseReason != "" {
			reason = closeReason(r)
		}
		events = append(events, timelineEvent{At: e.At, Date: at, Label: e.Status, Detail: reason})
	}
	if r.FollowedUp != "" {
		events = append(events, timelineEvent{At: r.FollowedUp, Date: date(r.FollowedUp), Label: "Followed up"})
	}
	// By the day shown, so a follow-up sits among the moves; on one day the log's order stands.
	dayOf := func(at string) string {
		if t, ok := store.LocalDay(at, env.Now.Location()); ok {
			return t.Format(time.DateOnly)
		}
		return at
	}
	slices.SortStableFunc(events, func(a, b timelineEvent) int { return strings.Compare(dayOf(a.At), dayOf(b.At)) })
	slices.Reverse(events)
	return events
}

// fullDate is a date in full as the timeline words it: "25 Sep 2026".
const fullDate = "2 Jan 2006"

// spansYears reports whether a Status log has an entry outside this year, so its timeline
// gives every stop its year.
func spansYears(log []store.StatusEntry, now time.Time) bool {
	return slices.ContainsFunc(log, func(e store.StatusEntry) bool {
		t, ok := store.LocalDay(e.At, now.Location())
		return ok && t.Year() != now.Year()
	})
}

func peopleOf(r store.Application) []personView {
	var out []personView
	for _, c := range r.Contacts {
		p := personView{Name: c.Name, Detail: c.Role, Reach: c.Reach()}
		if p.Name == "" {
			p.Name = c.Role
			p.Detail = ""
		}
		parts := strings.Fields(p.Name)
		for _, part := range parts[:min(maxInitials, len(parts))] {
			initial, _ := utf8.DecodeRuneInString(part)
			p.Initials += string(initial)
		}
		switch {
		case c.Email != "" && !strings.ContainsAny(c.Email, "?&# "):
			p.Href = "mailto:" + c.Email
		case c.Email == "":
			p.Href = webAddress(c.URL)
		}
		out = append(out, p)
	}
	return out
}

// detailRoutes registers what the record pane opens, with the templates the list screens
// draw with.
func (a *app) detailRoutes(r router, t *template.Template) {
	r.get("/record/ad", a.adDialog(t))
	r.get("/record/agenda", a.agendaDialog(t))
	r.get("/record/note", a.noteDialog(t))
	r.post("/record/note", a.addNote(t))
	r.post(interestPath, a.saveInterest(t))
	a.fileRoutes(r, t)
}

// adRow is one fact of the ad.
type adRow struct{ Label, Value, Warn string }

type adDialogView struct {
	Title       string
	Facts       []adRow
	URL, Text   string // Text is the address as written, when it is not one to open
	Aggregator  string
	Description document
}

// adDialog is what the ad says: GET /record/ad?app=.
func (a *app) adDialog(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		r, ok := a.chosen(q.URL.Query().Get(paramApp))
		if !ok {
			http.Error(w, gone, http.StatusNotFound)
			return
		}
		env, ws := a.env()
		pay, warn := tracker.PayText(r.AdFacts, ws.payFX)
		posted := r.Posted
		if posted != "" {
			posted = day(posted, env.Now)
		}
		closes := ""
		switch {
		case r.Closes != "":
			closes = day(r.Closes, env.Now)
		case r.ClosesUnclear:
			closes = "Date unclear"
		}
		v := adDialogView{Title: r.CompanyLabel() + " · Job ad", Facts: []adRow{
			{Label: "Employer", Value: cmp.Or(r.Company, "Unknown")},
			{Label: "Recruiter", Value: cmp.Or(r.Recruiter, "Not recorded")},
			{Label: "Source", Value: cmp.Or(r.Source, "Unknown")},
			{Label: "Terms", Value: cmp.Or(tracker.TermText(r.AdFacts), "Unknown")},
			{Label: labelSalary, Value: cmp.Or(pay, "Not listed"), Warn: warn},
			{Label: "Sponsorship", Value: cmp.Or(adWord(r.Sponsorship), "Unknown")},
			{Label: "Posted", Value: cmp.Or(join([]string{posted, r.PostedLabel}), "Unknown")},
			{Label: "Closes", Value: cmp.Or(closes, "Unknown")},
		}, URL: webAddress(r.URL), Text: r.URL, Aggregator: webAddress(r.AggregatorURL)}
		more := func(label, value string) {
			if value != "" {
				v.Facts = append(v.Facts, adRow{Label: label, Value: value})
			}
		}
		if r.Applicants != nil {
			more("Applicants", strconv.Itoa(*r.Applicants))
		}
		checked := ""
		if r.ListingChecked != "" {
			checked = "checked " + day(r.ListingChecked, env.Now)
		}
		more("Listing", join([]string{adWord(r.Listing), checked}))
		if r.JDCompleteness == store.JDBlurb {
			more("Ad text", tracker.AdBadgeBlurbText)
		} else {
			more("Ad text", adWord(r.JDCompleteness))
		}
		query := ""
		if r.SearchQuery != "" {
			query = strconv.Quote(r.SearchQuery)
		}
		more("Added by", join([]string{adWord(r.AddedBy), query}))
		if r.Filtered() {
			more("Filtered", join([]string{tracker.FilterReasonLabel(r.FilterReason), r.FilterNote}))
		}
		v.Description = a.document(r.Folder, fileJD, noJD)
		draw(w, t, "record-ad", v)
	}
}

type agendaRow struct {
	Company, Title, When, About, Href string
	Current                           bool
}

type agendaView struct {
	Title, Caption string
	Rows           []agendaRow
}

// agendaDialog is everything dated on one day: GET /record/agenda?day=&app=.
func (a *app) agendaDialog(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		on, err := time.Parse(time.DateOnly, q.URL.Query().Get("day"))
		if err != nil {
			http.Error(w, gone, http.StatusNotFound)
			return
		}
		apps, err := a.applications(false)
		if err != nil {
			http.Error(w, "rolecall cannot read the jobs folder in this Workspace.", http.StatusInternalServerError)
			return
		}
		env, _ := a.env()
		v := agendaView{Title: on.Format("Monday, 2 January"), Caption: "All Tracks · " + strconv.Itoa(on.Year())}
		current := q.URL.Query().Get(paramApp)
		screens := map[tracker.Screen]screen{tracker.Leads: leadsScreen, tracker.Drafts: draftsScreen, tracker.Pipeline: pipelineScreen}
		for _, item := range tracker.AgendaOn(apps, env, on.Format(time.DateOnly)) {
			r, id := item.App, a.id(item.App.Folder)
			when := "Ad expires"
			switch {
			case item.Step != nil:
				when = join([]string{item.Step.Time(), item.Step.What})
				if when == "" {
					when = stepName(r.Status)
				}
			case item.Closes:
				when = "Closes"
			}
			where, _ := tracker.Location(r)
			v.Rows = append(v.Rows, agendaRow{Company: r.CompanyLabel(), Title: r.Title, When: when,
				About: join([]string{r.Status, tracker.TrackLabel(r.Track)}), Current: id == current,
				Href: a.address(screens[where], listState{app: id})})
		}
		draw(w, t, "record-agenda", v)
	}
}

type noteDialogView struct {
	Action, Label, Was, Value string
	Invalid                   bool
	Actions                   dialogActions
}

const noteCommit = "Save note"

// noteDialog is the form that adds a note: GET /record/note?app=.
func (a *app) noteDialog(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		r, ok := a.chosen(q.URL.Query().Get(paramApp))
		if !ok {
			http.Error(w, gone, http.StatusNotFound)
			return
		}
		notes, err := a.workspace.ReadNotes(r.Folder)
		if err != nil {
			http.Error(w, "notes.md can’t be read. A link is not followed.", http.StatusConflict)
			return
		}
		draw(w, t, "record-note", noteDialogView{Action: a.dialogHref("/record/note", a.id(r.Folder)),
			Label: r.CompanyLabel(), Was: notes.Revision(), Actions: dialogActions{Commit: noteCommit}})
	}
}

// addNote is POST /record/note?app=. A refusal draws the form again with what was typed.
func (a *app) addNote(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		r, ok := a.chosen(q.URL.Query().Get(paramApp))
		if !ok {
			http.Error(w, gone, http.StatusNotFound)
			return
		}
		if err := q.ParseForm(); err != nil {
			http.Error(w, "That note is too long to save.", http.StatusRequestEntityTooLarge)
			return
		}
		id := a.id(r.Folder)
		v := noteDialogView{Action: a.dialogHref("/record/note", id), Label: r.CompanyLabel(),
			Was: q.PostForm.Get("was"), Value: q.PostForm.Get("note"), Actions: dialogActions{Commit: noteCommit}}
		if strings.TrimSpace(v.Value) == "" {
			v.Invalid, v.Actions.Error = true, "Write a note before saving."
			draw(w, t, "record-note", v)
			return
		}
		env, _ := a.env()
		folder := r.Folder
		var before store.Notes
		var wrote string
		var err error
		// The write and its Undo are recorded together, as a move's are (undo.go): another
		// tab's change in between must not leave the button naming the wrong one.
		undo := a.undoLog.change(func() (string, undoFunc) {
			before, wrote, err = a.workspace.AddNote(folder, env.Now.Format("2 Jan 2006"), v.Value, v.Was)
			if err != nil && !store.Made(err) {
				return "", nil
			}
			return name(id, r) + " · Note added", func() (string, error) {
				if err := a.workspace.PutNotesBack(folder, before, wrote); err != nil {
					return "", err
				}
				a.changedNow(id)
				return "", nil
			}
		})
		message := "Note saved"
		if store.Made(err) {
			// The note is there. Saving it again would add it twice.
			message += " · " + err.Error()
		} else if err != nil {
			v.Actions.Error = "notes.md could not be saved. Your note is kept here."
			if errors.Is(err, store.ErrNotesChanged) {
				if now, err := a.workspace.ReadNotes(r.Folder); err == nil {
					v.Was = now.Revision()
					v.Actions.Error = "notes.md changed since you opened this. Save again to add your note above the newer text."
				}
			}
			draw(w, t, "record-note", v)
			return
		}
		a.changedNow(id)
		draw(w, t, "feedback", feedback{Message: message, Undo: undo})
	}
}

// changedNow tells every open page that an Application was just written, without waiting
// for the watcher.
func (a *app) changedNow(id string) { a.hub.broadcast(changed([]string{id})) }
