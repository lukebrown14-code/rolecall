package screens

import (
	"cmp"
	"html/template"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/schedule"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// What a record keeps: its dates, notes, Fit and ad in the main column, and its files, people,
// prompts and history beside them.

// recordDates is the block of interviews and dates.
type recordDates struct {
	Show bool
	Add  *todayAction
	Rows []recordDate
}

// recordDate is one interview, assessment or other date.
type recordDate struct {
	ID, Day, Clock, Title, About, Notes string
	Outcome                             string
	Off                                 string // why it will not happen
	Late                                bool
	Actions                             []todayAction
}

// recordNotes is notes.md and the form that adds to it. Problem stands for notes that cannot
// be read.
type recordNotes struct {
	Body    template.HTML
	Problem string
	Edit    string
	Form    noteForm
}

// recordFit is why the job fits, or does not.
type recordFit struct {
	Level, Evidence, Gaps, Carries, Unclear string
	// Doc and GapDoc are fit.md and gaps.md, for a Fit judged before Rolecall kept it itself.
	Doc, GapDoc document
	Earlier     string
	EarlierDoc  document
	Suggest     *todayAction
	Suggested   string
	Reason      string
}

// recordAd is the ad as it was saved.
type recordAd struct {
	URL, Partial string
	Facts        []adRow
	Doc          document
	Has, Open    bool
	Paste        string // where the text is sent, for an ad with none kept
}

// recordSide is the column beside.
type recordSide struct {
	Sent      *submittedView
	SentNote  string
	WasSent   bool
	Files     filesView
	Need      string // what the ad says of a cover letter
	Count     int    // files under All files
	People    []personView
	AddPerson string
	Prompts   []copyPrompt
	Handoff   string
	History   []historyLine
	Old       string
	OldWhy    string
}

type historyLine struct{ On, Text string }

func (d recordDrawing) dates() recordDates {
	r, now := d.r, d.env.Now
	over := !schedule.OpenStatus(r.Status) || r.Status == store.StatusAccepted
	out := recordDates{Show: len(d.events) > 0 || r.Status == store.StatusInterviewing}
	if !d.app.workspace.Imported() {
		return recordDates{}
	}
	if !over && !d.frozen {
		add := d.dialog("add-event", wordAddDate, "Add a date for "+d.who, recordEventPath)
		add.Quiet = true
		out.Add = &add
	}
	type at struct {
		recordDate
		at string
	}
	var all []at
	for _, e := range d.events {
		all = append(all, at{d.eventRow(e, over), cmp.Or(e.At, e.Deadline)})
	}
	// A booked step with no event of its own is a date too.
	if step := d.first(func(i tracker.Dated) bool { return i.Event == nil && i.Kind != tracker.DatedReply }); step != nil && !over {
		out.Show = true
		gone := step.Passed(now)
		row := recordDate{ID: nextEvent, Day: tracker.ShortDate(step.Day, now), Clock: step.Time, Title: cmp.Or(step.Title, stepName(r.Status)),
			About: upperFirst(datedWord(*step)), Late: gone}
		if !d.frozen {
			if gone {
				row.Actions = []todayAction{d.outcome(*step, "how-next")}
			} else {
				edit := d.dialog("edit-next", "Edit", "Edit "+row.Title, recordEventPath, paramEvent, nextEvent)
				edit.Quiet = true
				row.Actions = []todayAction{d.reschedule(*step, "move-next"), edit}
			}
		}
		all = append(all, at{row, r.NextStep.At})
	}
	slices.SortStableFunc(all, func(a, b at) int { return strings.Compare(b.at, a.at) })
	for _, x := range all {
		out.Rows = append(out.Rows, x.recordDate)
	}
	return out
}

func (d recordDrawing) eventRow(e store.ApplicationEvent, over bool) recordDate {
	now, ref := d.env.Now, strconv.FormatInt(e.ID, 10)
	row := recordDate{ID: ref, Title: e.Title, Notes: e.Notes, Outcome: strings.TrimSpace(e.Outcome)}
	when := store.NextStep{At: cmp.Or(e.At, e.Deadline)}
	if on, ok := store.LocalDay(when.At, now.Location()); ok {
		row.Day, row.Clock = tracker.ShortDate(on, now), when.Time()
	}
	kind := map[string]string{eventInterview: labelInterview, eventAssessment: labelAssessment}[e.Kind]
	about := []string{cmp.Or(kind, "Other date"), e.Place}
	if who := strings.Join(strings.FieldsFunc(e.Contacts, func(r rune) bool { return r == '\n' || r == '\r' }), ", "); who != "" {
		about = append(about, "with "+who)
	}
	if on, ok := store.LocalDay(e.Deadline, now.Location()); ok && e.At != "" {
		about = append(about, "work due "+withDay(on, now))
	}
	row.About = join(about)
	done := row.Outcome != ""
	if e.NextStep != "" && done {
		row.Outcome += "\nNext: " + e.NextStep
	}
	if over && !done {
		if on, ok := d.statusDay(); ok && e.CanPrepare(now) {
			word := "Closed "
			if d.r.Status == store.StatusAccepted {
				word = "Accepted "
			}
			row.Off = "Not happening. " + word + tracker.ShortDate(on, now) + "."
			return row
		}
	}
	row.Late = d.gone(e.ID)
	if d.frozen {
		return row
	}
	item := tracker.Dated{App: d.r, Event: &e, Title: e.Title}
	edit := d.dialog("edit-"+ref, "Edit", "Edit "+e.Title, recordEventPath, paramEvent, ref)
	edit.Quiet = true
	switch {
	case done:
		if len(d.preparations(e.ID)) > 0 {
			row.Actions = append(row.Actions, todayAction{ID: "brief-" + ref, Label: wordBriefing, Name: "Briefing for " + e.Title, Href: d.briefHref(ref), Quiet: true})
		}
		row.Actions = append(row.Actions, edit)
	case row.Late:
		how := d.outcome(item, "how-"+ref)
		row.Actions = []todayAction{how, edit}
	default:
		row.Actions = []todayAction{d.reschedule(item, "move-"+ref), edit}
	}
	return row
}

func (d recordDrawing) notes() recordNotes {
	text, problem := d.app.readingText(d.r.Folder, fileNotes)
	n := recordNotes{Problem: problem, Form: noteForm{Action: d.app.dialogHref(notePath, d.id)}}
	if strings.TrimSpace(string(text)) != "" {
		n.Body, n.Edit = prose(untitled(text)), d.app.dialogHref(notesPath, d.id)
	}
	if notes, err := d.app.workspace.ReadNotes(d.r.Folder); err == nil {
		n.Form.Was = notes.Revision()
	}
	return n
}

func (d recordDrawing) why() recordFit {
	r := d.r
	f := recordFit{Level: string(r.FitLevel()), Evidence: r.Assessment.FitEvidence, Gaps: r.Assessment.Gaps,
		Carries: r.Assessment.TransferableSkills, Unclear: r.Assessment.Uncertainty}
	if f.Gaps == "" && r.GapsHasText {
		f.GapDoc = d.app.section(d.r.Folder, fileGaps)
	}
	if r.HasFit {
		doc := d.app.section(d.r.Folder, fileFit)
		if r.Assessment.Fit == "" {
			f.Doc = doc
		} else {
			f.Earlier, f.EarlierDoc = r.Fit, doc
		}
	}
	if want := r.Assessment.PredictedInterest; want != "" && r.OwnerInterest == "" && !d.frozen {
		f.Suggested, f.Reason = string(want), r.Assessment.InterestReasoning
		f.Suggest = &todayAction{ID: "use-interest", Label: "Use " + string(want), Name: "Set your Interest to " + string(want),
			Post: d.app.dialogHref(interestPath, d.id), Fields: []hiddenField{{Name: fieldInterest, Value: string(want)}, {Name: fieldWas}}}
	}
	return f
}

func (d recordDrawing) ad(open bool) recordAd {
	r, now := d.r, d.env.Now
	v := recordAd{URL: webAddress(r.URL), Has: r.JDHasText, Open: open, Doc: d.app.section(d.r.Folder, fileJD)}
	if !r.JDHasText && v.Doc.Empty == "" {
		v.Paste = d.app.dialogHref(adPath, d.id)
	}
	if r.JDHasText && r.JDCompleteness != "" && r.JDCompleteness != adFull {
		v.Partial = "Only part of this ad was saved."
	}
	fact := func(label, value string) {
		if value != "" {
			v.Facts = append(v.Facts, adRow{Label: label, Value: value})
		}
	}
	if v.URL == "" {
		fact("Listing address", r.URL)
	}
	if _, warn := tracker.PayText(r.AdFacts, d.ws.payFX); warn != "" {
		v.Facts = append(v.Facts, adRow{Label: labelSalary, Warn: warn})
	}
	fact("Visa sponsorship", adWord(r.Sponsorship))
	if r.Applicants != nil {
		fact("Applicants", strconv.Itoa(*r.Applicants))
	}
	fact("The ad said", r.PostedLabel)
	checked := ""
	if r.ListingChecked != "" {
		checked = "checked " + day(r.ListingChecked, now)
	}
	if r.Listing != "" {
		fact("Listing", adWord(r.Listing)+", "+cmp.Or(checked, "not checked"))
	}
	if r.SearchQuery != "" {
		fact("Your search", strconv.Quote(r.SearchQuery))
	}
	if u := webAddress(r.AggregatorURL); u != "" {
		v.Facts = append(v.Facts, adRow{Label: "Also listed at", Href: u, Value: siteOf(u)})
	}
	return v
}

// filePageNames are the Markdown files of an Application in words.
var filePageNames = map[string]string{
	fileJD: "The ad", fileFit: "How you fit", fileGaps: wordGaps, fileNotes: "Your notes",
	fileResume: "Resume, working copy", fileLetter: "Cover letter, working copy",
	fileFollowUp: "Follow-up, draft", filePrep: "Interview preparation", fileAnswers: "Answers",
}

func (d recordDrawing) side() recordSide {
	a, r := d.app, d.r
	sent := a.sentCopy(r)
	s := recordSide{WasSent: store.SentStatus(r.Status) || sent != nil && !r.Unsent(), Files: a.files(r, d.id), People: peopleOf(r),
		History: d.history()}
	if a.usesAI() {
		s.Prompts, s.Handoff = promptsForApplication(d.id), a.dialogHref(handoffPath, d.id)
	}
	if s.WasSent {
		s.Sent, s.SentNote = a.submitted(d.id, sent, d.env), "Kept as sent, read-only."
		if on, ok := d.sentDay(); ok {
			s.SentNote = "Sent " + tracker.ShortDate(on, d.env.Now) + ". This copy is read-only."
		}
	}
	for i := range s.Files.Pages {
		p := &s.Files.Pages[i]
		p.Name = cmp.Or(filePageNames[p.Name], p.Name)
	}
	s.Count = len(s.Files.Pages)
	s.Need = map[string]string{
		store.LetterRequired: "The ad requires a cover letter.", store.LetterRequested: "The ad asks for a cover letter.",
		store.LetterOmitted: "Resume only.", store.LetterUnclear: "The ad does not say if it wants a cover letter.",
	}[r.LetterRequirement()]
	if !d.frozen {
		s.AddPerson = a.dialogHref(personPath, d.id)
		for i := range s.People {
			s.People[i].Edit = a.dialogHref(personPath, d.id, paramRow, strconv.Itoa(i))
		}
	}
	if lines, err := a.workspace.OldDetails(r.Folder); err != nil {
		s.OldWhy = "meta.yml can’t be read. A link is not followed."
	} else {
		s.Old = store.DocumentText(strings.Join(lines, "\n"))
	}
	return s
}

// history is everything recorded, newest first, mistakes included.
func (d recordDrawing) history() []historyLine {
	now := d.env.Now
	type at struct {
		day  time.Time
		text string
	}
	var all []at
	add := func(when, text string) {
		if on, ok := store.LocalDay(when, now.Location()); ok {
			all = append(all, at{on, text})
		}
	}
	for i, e := range d.r.StatusLog {
		text := e.Status
		switch {
		case e.Corrects != "":
			text = "Put back to " + e.Status + ". " + e.Corrects + " was recorded by mistake"
		case i == 0:
			text = "Saved as " + article(e.Status)
		case i == len(d.r.StatusLog)-1 && store.ClosedStatus(e.Status) && d.r.CloseReason != "":
			text += ". " + closeReason(d.r)
		}
		if e.Approx {
			text = "About then: " + lowerFirst(text)
		}
		add(e.At, text)
	}
	if d.r.FollowedUp != "" {
		add(d.r.FollowedUp, "Followed up")
	}
	for _, e := range d.events {
		if strings.TrimSpace(e.Outcome) != "" {
			add(cmp.Or(e.At, e.Deadline), e.Title)
		}
	}
	for _, e := range d.removed {
		add(cmp.Or(e.At, e.Deadline), e.Title+". Added by mistake")
	}
	slices.Reverse(all)
	slices.SortStableFunc(all, func(a, b at) int { return b.day.Compare(a.day) })
	out := make([]historyLine, 0, len(all))
	for _, x := range all {
		out = append(out, historyLine{On: tracker.ShortDate(x.day, now), Text: x.text})
	}
	return out
}

// siteOf is the host of a web address.
func siteOf(address string) string {
	u, err := url.Parse(address)
	if err != nil {
		return address
	}
	return u.Host
}
