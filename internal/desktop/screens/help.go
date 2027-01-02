package screens

import (
	"html/template"
	"net/http"
	"strconv"
)

// The Help page: where things are, Rolecall's own words, and what the keyboard does. It
// neither reads the Workspace nor writes anything.

// wordTrack is the word Track, shared with the screens' Track selects.
const wordTrack = "Track"

// helpTerm is one thing to look up and what it means, in a sentence or two.
type helpTerm struct{ Word, Meaning string }

// helpPart is one list on the page. The template holds none of its words.
type helpPart struct {
	Heading string
	Terms   []helpTerm
}

// helpParts are the page. Words follow GLOSSARY.md.
var helpParts = []helpPart{
	{"Where things are", []helpTerm{
		{todayScreen.Name, "What is booked, closing or late, with follow-ups beside it."},
		{leadsScreen.Name, "Saved ads you have not decided on. Click one for a quick summary. Dismissed and filtered ones are tabs there."},
		{preparingScreen.Name, "Shortlisted and Draft applications, when they close, and which files are missing."},
		{waitingScreen.Name, "Applications you sent, and how long each has been silent. Record a follow-up from the row, or go through all that are due."},
		{talkingScreen.Name, "The live ones, and what comes next. Compare puts them side by side."},
		{allScreen.Name, "Everything you have saved. Closed ones are a tab there."},
		{searchScreen.Name, "Names, people, your notes, interviews and ads, open or closed."},
		{"Several at once", "Tick rows, then choose from the bar that appears. A page shows " + strconv.Itoa(pageRows) + " rows, and your ticks stay as you turn pages."},
		{statsScreen.Name, "How many sent applications led to an interview, and what ads keep asking for."},
		{profileScreen.Name, "The facts your documents are written from."},
		{settingsScreen.Name, "Each page in the menu shows what it is set to. A choice saves at once. Typed text shows Save when you edit it."},
		{"Put a Status right", "Click the Status word on a record, then “Put it back”."},
		{"Undo", "At the foot of the side bar, and in the message after each change."},
	}},
	{"Words", []helpTerm{
		{"Application", "A role saved with its ad, notes and documents, whatever its Status."},
		{"Lead", "A saved ad you have not committed to."},
		{wordFit, "How well you match the role: High, Medium or Low."},
		{wordInterest, "How much you want it: High, Medium or Low. Separate from Fit."},
		{wordStatus, "Where an application is, from Lead to Accepted. You set it. Building its documents moves a Lead to Draft."},
		{"Draft", "You chose to apply, and have not sent it yet."},
		{labelReady, "Every file the ad needs is there to send."},
		{"Dismissed", "You decided against it. It is kept, and can be restored."},
		{labelFiltered, "One of your own search rules set the ad aside."},
		{"Closed", "You applied, and it ended: Rejected or Withdrawn."},
		{"Response", "A sent application that reached an interview or offer."},
		{wordTrack, "A group of similar roles you are pursuing."},
		{"AI client", "The AI app you connect to Rolecall. It can save Leads and draft documents. It never sends anything for you."},
		{"Guardrail", "What your AI client may change, set in Settings under What it may change. Block refuses it. Ask each time has the client ask you first, and is where each one starts. Allow lets it go ahead."},
	}},
	{"Using the keyboard", []helpTerm{
		{"Tab, Enter", "Move between controls, and use one."},
		{"Up, Down, Home, End", "Move through a list. On Leads, an open summary follows."},
		{"Shift and a tick box", "Tick every row between two."},
		{"Ctrl F", "Filter the list you are on, or search. On a Mac, Command F."},
		{"Ctrl Z", "Undo the last change, when you are not typing. On a Mac, Command Z."},
		{"Escape", "Close a menu or dialog. It asks before discarding what you typed."},
	}},
}

// helpRoutes registers the Help page. It has no writes, so it registers no POST.
func (a *app) helpRoutes(r router, t *template.Template) {
	r.get(helpScreen.Path, func(w http.ResponseWriter, _ *http.Request) { a.render(w, t, helpScreen, helpParts) })
}
