package screens

import (
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// Experience, Projects and Education: a box for each job, project or course, with menus that
// each save on their own. The reading and writing of the Markdown is in
// store/profile_entries.go; an entry it cannot take apart is edited as text in its box.

// entryWords are what a section calls its entries and their parts.
type entryWords struct {
	One, Name, Place, Now string
	// Details and Points are the menus' names, and NoPoints what an empty one says.
	Details, Points, NoPoints string
	// Required is what to ask for when the name is missing.
	Required string
	// Add is the placeholder of the field that adds a point.
	Add string
	// Titled entries have a job title, and Described ones a text in place of dates and points.
	Titled, Described bool
}

var profileEntryWords = map[string]entryWords{
	profileHeadingExperience: {One: "job", Name: "Employer", Place: "Place", Now: "I work here now", Details: "Job details", Points: "What you did", NoPoints: "Nothing yet", Add: "Add an achievement: what changed, with the number", Required: "enter the employer", Titled: true},
	profileHeadingEducation:  {One: "course", Name: "Course", Place: "School", Now: "I study here now", Details: "Course details", Points: "Extra details", NoPoints: "Honours, awards or subjects", Add: "Add honours, an award or a subject", Required: "enter the course"},
	profileHeadingProjects:   {One: "project", Name: "Project", Details: "Project details", Required: "enter the project’s name", Described: true},
}

// What a request to /profile/entry does: write one menu, or add, move or remove an entry.
const (
	entryDetails  = "details"
	entryTitles   = "titles"
	entryPoints   = "points"
	entryAddPoint = "point" // one more point, from the field under them
	entrySource   = "source"
	entryAdd      = "add"
	entryUp       = "up"
	entryRemove   = "remove"
)

// profileEntriesView is a section's boxes.
type profileEntriesView struct {
	Words entryWords
	// Count is blank when the section has no entries.
	Count string
	// Lead is what the section says before its first entry, and Hint how to start an empty one.
	Lead template.HTML
	Hint string
	New  entryPart
	List []entryBox
}

// entryBox is one entry: what it says, and its menus.
type entryBox struct {
	// ID names the disclosure its menus are in.
	ID          string
	Name, About string
	Text        template.HTML
	Parts       []entryPart
	// Points is what was done, as read, and Add the field that adds to it. Add is nil for an
	// entry that has no points.
	Points []template.HTML
	Add    *entryPart
	// Move is nil on the first entry.
	Move, Remove *post
}

// entryPart is one menu. Part is what it writes, Summary what it holds while closed.
type entryPart struct {
	post
	Part, Title, Summary, Was string
	Open                      bool
	Words                     entryWords
	Entry                     store.ProfileEntry
	Saved                     *undoAction
}

func (a *app) profileEntriesPage(id string, part profilePart, entries *store.ProfileEntries, hint string) *profileEntriesView {
	words := profileEntryWords[part.Heading]
	action := a.addressOf(profileEntryPath, profileSectionParam, part.Heading)
	to := func(entry, do string, more ...hiddenField) post {
		return post{ID: id + "-" + entry + "-" + do, Action: action, Hidden: append([]hiddenField{{"do", do}, {"entry", entry}}, more...)}
	}
	view := &profileEntriesView{Words: words, Lead: proseOf(entries.Lead), Hint: hint,
		New: entryPart{post: post{ID: id + "-new", Action: action, Hidden: []hiddenField{{"do", entryAdd}}}, Part: entryAdd, Words: words}}
	if len(entries.List) > 0 {
		view.Count = count(len(entries.List), words.One)
	}
	keys := entryKeys(entries.List)
	for i, e := range entries.List {
		box := entryBox{ID: id + "-" + keys[i], Name: e.Name, About: entryAbout(e, words)}
		menu := func(part, title, summary string) {
			box.Parts = append(box.Parts, entryPart{post: to(keys[i], part), Part: part, Title: title, Summary: summary,
				Was: fingerprint(entryValues(part, e)...), Words: words, Entry: e})
		}
		if e.Plain {
			_, rest, _ := strings.Cut(e.Source, "\n")
			box.Text = proseOf(rest)
			menu(entrySource, "Edit as text", "This "+words.One+" has something the usual boxes do not hold")
		} else {
			menu(entryDetails, words.Details, entrySummary(e, words))
			if words.Titled {
				menu(entryTitles, "Job titles", titlesSummary(e))
			}
			if words.Described {
				box.Text = proseOf(e.Text)
			} else {
				summary := words.NoPoints
				if len(e.Points) > 0 {
					summary = count(len(e.Points), "point")
				}
				menu(entryPoints, words.Points, summary)
				for _, point := range e.Points {
					box.Points = append(box.Points, proseOf(point))
				}
				box.Add = &entryPart{post: to(keys[i], entryAddPoint, hiddenField{fieldWas, fingerprint(e.Source)}), Words: words}
			}
		}
		was := hiddenField{fieldWas, fingerprint(e.Source)}
		if i > 0 {
			move := to(keys[i], entryUp, was)
			box.Move = &move
		}
		remove := to(keys[i], entryRemove, was)
		box.Remove = &remove
		view.List = append(view.List, box)
	}
	return view
}

func (v *profileEntriesView) markSaved(undo *undoAction) bool {
	for _, box := range v.List {
		if box.Add != nil && box.Add.ID == undo.Setting {
			box.Add.Saved = undo
			return true
		}
		for i := range box.Parts {
			if box.Parts[i].ID == undo.Setting {
				box.Parts[i].Saved = undo
				return true
			}
		}
	}
	return false
}

// count is a number of things in words.
func count(n int, one string) string {
	if n != 1 {
		one += "s"
	}
	return strconv.Itoa(n) + " " + one
}

func joined(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), ", ")
}

// entrySpan is an entry's dates in words.
func entrySpan(e store.ProfileEntry) string {
	switch {
	case e.Current:
		return e.From + " to now"
	case e.To != "":
		return e.From + " to " + e.To
	}
	return e.From
}

// entryAbout is the line under an entry's name.
func entryAbout(e store.ProfileEntry, words entryWords) string {
	if words.Titled {
		about := dotted(e.Title, entrySpan(e), e.Place, e.Schedule)
		if len(e.Variants) > 0 {
			about += ". Also approved as " + strings.Join(e.Variants, ", ")
		}
		return about
	}
	return dotted(e.Place, entrySpan(e))
}

// dotted joins what there is of parts as a line under a name.
func dotted(parts ...string) string {
	return strings.Join(slices.DeleteFunc(parts, func(s string) bool { return s == "" }), " · ")
}

func entrySummary(e store.ProfileEntry, words entryWords) string {
	if words.Described {
		return strings.ReplaceAll(e.Text, "\n", " ")
	}
	return joined(e.Place, entrySpan(e))
}

func titlesSummary(e store.ProfileEntry) string {
	title := e.Title
	if title == "" {
		title = "No title yet"
	}
	if n := len(e.Variants); n > 0 {
		return title + " and " + count(n, "other")
	}
	return title
}

// entryValues are what one menu holds, for telling whether someone else changed them.
func entryValues(part string, e store.ProfileEntry) []string {
	switch part {
	case entryDetails:
		return []string{e.Name, e.Place, e.From, e.To, strconv.FormatBool(e.Current), e.Text, e.Schedule}
	case entryTitles:
		return append([]string{e.Title}, e.Variants...)
	case entryPoints:
		return e.Points
	}
	return []string{e.Source}
}

// entryPoint is one numbered bullet, in a field tall enough to show it.
type entryPoint struct {
	N, Rows int
	Text    string
}

// Points are the entry's bullets as the menu draws them.
func (p entryPart) Points() []entryPoint {
	var out []entryPoint
	for i, text := range p.Entry.Points {
		out = append(out, entryPoint{N: i + 1, Rows: textRows(text), Text: text})
	}
	return out
}

// TextRows is the height of a project's text.
func (p entryPart) TextRows() int { return textRows(p.Entry.Text) }

// textRows is a height that shows text without scrolling, within reason.
func textRows(text string) int {
	const perRow, least, most = 72, 2, 12
	rows := 0
	for line := range strings.SplitSeq(text, "\n") {
		rows += 1 + len(line)/perRow
	}
	return min(max(rows, least), most)
}

// changeProfileEntry is POST /profile/entry?section=HEADING.
func (a *app) changeProfileEntry(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, q *http.Request) {
		read, part, err := a.sectionToWrite(q)
		kind, ok := store.ProfileEntryKindOf(part.Heading)
		if err != nil || !ok || q.ParseForm() != nil {
			http.Error(w, profileGone, http.StatusNotFound)
			return
		}
		entries := store.ParseProfileEntries(kind, read.rawText(slices.Index(read.keys, part.Heading)))
		c := &entryChange{do: q.PostForm.Get("do"), entries: entries, words: profileEntryWords[part.Heading], form: q.PostForm}
		c.page = part.id()
		if err := c.find(); err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		if c.edits() {
			if now := entryValues(c.do, c.was); overtaken(q, now...) {
				refuseOvertaken(w, t, post{ID: c.status()}, entryNow(c.do, c.was), now...)
				return
			}
		}
		before := entries.Text()
		about, err := c.make()
		if err != nil {
			refuse(w, t, c.status(), err)
			return
		}
		at := url.Values{profileSectionParam: {part.Heading}}
		if entries.Text() == before {
			a.answerProfile(w, t, at, feedback{Message: "No changes to " + about})
			return
		}
		after := store.ParseProfileEntries(kind, entries.Text()).List
		undo, err := a.changeMaster(read, masterChange{id: c.saved(after), label: about, write: a.sectionWrite(read, part, entries.Text())})
		if err != nil && !store.Made(err) {
			refuse(w, t, c.status(), errors.New(profileRefusal(err)))
			return
		}
		a.answerProfile(w, t, at, feedback{Message: about + a.warning(err), Undo: undo})
	}
}

// entryChange is one request to change a section's entries.
type entryChange struct {
	page, do string
	at       int
	entries  *store.ProfileEntries
	was      store.ProfileEntry
	words    entryWords
	form     url.Values
}

// edits reports a change to one menu, rather than to the list.
func (c *entryChange) edits() bool {
	return slices.Contains([]string{entryDetails, entryTitles, entryPoints, entrySource}, c.do)
}

// status is where the form that sent the change is answered.
func (c *entryChange) status() string {
	switch {
	case c.edits():
		return c.page + "-" + c.form.Get("entry") + "-" + c.do
	case c.do == entryAdd:
		return c.page + "-new"
	case c.do == entryAddPoint:
		return c.page + "-" + c.form.Get("entry") + "-" + c.do
	}
	return c.page
}

// saved is where the change's Undo goes: beside the menu, which a new name has moved to
// another id, or at the top for a change to the list.
func (c *entryChange) saved(entries []store.ProfileEntry) string {
	if (c.edits() || c.do == entryAddPoint) && c.at < len(entries) {
		return c.page + "-" + entryKeys(entries)[c.at] + "-" + c.do
	}
	return c.page
}

// entryKeys name the entries in a page's ids and requests. A name stays with its entry when
// others are added, moved or removed around it; a repeated one is numbered.
func entryKeys(entries []store.ProfileEntry) []string {
	seen, keys := map[string]int{}, make([]string, 0, len(entries))
	for _, e := range entries {
		key := cssID(e.Name)
		if seen[key]++; seen[key] > 1 {
			key += "-" + strconv.Itoa(seen[key])
		}
		keys = append(keys, key)
	}
	return keys
}

// find settles which entry the request is about. Moving or removing one needs it to be just
// as it was drawn, as two jobs at one employer share a name.
func (c *entryChange) find() error {
	if c.do == entryAdd {
		return nil
	}
	gone := errors.New("That " + c.words.One + " has changed since. Refresh the page and try again.")
	c.at = slices.Index(entryKeys(c.entries.List), c.form.Get("entry"))
	if c.at < 0 {
		return gone
	}
	c.was = c.entries.List[c.at]
	switch {
	case c.edits():
		if (c.do == entrySource) != c.was.Plain {
			return gone
		}
	case c.form.Get(fieldWas) != fingerprint(c.was.Source), c.do == entryUp && c.at == 0:
		return gone
	}
	return nil
}

// make applies the change to the entries and says what it did.
func (c *entryChange) make() (about string, err error) {
	e := c.was
	switch c.do {
	case entryUp:
		c.entries.MoveUp(c.at)
		return e.Name + " moved up", nil
	case entryRemove:
		c.entries.Remove(c.at)
		return e.Name + " removed", nil
	case entrySource:
		if err := c.entries.SetSource(c.at, c.form.Get("source")); err != nil {
			return "", err
		}
		return e.Name + " saved", nil
	case entryAdd:
		if err := c.readDetails(&e); err != nil {
			return "", err
		}
		if c.words.Titled {
			if err := c.readTitle(&e); err != nil {
				return "", err
			}
		}
		c.entries.Add(e)
		return e.Name + " added", nil
	case entryDetails:
		if err := c.readDetails(&e); err != nil {
			return "", err
		}
	case entryTitles:
		if err := c.readTitle(&e); err != nil {
			return "", err
		}
		e.Variants = nil
		for _, typed := range c.form["variant"] {
			for title := range strings.SplitSeq(typed, ",") {
				if title = oneLine(title); title != "" && !slices.Contains(e.Variants, title) {
					e.Variants = append(e.Variants, title)
				}
			}
		}
	case entryAddPoint:
		point := entryText(c.form.Get(fieldAdd))
		if point == "" {
			return "", errors.New("write it first")
		}
		e.Points = append(slices.Clone(e.Points), point)
	case entryPoints:
		e.Points = nil
		for _, typed := range c.form["point"] {
			if point := entryText(typed); point != "" {
				e.Points = append(e.Points, point)
			}
		}
	default:
		return "", errors.New(noSuchSetting)
	}
	c.entries.Set(c.at, e)
	return e.Name + " · " + c.menu() + " saved", nil
}

func (c *entryChange) menu() string {
	switch c.do {
	case entryDetails:
		return c.words.Details
	case entryTitles:
		return "Job titles"
	}
	return c.words.Points
}

func (c *entryChange) readDetails(e *store.ProfileEntry) error {
	e.Name = oneLine(c.form.Get(fieldName))
	if c.words.Described {
		e.Name, e.Text = strings.ReplaceAll(e.Name, "**", ""), entryText(c.form.Get("text"))
	}
	if e.Name == "" {
		return fieldError{fieldName, c.words.Required}
	}
	if c.words.Described {
		return nil
	}
	e.Place, e.From, e.To, e.Current = oneLine(c.form.Get("place")), oneLine(c.form.Get("from")), oneLine(c.form.Get("to")), c.form.Get("now") != ""
	if c.words.Titled {
		e.Schedule = oneLine(c.form.Get("schedule"))
	}
	if e.Current {
		e.To = ""
	}
	if e.From == "" && (e.Current || e.To != "") {
		return fieldError{"from", "enter when it started"}
	}
	return nil
}

func (c *entryChange) readTitle(e *store.ProfileEntry) error {
	if e.Title = oneLine(c.form.Get("title")); e.Title == "" {
		return fieldError{"title", "enter your title"}
	}
	return nil
}

// oneLine is a value typed into a one-line field.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// entryText is text typed into a bullet: a blank line would end the bullet, so there is none.
func entryText(s string) string {
	var lines []string
	for line := range strings.SplitSeq(strings.ReplaceAll(s, "\r\n", "\n"), "\n") {
		if line = strings.TrimRight(line, " \t"); line != "" {
			lines = append(lines, line)
		}
	}
	return strings.TrimSpace(strings.Join(lines, "\n"))
}

// entryNow is a menu's values as a conflict note shows them.
func entryNow(part string, e store.ProfileEntry) string {
	switch part {
	case entryDetails:
		return joined(e.Name, e.Place, entrySpan(e), e.Text, e.Schedule)
	case entryTitles:
		return joined(append([]string{e.Title}, e.Variants...)...)
	case entryPoints:
		return strings.Join(e.Points, "\n")
	}
	return e.Source
}
