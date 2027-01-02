package screens

import (
	"cmp"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// The words in a list of work, cell by cell.

const (
	notStated   = "Not stated"
	notRecorded = "Not recorded"
	noDate      = "No date"
)

// registerRow is one Application on a list of work. Done is set for a row finished on this
// visit, which then says that and nothing else.
type registerRow struct {
	ID, App, Href, Company, Title string
	Same                          string // the Status of another for the same role
	Hit                           []tracker.Piece
	Folded                        []registerCell
	Cells                         []registerCell

	Ticks bool     // the list has tick boxes
	Rest  []string // the classes of the columns after the role

	Done  string
	Undo  *undoAction
	Fresh bool

	// Only Leads have these. Toggle opens the summary under the row, or closes it.
	Toggle  string
	New     bool
	Age     string // what the age limit says of the ad
	Summary *leadSummary
	Span    int // the columns the summary lies across
}

// registerCell is one cell. Kind picks how the template draws it: plain text when "".
type registerCell struct {
	Kind, Class, Top, Sub       string
	Strong, Muted, Late, Stroke bool
	Stage                       string // colours a Status
	Mark                        string // ok, part or none, for a file
	Interest                    interestView
	App, Company                string
	Hush                        *hush
	Actions, Menu               []todayAction
}

// The kinds of cell.
const (
	cellWhen     = "when"
	cellRole     = "role"
	cellStatus   = "status"
	cellFile     = "file"
	cellInterest = "interest"
	cellHush     = "hush"
	cellDo       = "do"
	cellSerif    = "serif"
)

// hush is a silence drawn as the timeline draws time: solid until a follow-up falls due, dashed
// after it. Each is out of hushWidth.
type hush struct{ Solid, Due, End int }

const hushWidth = 1000

func (d *registerDrawing) row(e tracker.Entry, cols []string, soonest bool) registerRow {
	a := d.app
	id := a.id(e.App.Folder)
	at := d.state
	at.app, at.page = id, 0
	row := registerRow{ID: "row-" + id, App: id, Href: a.address(d.spec.screen, at), Company: name(id, e.App), Title: e.App.Title,
		Ticks: d.reg.ticks, Rest: restOf(cols), Fresh: d.now.latest == id}
	if d.now.holds(id) {
		row.Done = d.now.done[id].said
		if row.Done == "" {
			row.Done = d.finished(e.App)
		}
		if undo := a.undoLog.current(); undo != nil && undo.seq == d.now.done[id].seq {
			row.Undo = undo
		}
		return row
	}
	if twin, ok := d.same[e.App.Folder]; ok {
		row.Same = twin.Status
	}
	row.Hit = d.hit(e)
	if d.reg.decide {
		d.decideRow(&row, e)
	}
	for i, col := range cols {
		c := d.cell(e, id, col, soonest)
		c.Class = colClass(col, i)
		row.Cells = append(row.Cells, c)
		if f := d.fold(e, col, c); f.Top != "" {
			f.Class = "f-" + col
			row.Folded = append(row.Folded, f)
		}
	}
	return row
}

// hit is where the search was found, when the company and title do not say.
func (d *registerDrawing) hit(e tracker.Entry) []tracker.Piece {
	if len(d.words) == 0 || tracker.Found(e.App.CompanyLabel()+" "+e.App.Title, d.words) {
		return nil
	}
	in := e.Passages(d.notesOf(e))
	for i := range in {
		in[i].Text = listMark.ReplaceAllString(in[i].Text, "")
	}
	_, text := tracker.Hit(in, d.words)
	return text
}

// dayCell is a date over how far off it is.
func (d *registerDrawing) dayCell(at time.Time) registerCell {
	c := registerCell{Kind: cellWhen}
	c.Top, c.Sub = d.dayWord(at), d.away(at)
	if c.Top == wordToday || c.Top == wordTomorrow {
		c.Sub = tracker.ShortDate(at, d.env.Now)
	}
	return c
}

func (d *registerDrawing) dayWord(at time.Time) string {
	switch word := relative(at.Format(time.DateOnly), d.env.Now); word {
	case wordToday, wordTomorrow:
		return word
	}
	if at.Year() != d.env.Now.Year() {
		return tracker.ShortDate(at, d.env.Now)
	}
	return withDay(at, d.env.Now)
}

func (d *registerDrawing) away(at time.Time) string {
	return lowerFirst(relative(at.Format(time.DateOnly), d.env.Now))
}

func muted(text string) registerCell { return registerCell{Top: text, Muted: true} }

// orMuted is text, or quieter words for none.
func orMuted(text, without string) registerCell {
	if text == "" {
		return muted(without)
	}
	return registerCell{Top: text}
}

func (d *registerDrawing) cell(e tracker.Entry, id, col string, soonest bool) registerCell {
	r, now := e.App, d.env.Now
	loc := now.Location()
	short := func(at time.Time, ok bool) registerCell {
		if !ok {
			return registerCell{}
		}
		return registerCell{Top: tracker.ShortDate(at, now)}
	}
	switch col {
	case tracker.ColRole:
		return registerCell{Kind: cellRole}
	case tracker.ColStatus:
		return registerCell{Kind: cellStatus, Top: r.Status, Stage: stageClass(r.Status)}
	case tracker.ColNext:
		return d.nextCell(e, soonest)
	case colWhat:
		if e.Next != nil {
			return registerCell{Top: e.Next.What}
		}
		if on, ok := e.StatusDay(loc); ok && (store.ClosedStatus(r.Status) || r.Status == store.StatusDismissed) {
			return muted("Ended " + tracker.ShortDate(on, now))
		}
		return muted("Nothing dated")
	case tracker.ColPay:
		if offer := offerPay(r); offer != "" {
			return registerCell{Top: offer, Sub: "offered", Strong: true}
		}
		return orMuted(tracker.BriefPay(r.AdFacts), notStated)
	case tracker.ColFit:
		return orMuted(string(r.FitLevel()), "Not assessed")
	case tracker.ColInterest:
		return registerCell{Kind: cellInterest, Interest: d.app.interest(r), App: id, Company: name(id, r)}
	case tracker.ColSilence:
		if e.Since.IsZero() {
			return registerCell{Kind: cellWhen, Top: "–"}
		}
		since := tracker.ShortDate(e.Since, now)
		if e.Since.After(now.AddDate(-1, 0, 0)) {
			since = e.Since.Format("2 Jan") // the days over it say which year
		}
		return registerCell{Kind: cellWhen, Top: plural(e.Silent(now), "day", "days"), Sub: "since " + since}
	case tracker.ColFollow:
		return registerCell{Kind: cellHush, Hush: d.hush(e), Top: d.followWords(e)}
	case tracker.ColPerson:
		return personCell(r)
	case tracker.ColCloses:
		return d.closesCell(e, soonest)
	case colResume:
		return fileCell(r, store.AttachedResume)
	case colCover:
		return fileCell(r, store.AttachedCoverLetter)
	case colRule:
		return registerCell{Top: orMuted(upperFirst(tracker.FilterReasonLabel(r.FilterReason)), notRecorded).Top, Sub: r.FilterNote}
	case colDo:
		c := registerCell{Kind: cellDo, Company: name(id, r), App: id}
		c.Actions, c.Menu = d.rowActions(e, id)
		return c
	case tracker.ColEnded:
		if on, ok := e.StatusDay(loc); ok {
			return d.dayCell(on)
		}
		return registerCell{Kind: cellWhen, Top: "–"}
	case tracker.ColGot:
		if far := e.Furthest(); far != store.StatusInterviewing {
			return registerCell{Top: far}
		}
		return registerCell{Top: labelInterview}
	case tracker.ColReason:
		return orMuted(tracker.CloseReasonLabel(r.CloseReason), notRecorded)
	case colExcerpt:
		if line := lastLine(d.notesOf(e)); line != "" {
			return registerCell{Kind: cellSerif, Top: line}
		}
		return muted("None")
	case tracker.ColTrack:
		return registerCell{Top: tracker.TrackLabel(r.Track)}
	case tracker.ColLocation:
		return orMuted(r.Location, "–")
	case tracker.ColArrangement:
		return orMuted(upperFirst(r.WorkArrangement), "–")
	case tracker.ColSource:
		return orMuted(sourceName(r.Source), "–")
	case tracker.ColAdded:
		return short(e.SavedDay(loc))
	case tracker.ColMoved:
		return short(e.StatusDay(loc))
	case tracker.ColApplied:
		on, approx, ok := e.SentDay(loc)
		if !ok {
			return muted("Not sent")
		}
		c := registerCell{Top: tracker.ShortDate(on, now), Sub: d.away(on)}
		if approx {
			c.Top = "About " + c.Top
		}
		return c
	}
	return registerCell{}
}

func (d *registerDrawing) nextCell(e tracker.Entry, soonest bool) registerCell {
	n := e.Next
	if n == nil {
		return registerCell{Kind: cellWhen}
	}
	c := d.dayCell(n.Day)
	// An interview gone quiet is late; a follow-up on what was only sent is a nudge.
	c.Late, c.Stroke = n.Late || n.Due && e.App.Status == store.StatusInterviewing, soonest
	if n.Time != "" && !n.Late {
		c.Sub = n.Time
	}
	if n.Late || n.Due {
		c.Sub = d.away(n.Day)
	}
	return c
}

func (d *registerDrawing) closesCell(e tracker.Entry, soonest bool) registerCell {
	on, ok := store.LocalDay(e.App.Closes, d.env.Now.Location())
	if !ok {
		c := muted(noDate)
		if e.App.ClosesUnclear {
			c.Top = "Unclear"
		}
		return c
	}
	c := d.dayCell(on)
	c.Late, c.Stroke = e.ClosedAd(d.env.Now), soonest
	return c
}

func personCell(r store.Application) registerCell {
	if len(r.Contacts) == 0 {
		return registerCell{}
	}
	c := registerCell{Top: cmp.Or(r.Contacts[0].Name, r.Contacts[0].Reach())}
	if more := len(r.Contacts) - 1; more > 0 {
		c.Sub = "and " + strconv.Itoa(more) + " more"
	}
	return c
}

// fileCell says how far one of the two files has come.
func fileCell(r store.Application, document string) registerCell {
	attached, built, stale, written := r.AttachedResume != nil, r.ResumeBuilt, r.ResumeOutOfDate, r.ResumeHasText
	if document == store.AttachedCoverLetter {
		attached, built, stale, written = r.AttachedCoverLetter != nil, r.CoverLetterBuilt, r.CoverLetterOutOfDate, r.CoverLetterHasText
		if r.ResumeOnly && !attached && !built && !written {
			return muted("Not needed")
		}
	}
	c := registerCell{Kind: cellFile}
	switch {
	case attached:
		c.Top, c.Mark = "Your file", "ok"
	case built && !stale:
		c.Top, c.Mark = "PDF ready", "ok"
	case built:
		c.Top, c.Mark = "PDF out of date", "part"
	case written:
		c.Top, c.Mark = "Written, no PDF", "part"
	default:
		c.Top, c.Mark = wordUnwritten, toneNone
	}
	return c
}

func (d *registerDrawing) hush(e tracker.Entry) *hush {
	if e.Follow == nil || d.longest == 0 {
		return nil
	}
	at := func(days int) int { return min(days, d.longest) * hushWidth / d.longest }
	silent := e.Silent(d.env.Now)
	return &hush{Solid: at(min(silent, d.env.FollowUpDays)), Due: at(d.env.FollowUpDays), End: at(silent)}
}

func (d *registerDrawing) followWords(e tracker.Entry) string {
	switch {
	case e.Follow != nil && e.FollowDue(d.env.Now):
		return "Due since " + withDay(e.Follow.Due, d.env.Now)
	case e.Follow != nil:
		return "From " + withDay(e.Follow.Due, d.env.Now)
	case e.Next != nil:
		return e.Next.What + ", " + withDay(e.Next.Day, d.env.Now)
	}
	return ""
}

// fold is a cell in a few words, for under the role when the window has no room for its column.
func (d *registerDrawing) fold(e tracker.Entry, col string, c registerCell) registerCell {
	r := e.App
	switch col {
	case tracker.ColStatus:
		return c
	case colRule:
		return registerCell{Top: cmp.Or(c.Sub, c.Top)}
	case colWhat, tracker.ColFollow, tracker.ColPerson, tracker.ColReason:
		if c.Muted {
			return registerCell{}
		}
		return registerCell{Top: c.Top}
	case colResume:
		return registerCell{Top: "Resume: " + lowerWords(c.Top)}
	case colCover:
		return registerCell{Top: "Letter: " + lowerWords(c.Top)}
	case tracker.ColFit:
		if level := r.FitLevel(); level != "" {
			return registerCell{Top: string(level) + " fit"}
		}
	case tracker.ColInterest:
		if level := r.EffectiveInterest(); level != "" {
			return registerCell{Top: string(level) + " interest"}
		}
	case tracker.ColPay:
		if !c.Muted {
			return registerCell{Top: strings.TrimSpace(c.Top + " " + c.Sub)}
		}
	}
	return registerCell{}
}

// lowerWords is text after a colon; PDF keeps its capitals.
func lowerWords(s string) string {
	if strings.HasPrefix(s, "PDF") {
		return s
	}
	return lowerFirst(s)
}

var listMark = regexp.MustCompile(`^[-*#>\s]+`)

// lastLine is the last thing written in the notes.
func lastLine(notes string) string {
	lines := strings.Split(notes, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		if line := strings.TrimSpace(listMark.ReplaceAllString(lines[i], "")); line != "" {
			return line
		}
	}
	return ""
}

// rowActions is the one thing to do about a row, and the rest under More.
func (d *registerDrawing) rowActions(e tracker.Entry, id string) (actions, menu []todayAction) {
	r, company := e.App, name(id, e.App)
	if d.reg.decide {
		return d.decideActions(e, id), nil
	}
	if d.reg.place == tracker.PlaceWaiting {
		if e.Follow == nil {
			return nil, nil
		}
		row := d.followUp(*e.Follow)
		return row.Actions, row.Menu
	}
	dialog := func(key, label, path string, more ...string) todayAction {
		return todayAction{ID: key + "-" + id, Label: label, Name: label + " " + company, Get: d.app.dialogHref(path, id, more...)}
	}
	applied := dialog("applied", wordApplied, movePath, fieldTo, store.StatusApplied, fieldOpened, modeOnly)
	applied.Name = "Record that you applied to " + company
	ready := r.Documents == store.DocsReady
	switch {
	case e.ClosedAd(d.env.Now):
		dismiss := d.dismiss(r, "row-"+id)
		dismiss.Name, dismiss.Quiet = "Dismiss "+company+", which has closed", false
		actions = []todayAction{dismiss}
	case ready:
		actions = []todayAction{applied}
	default:
		file := "resume"
		if tracker.CoverageOf(r).Documents[0].Covered() {
			file = "cover letter"
		}
		if !d.usesAI {
			actions = []todayAction{{ID: "open-files-" + id, Label: "Attach " + strings.TrimPrefix(file, "cover "), Name: "Open " + company + " to attach the " + file, Quiet: true,
				Href: d.app.home(r).Href + "#documents"}}
			break
		}
		actions = []todayAction{{ID: "prompt-" + id, Label: "Copy " + strings.TrimPrefix(file, "cover ") + " prompt", Name: "Copy the prompt that drafts the " + file + " for " + company, Quiet: true,
			Copied: "Prompt copied. Paste it into your AI client.",
			Copy:   "Use the Rolecall skill to draft the " + file + " for Application " + quotedID(id) + "."}}
	}
	if ad := webAddress(r.URL); ad != "" {
		menu = append(menu, todayAction{ID: "ad-" + id, Label: wordOpenAd, Name: "Open the ad from " + company, Open: ad})
	}
	if !ready || e.ClosedAd(d.env.Now) {
		more := applied
		more.Label += "…"
		menu = append(menu, more)
	}
	if ready && d.app.hasHost() && len(r.PDFs) > 0 {
		files := dialog("files", "Download the files", downloadAllPath)
		files.Write = true
		menu = append(menu, files)
	}
	if !e.ClosedAd(d.env.Now) {
		dismiss := d.dismiss(r, "row-"+id)
		dismiss.Quiet = false
		menu = append(menu, dismiss)
	}
	return actions, append(menu, dialog("move", "Change Status…", movePath))
}
