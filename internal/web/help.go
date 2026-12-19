package web

import (
	"html/template"
	"net/http"
)

// The Help page (DESIGN.md, "Secondary workspaces"; design/COVERAGE.md, "Help and
// commands"): the Settings frame's own page, reached from its directory. It draws where
// things are, rolecall's own words and the marks the Desktop app draws. It neither reads
// the Workspace nor writes anything.

// helpPath is the Help page's address, under Settings; helpGroup is its name in the
// Settings directory.
const (
	helpPath  = "/settings/help"
	helpGroup = "Help"
)

// helpPage is what the Help frame draws.
type helpPage struct {
	// Groups is the Settings directory, Help marked current.
	Groups []settingsGroup
	// Where is where the app's controls are, in the design's own words
	// (design/approved/workspace.js, "Workspace help").
	Where []string
	// Words are rolecall's own words; Glyphs the marks the Desktop app draws. Both come
	// from the tables below, never from the template.
	Words  []helpTerm
	Glyphs []helpGlyph
}

// wordTrack is the word Track, shared with the screens' Track selects.
const wordTrack = "Track"

// helpTerm is one of rolecall's own words and what it means, in one line.
type helpTerm struct{ Word, Meaning string }

// helpGlyph is one mark the Desktop app draws and what it means.
type helpGlyph struct{ Mark, Meaning string }

// helpWhere is the design's "Workspace help" copy: where the app's controls are. Every
// line is one thing the Owner can do.
var helpWhere = []string{
	"Filter searches the current list. Search all includes people.",
	"Use Select to move visible records together.",
	"Open a date for the day's schedule.",
	"Only the latest change can be undone.",
}

// helpWords are rolecall's own words, as GLOSSARY.md defines them and the app uses them:
// the vocabulary a newcomer reads the screens by. It is the TUI's Words block
// (internal/ui/help.go, coreWords) plus the two words that name the thing itself.
var helpWords = []helpTerm{
	{"Application", "a role saved with its own job folder, whatever its Status"},
	{"Status", "where an Application is: Lead, Shortlisted, Draft, Applied, Interviewing, Offer, Accepted, Rejected, Withdrawn, Dismissed"},
	{"Lead", "worth a look, not committed to"},
	{"Draft", "committed to, not yet sent"},
	{wordTrack, "a kind of role, such as SWE"},
	{labelReady, "its Documents built to send"},
	{labelFiltered, "dismissed by a Search rule"},
	{"Harness", "the AI coding tool you use"},
}

// helpGlyphs are the marks the Desktop app draws, each with the one meaning the glyph
// table gives it (internal/ui/theme/glyphs.go). The Desktop app names the Statuses in
// words, and the agent and form marks belong to the terminal, so neither is listed here.
var helpGlyphs = []helpGlyph{
	{"✓", "ready"},
	{"○", "missing"},
	{"—", "not needed"},
	{"⚠", "needs attention"},
}

// helpRoutes registers the Help page. It has no writes, so it registers no POST.
func (a *app) helpRoutes(r router, t *template.Template) {
	r.get(helpPath, a.helpPageHandler(t))
}

// helpPageHandler serves GET /settings/help.
func (a *app) helpPageHandler(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		a.render(w, t, settingsScreen, &helpPage{
			Groups: a.directory(helpGroup),
			Where:  helpWhere,
			Words:  helpWords,
			Glyphs: helpGlyphs,
		})
	}
}
