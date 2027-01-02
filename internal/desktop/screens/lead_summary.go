package screens

import (
	"cmp"
	"regexp"
	"slices"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// Deciding on Leads where they stand: what a row offers, and the summary a click opens under it.
// One is open at a time, and its address says which.

// leadSummary is what the job is, how the Owner fits, and the facts to decide on.
type leadSummary struct {
	Company, Href string
	More          string   // what its page is opened for
	About         string   // how the ad begins
	Duties        []string // the first of its points
	AdNote        string   // why there is less than that
	Fit           string
	Evidence      string
	Gaps          []string
	Facts         []adRow
	Interest      registerCell
	Twin          *link
}

const (
	summaryDuties = 3
	summaryGaps   = 4
	summaryAbout  = 320
	summaryDuty   = 160

	columnsBefore = 3 // the tick box, the date and the role
)

// decideRow adds what only Leads have to a row.
func (d *registerDrawing) decideRow(row *registerRow, e tracker.Entry) {
	st := d.state
	st.open = row.App
	open := d.state.open == row.App
	if open {
		st.open = ""
	}
	row.Toggle = d.app.address(d.spec.screen, st)
	if d.reg.place == tracker.PlaceLeads {
		row.New, row.Age = d.isNew(e.App), tracker.AgeWarning(e.App, d.env.Rules, d.env.Now)
	}
	if open {
		row.Summary, row.Span = d.summary(e, row), len(row.Rest)+columnsBefore
	}
}

// decideActions stay in the row, open or closed, so they are always beside the name.
func (d *registerDrawing) decideActions(e tracker.Entry, id string) []todayAction {
	r, company, open := e.App, name(id, e.App), d.state.open == id
	if d.reg.place != tracker.PlaceLeads {
		targets, _ := tracker.MoveTargets(r)
		return []todayAction{d.move(r, targets[0], "Restore", "Restore "+company, "restore-"+id, open)}
	}
	dismiss := d.dismiss(r, "row-"+id)
	return []todayAction{d.move(r, store.StatusShortlisted, wordShortlist, wordShortlist+" "+company, "shortlist-"+id, open), dismiss}
}

func (d *registerDrawing) summary(e tracker.Entry, row *registerRow) *leadSummary {
	r := e.App
	s := &leadSummary{Company: row.Company, Href: row.Href, Fit: string(r.FitLevel()), Evidence: r.Assessment.FitEvidence, Gaps: points(r.Assessment.Gaps, summaryGaps)}
	ad, _ := d.app.readingText(r.Folder, fileJD)
	s.About, s.Duties = adOpening(string(untitled(ad)))
	s.More = "Read the whole ad"
	switch {
	case s.About == "" && len(s.Duties) == 0:
		s.AdNote, s.More = "No text from the ad is saved.", "Open its page"
	case r.JDCompleteness != "" && r.JDCompleteness != adFull:
		s.AdNote = "Only part of this ad was saved."
	}
	if s.Evidence == "" && r.HasFit {
		text, _ := d.app.readingText(r.Folder, fileFit)
		s.Evidence, _ = adOpening(string(untitled(text)))
	}
	if len(s.Gaps) == 0 && r.GapsHasText {
		text, _ := d.app.readingText(r.Folder, fileGaps)
		s.Gaps = points(string(untitled(text)), summaryGaps)
	}

	fact := func(label, value, without string) {
		s.Facts = append(s.Facts, adRow{Label: label, Value: cmp.Or(value, without)})
	}
	terms := strings.ReplaceAll(tracker.TermText(r.AdFacts), " · ", ", ")
	fact("Where", upperFirst(commaed(r.Location, r.WorkArrangement)), notStated)
	if terms != "" {
		fact("Terms", upperFirst(terms), "")
	}
	fact(wordPay, queuePay(r.AdFacts, d.ws), notStated)
	closes := "No date given"
	if on, ok := store.LocalDay(r.Closes, d.env.Now.Location()); ok {
		closes = withDay(on, d.env.Now) + ", " + d.away(on)
	} else if r.ClosesUnclear {
		closes = "Unclear in the ad"
	}
	fact("Closes", closes, "")
	found := sourceName(r.Source)
	if r.Posted != "" {
		found = commaed(found, "posted "+day(r.Posted, d.env.Now))
	}
	fact("Found", upperFirst(found), notRecorded)
	s.Interest = registerCell{Kind: cellInterest, Interest: d.app.interest(r), App: "open-" + row.App, Company: row.Company}
	if twin, ok := d.same[r.Folder]; ok {
		s.Twin = &link{Label: twin.CompanyLabel() + ", at " + twin.Status, Href: d.app.home(twin).Href}
	}
	return s
}

// commaed joins the parts that say something.
func commaed(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(p string) bool { return p == "" }), ", ")
}

var (
	listPoint  = regexp.MustCompile(`^\s*(?:[-*+•]|\d+[.)])\s+`)
	markup     = regexp.MustCompile(`\*\*|__|` + "`")
	linkMarkup = regexp.MustCompile(`\[([^\]]*)\]\([^)]*\)`)
)

// plainLine is a line of Markdown as a reader sees it.
func plainLine(s string) string {
	return strings.TrimSpace(markup.ReplaceAllString(linkMarkup.ReplaceAllString(listPoint.ReplaceAllString(s, ""), "$1"), ""))
}

// adOpening is how an ad begins: its first paragraph that is a sentence and not a line of facts, and
// the first few points of a list.
func adOpening(text string) (about string, duties []string) {
	const sentence = 60 // shorter lines are places, titles and terms, unless they end as a sentence
	says := func(said string) bool {
		return !strings.Contains(said, " · ") && len(said) >= sentence || len(strings.Fields(said)) > summaryDuties && strings.HasSuffix(said, ".")
	}
	for _, block := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n\n") {
		var prose []string
		for _, line := range strings.Split(block, "\n") {
			switch {
			case strings.TrimSpace(line) == "", strings.HasPrefix(strings.TrimSpace(line), "#"):
			case listPoint.MatchString(line):
				if len(duties) < summaryDuties {
					duties = append(duties, cutWords(plainLine(line), summaryDuty))
				}
			default:
				prose = append(prose, plainLine(line))
			}
		}
		if said := strings.Join(prose, " "); about == "" && says(said) {
			about = cutWords(said, summaryAbout)
		}
	}
	return about, duties
}

// points is each line of a text as a point of its own, at most limit of them.
func points(text string, limit int) []string {
	const wrapped = 60 // a line this long goes on in the next
	var out []string
	before := 0
	for _, line := range strings.Split(text, "\n") {
		on := before >= wrapped && !listPoint.MatchString(line)
		line = strings.TrimSpace(line)
		before = len(line)
		switch {
		case line == "":
		case strings.HasPrefix(line, "#"):
			before = 0
		case on && len(out) > 0:
			out[len(out)-1] += " " + plainLine(line)
		case len(out) == limit:
			return out
		default:
			out = append(out, plainLine(line))
		}
	}
	return out
}

// cutWords is text cut at a word to about so many letters.
func cutWords(text string, limit int) string {
	letters := []rune(text)
	if len(letters) <= limit {
		return text
	}
	cut := string(letters[:limit])
	if at := strings.LastIndex(cut, " "); at > 0 {
		cut = cut[:at]
	}
	return strings.TrimRight(cut, " ,.;:") + "…"
}
