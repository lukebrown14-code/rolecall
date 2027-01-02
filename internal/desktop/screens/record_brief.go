package screens

import (
	"cmp"
	"errors"
	"html/template"
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// The briefing: one page to read before an interview, and to print. It is part of the record's
// address (brief=), and a past one can still be read. What to rehearse belongs to the event, and
// every save keeps the version before.

const (
	practicePath = "/record/practice"
	askPath      = "/record/ask"

	fieldQuestion = "question"
	fieldExample  = "example"
	fieldEvidence = "evidence"
	fieldGap      = "gap"
	fieldPrivate  = "rationale"
	paramItem     = "n"

	// timeline of a day in full, as the top of a printed briefing says it.
	longDay = "Monday 2 January 2006"
)

// briefing is what the briefing draws.
type briefing struct {
	Back             link
	Time, Day, Paper string
	Now, Past        bool
	What, Place      string
	Add, Move        *todayAction
	People           []personView
	AddPerson        string
	Notes            recordNotes
	Claims           string
	ClaimsDoc        document
	Practice         []briefQuestion
	AddQuestion      string
	Prompt           *copyPrompt
	Earlier          []historyLine
	Asks             []string
	Ask              askForm
	Last             []historyLine
	Sent             *submittedView
}

type briefQuestion struct {
	store.InterviewPractice
	ID, Edit string
}

// askForm adds a question to ask the employer.
type askForm struct {
	Action, Value, Error string
	Hidden               []hiddenField
	OOB                  bool
}

func (d recordDrawing) preparations(event int64) []store.InterviewPreparationVersion {
	versions, err := d.app.workspace.InterviewPreparations(d.id, event)
	if err != nil {
		return nil
	}
	return versions
}

// preparation is the latest for an event, or nil.
func (d recordDrawing) preparation(e *store.ApplicationEvent) *store.InterviewPreparationVersion {
	if e == nil {
		return nil
	}
	versions := d.preparations(e.ID)
	if len(versions) == 0 {
		return nil
	}
	return &versions[0]
}

// briefing is the page for the date ref names, or nil when there is no such date.
func (d recordDrawing) briefing(ref string) *briefing {
	now, record := d.env.Now, d.state
	record.brief = ""
	b := &briefing{Back: link{Label: d.who, Href: d.app.address(d.spec.screen, record)}, Notes: d.notes(), People: peopleOf(d.r), Claims: d.r.Assessment.Gaps}
	if b.Claims == "" && d.r.GapsHasText {
		b.ClaimsDoc = d.app.section(d.r.Folder, fileGaps)
	}
	var on tracker.Dated
	if ref == nextEvent {
		next := d.next()
		if next == nil || next.Kind != tracker.DatedInterview && next.Kind != tracker.DatedAssessment {
			return nil
		}
		on = *next
	} else {
		i := slices.IndexFunc(d.events, func(e store.ApplicationEvent) bool { return strconv.FormatInt(e.ID, 10) == ref })
		if i < 0 {
			return nil
		}
		e := &d.events[i]
		when := store.NextStep{At: cmp.Or(e.At, e.Deadline)}
		day, ok := store.LocalDay(when.At, now.Location())
		if !ok {
			return nil
		}
		on = tracker.Dated{App: d.r, Event: e, Kind: tracker.DatedInterview, Day: day, Time: when.Time(), Title: e.Title, Place: e.Place}
		if e.Kind == eventAssessment {
			on.Kind = tracker.DatedAssessment
		}
		b.Past = strings.TrimSpace(e.Outcome) != "" || on.Passed(now)
	}
	ref = eventRef(on)
	b.What, b.Place = cmp.Or(on.Title, stepName(d.r.Status)), on.Place
	b.Time, b.Day, b.Paper = cmp.Or(on.Time, tracker.ShortDate(on.Day, now)), on.Day.Format("Monday 2 January"), on.Day.Format(longDay)
	if on.Day.Equal(d.today()) && !b.Past {
		b.Now, b.Day = true, wordToday
		if on.Time != "" {
			b.Day += ", " + untilWords(on, now)
		}
	}
	write := !b.Past && !d.frozen
	if write {
		move := d.reschedule(on, "move-brief")
		move.Quiet = true
		b.Move = &move
		b.AddPerson = d.app.dialogHref(personPath, d.id)
		b.AddQuestion = d.app.dialogHref(practicePath, d.id, paramEvent, ref)
		b.Ask = askForm{Action: d.app.dialogHref(askPath, d.id, paramEvent, ref), Hidden: []hiddenField{{Name: fieldWas, Value: "0"}}}
	}
	d.rehearse(b, on.Event, ref, write)
	for _, e := range slices.Backward(d.events) {
		if out := strings.TrimSpace(e.Outcome); out != "" && (on.Event == nil || e.ID != on.Event.ID) {
			b.Last = append(b.Last, historyLine{On: upperFirst(d.app.dayWords(cmp.Or(e.At, e.Deadline))) + ", " + lowerFirst(e.Title), Text: out})
		}
	}
	if sent := d.app.sentCopy(d.r); sent != nil {
		b.Sent = d.app.submitted(d.id, sent, d.env)
	}
	return b
}

// rehearse fills in what they may ask and what to ask them.
func (d recordDrawing) rehearse(b *briefing, e *store.ApplicationEvent, ref string, write bool) {
	if prompts := promptsForApplication(d.id); write && d.app.usesAI() {
		i := slices.IndexFunc(prompts, func(p copyPrompt) bool { return p.Label == promptInterview })
		b.Prompt = &prompts[max(i, 0)]
	}
	if e == nil {
		return
	}
	versions := d.preparations(e.ID)
	if len(versions) == 0 {
		return
	}
	latest := versions[0]
	b.Asks = latest.QuestionsForEmployer
	if write {
		b.Ask.Hidden = []hiddenField{{Name: fieldWas, Value: strconv.FormatInt(latest.ID, 10)}}
	}
	for i, p := range latest.Practice {
		q := briefQuestion{InterviewPractice: p, ID: strconv.Itoa(i)}
		if write {
			q.Edit = d.app.dialogHref(practicePath, d.id, paramEvent, ref, paramItem, q.ID)
		}
		b.Practice = append(b.Practice, q)
	}
	for _, old := range versions[1:] {
		for _, p := range old.Practice {
			if slices.Contains(latest.Practice, p) {
				continue
			}
			text := p.Question
			for _, more := range []string{p.Example, p.Gap} {
				if more != "" {
					text += " " + more
				}
			}
			if !slices.ContainsFunc(b.Earlier, func(l historyLine) bool { return l.Text == text }) {
				on, _ := store.LocalDay(old.SavedAt, d.env.Now.Location())
				b.Earlier = append(b.Earlier, historyLine{On: tracker.ShortDate(on, d.env.Now), Text: text})
			}
		}
	}
}

// latestPreparation is what an event has to rehearse now, and its version, 0 for none.
func (a *app) latestPreparation(now store.Application, e recordEvent) (store.InterviewPreparation, int64, error) {
	if e.ID == 0 {
		return store.InterviewPreparation{}, 0, nil
	}
	versions, err := a.workspace.InterviewPreparations(a.id(now.Folder), e.ID)
	if err != nil || len(versions) == 0 {
		return store.InterviewPreparation{}, 0, err
	}
	return versions[0].InterviewPreparation, versions[0].ID, nil
}

var errPreparationMoved = errors.New("the briefing changed since you opened this. Check it, then save again")

// savePreparation writes the briefing as change leaves it. A date with no event yet gets one
// first, since that is what a briefing belongs to.
func (a *app) savePreparation(r *http.Request, now store.Application, e recordEvent, change func(*store.InterviewPreparation)) (undoFunc, error) {
	id := a.id(now.Folder)
	before, version, err := a.latestPreparation(now, e)
	if err != nil {
		return nil, err
	}
	if r.PostForm.Get(fieldWas) != strconv.FormatInt(version, 10) {
		return nil, errPreparationMoved
	}
	event := e.ApplicationEvent
	if event.ID == 0 {
		if event, err = a.workspace.SaveApplicationEvent(id, 0, 0, e.EventDetails); err != nil && !store.Made(err) {
			return nil, err
		}
	}
	next := store.InterviewPreparation{Practice: slices.Clone(before.Practice), QuestionsForEmployer: slices.Clone(before.QuestionsForEmployer)}
	change(&next)
	saved, err := a.workspace.EditInterviewPreparation(id, event.ID, event.Revision, next)
	return func() (string, error) {
		versions, err := a.workspace.InterviewPreparations(id, event.ID)
		if err != nil {
			return "", err
		}
		if len(versions) == 0 || versions[0].ID != saved.ID {
			return "", lostUndo("Not undone. The briefing was changed again since.")
		}
		_, err = a.workspace.EditInterviewPreparation(id, event.ID, event.Revision, before)
		a.changedNow(id)
		return "", err
	}, err
}

func (a *app) practiceForm(r *http.Request, now store.Application, e recordEvent) (f recordForm, at int, ok bool) {
	id, at := a.id(now.Folder), -1
	prep, version, err := a.latestPreparation(now, e)
	if err != nil {
		return f, 0, false
	}
	var p store.InterviewPractice
	f = recordForm{Title: "Add a question to rehearse", Wide: true, Action: a.dialogHref(practicePath, id, paramEvent, e.Ref), Actions: dialogActions{Commit: wordSave}}
	if item := r.Form.Get(paramItem); item != "" {
		if at, err = strconv.Atoi(item); err != nil || at < 0 || at >= len(prep.Practice) {
			return f, 0, false
		}
		p = prep.Practice[at]
		f.Title, f.Remove, f.Action = "Edit this question", "Remove", a.dialogHref(practicePath, id, paramEvent, e.Ref, paramItem, item)
	}
	f.Hidden = []hiddenField{{Name: fieldWas, Value: strconv.FormatInt(version, 10)}}
	f.Fields = []recordField{
		focused(boxField("practice-question", fieldQuestion, "What they may ask", p.Question)),
		optional(boxField("practice-example", fieldExample, "The example you would give", p.Example)),
		optional(textField("practice-evidence", fieldEvidence, "Where your Profile shows it", p.Evidence)),
		optional(boxField("practice-gap", fieldGap, "Or the gap, if you have no example", p.Gap)),
		hinted(optional(boxField("practice-private", fieldPrivate, "A private reminder", p.Rationale)), "Never printed."),
	}
	return f, at, true
}

func (a *app) practiceDialog(w http.ResponseWriter, r *http.Request, t *template.Template, now store.Application) {
	e, ok := a.eventTarget(w, r, now)
	if !ok {
		return
	}
	f, _, ok := a.practiceForm(r, now, e)
	if !ok || e.Ref == "" {
		http.Error(w, gone, http.StatusNotFound)
		return
	}
	draw(w, t, recordFormName, f)
}

func (a *app) savePractice(w http.ResponseWriter, r *http.Request, t *template.Template, now store.Application) {
	e, ok := a.eventTarget(w, r, now)
	if !ok {
		return
	}
	f, at, ok := a.practiceForm(r, now, e)
	if !ok || e.Ref == "" {
		http.Error(w, gone, http.StatusNotFound)
		return
	}
	f.fill(r.PostForm)
	value := func(name string) string { return strings.TrimSpace(r.PostForm.Get(name)) }
	p := store.InterviewPractice{Question: value(fieldQuestion), Example: value(fieldExample), Evidence: value(fieldEvidence), Gap: value(fieldGap), Rationale: value(fieldPrivate)}
	remove := value(fieldRemove) != "" && at >= 0
	again := func(field, why string) { f.refuse(field, why); draw(w, t, recordFormName, f) }
	switch {
	case remove:
	case p.Question == "":
		again(fieldQuestion, "Write the question.")
		return
	case p.Example != "" && p.Gap != "":
		again(fieldGap, "Keep either the example or the gap.")
		return
	}
	label := "Question added"
	switch {
	case remove:
		label = "Question removed"
	case at >= 0:
		label = "Question edited"
	}
	a.recordSave(w, r, t, now, recordChange{message: label + ".", label: label}, refuseIn(w, t, f), func() (undoFunc, error) {
		return a.savePreparation(r, now, e, func(prep *store.InterviewPreparation) {
			switch {
			case remove:
				prep.Practice = slices.Delete(prep.Practice, at, at+1)
			case at >= 0:
				prep.Practice[at] = p
			default:
				prep.Practice = append(prep.Practice, p)
			}
		})
	})
}

// saveAsk adds a question for the employer, or takes one away (remove=, its place).
func (a *app) saveAsk(w http.ResponseWriter, r *http.Request, t *template.Template, now store.Application) {
	e, ok := a.eventTarget(w, r, now)
	if !ok {
		return
	}
	if e.Ref == "" {
		http.Error(w, gone, http.StatusNotFound)
		return
	}
	form := askForm{Action: a.dialogHref(askPath, a.id(now.Folder), paramEvent, e.Ref), Value: strings.TrimSpace(r.PostForm.Get(fieldQuestion)),
		Hidden: []hiddenField{{Name: fieldWas, Value: r.PostForm.Get(fieldWas)}}, OOB: true}
	refuse := func(why string) {
		form.Error = upperFirst(why)
		draw(w, t, "ask-form", form)
	}
	gone, err := strconv.Atoi(r.PostForm.Get(fieldRemove))
	remove := err == nil
	if !remove && form.Value == "" {
		refuse("Write the question.")
		return
	}
	label := "Question to ask added"
	if remove {
		label = "Question to ask removed"
	}
	a.recordSave(w, r, t, now, recordChange{message: label + ".", label: label}, refuse, func() (undoFunc, error) {
		return a.savePreparation(r, now, e, func(prep *store.InterviewPreparation) {
			asks := prep.QuestionsForEmployer
			switch {
			case !remove:
				prep.QuestionsForEmployer = append(asks, form.Value)
			case gone >= 0 && gone < len(asks):
				prep.QuestionsForEmployer = slices.Delete(asks, gone, gone+1)
			}
		})
	})
}
