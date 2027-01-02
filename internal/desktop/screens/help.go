package screens

import (
	"html/template"
	"net/http"
)

// The Help page (DESIGN.md, "Secondary workspaces"; design/COVERAGE.md, "Help and
// commands"). It draws where things are, rolecall's own words and the marks the
// Desktop app draws. It neither reads the Workspace nor writes anything.

// helpPage is what the Help frame draws.
type helpPage struct {
	// Where describes the app's controls.
	Where []helpTerm
	// Words are rolecall's own words; Glyphs the marks the Desktop app draws. Both come
	// from the tables below, never from the template.
	Words  []helpTerm
	Glyphs []helpGlyph
	Meters []helpMeter
}

// wordTrack is the word Track, shared with the screens' Track selects.
const wordTrack = "Track"

// helpTerm is one of rolecall's own words and what it means, in one line.
type helpTerm struct{ Word, Meaning string }

// helpGlyph is one mark the Desktop app draws and what it means.
type helpGlyph struct{ Mark, Meaning string }

type helpMeter struct {
	Meter   meter
	Meaning string
}

// helpWhere describes one thing the Owner can do in each line.
var helpWhere = []helpTerm{
	{"Search", "Filter searches this list. Search looks through every application."},
	{preparingScreen.Name, "What you have chosen and not sent: when it closes, and which files are missing."},
	{waitingScreen.Name, "What you have sent and how long it has been silent. Follow up from the row, or go through all that are due."},
	{talkingScreen.Name, "Who is talking to you, and what comes next."},
	{allScreen.Name, "Everything you have saved. Sort by any column, add more, or open Closed for what ended."},
	{"Several at once", "Tick rows, then choose below the list. Hold Shift to tick all the rows between two."},
	{"Schedule", "Open a date for that day’s schedule."},
	{"Narrow windows", "Use the list link above an open record to return to the list."},
	{"Settings", "Open Settings. Each page name shows what it is set to now. Buttons and switches save at once; typed text shows Save when you edit it."},
	{"AI guardrails", "Open Settings, then AI guardrails. Set what happens to each kind of change your AI client tries: Block refuses it, Ask each time has the client ask you first, and is where each one starts, and Allow lets it go ahead. Allowing more asks you to press Accept the risk first. Set all changes the six together, and shows Mixed when they differ."},
	{"Theme", "Open Settings, then Appearance, and choose System, Light or Dark."},
	{"Profile", "The facts your AI client writes from."},
	{"Undo", "After the confirmation fades, the menu on the left still offers Undo last change."},
}

// helpWords are rolecall's own words, as GLOSSARY.md defines them and the app uses them:
// the vocabulary a newcomer reads the screens by.
var helpWords = []helpTerm{
	{"Application", "a role saved with its own job folder, whatever its Status"},
	{wordStatus, "where an Application is: Lead, Shortlisted, Draft, Applied, Interviewing, Offer, Accepted, Rejected, Withdrawn, Dismissed"},
	{"Lead", "worth a look, not committed to"},
	{"Draft", "committed to, not yet sent"},
	{waitingScreen.Name, "sent, with no answer yet"},
	{"Closed", "Rejected or Withdrawn"},
	{wordTrack, "a kind of role, such as SWE"},
	{labelReady, "its Documents built to send"},
	{labelFiltered, "dismissed by a Search rule"},
	{"Harness", "the AI coding tool you use"},
	{"Guardrail", "your choice, for one kind of change, of what happens when your AI client tries it: Block, Ask each time or Allow"},
}

// helpGlyphs are the marks the Desktop app draws, each with its one meaning. The Desktop
// app names the Statuses in words, so only the document and warning marks are listed here.
var helpGlyphs = []helpGlyph{
	{"✓", "ready"},
	{"○", "missing"},
	{"—", "not needed"},
	{"⚠", "needs attention"},
}

// Show the same meter as the queue and record, with examples for two documents.
const exampleFiles = 2

var helpMeters = []helpMeter{
	{meter{Done: 0, Total: exampleFiles, Label: "0 of 2 files available"}, "No files ready"},
	{meter{Done: 1, Total: exampleFiles, Label: "1 of 2 files available"}, "Some files ready"},
	{meter{Done: exampleFiles, Total: exampleFiles, Label: "2 of 2 files available"}, "All files ready"},
}

// helpRoutes registers the Help page. It has no writes, so it registers no POST.
func (a *app) helpRoutes(r router, t *template.Template) {
	r.get(helpScreen.Path, a.helpPageHandler(t))
}

// helpPageHandler serves GET /help.
func (a *app) helpPageHandler(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		a.render(w, t, helpScreen, &helpPage{
			Where:  helpWhere,
			Words:  helpWords,
			Glyphs: helpGlyphs,
			Meters: helpMeters,
		})
	}
}
