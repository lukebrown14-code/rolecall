package screens

import (
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// Search looks through every Application, open and closed, as the Owner types: names, people,
// notes, interviews, gaps, places and the ads. It also finds Rolecall's own pages, so that
// "backup" leads somewhere. internal/tracker ranks what it finds.

// searchPage is what templates/search.html draws.
type searchPage struct {
	URL    string // the address of what the page shows, for the location bar
	Path   string
	Search searchField
	Blank  bool // nothing was asked
	Count  string
	Pages  []link // Rolecall's own
	Groups []resultGroup
	Pager  *pager
	Empty  *emptyState
	// PageOnly is set when the words found a page of Rolecall and no Application.
	PageOnly bool
}

type resultGroup struct {
	Title string
	Count int
	Rows  []resultRow
}

// resultRow is one Application found, and where when its name does not say.
type resultRow struct {
	ID, Href, Company, Title string
	Status, Stage            string
	Label                    string
	Hit                      []tracker.Piece
}

// found is one result before it is worded: an Application, or one that cannot be read.
type found struct {
	tracker.Match
	broken *store.Application
}

func (a *app) searchRoutes(r router) {
	page := a.parse("templates/search.html", "templates/empty.html", "templates/record/icons.html", "templates/lists/pages.html")
	r.get(searchScreen.Path, func(w http.ResponseWriter, q *http.Request) { a.searchPage(w, q, page) })
}

func (a *app) searchPage(w http.ResponseWriter, r *http.Request, t *template.Template) {
	// An address from before, which opened a record here.
	if id := r.URL.Query().Get(paramApp); id != "" {
		to := a.address(allScreen, listState{app: id, from: fromSearch})
		if now, ok := a.chosen(id); ok {
			to = a.homeFrom(fromSearch, now)
		}
		http.Redirect(w, r, to, http.StatusSeeOther)
		return
	}
	htmx := r.Header.Get("HX-Request") != ""
	apps, err := a.applications(!htmx)
	if err != nil {
		http.Error(w, "rolecall cannot read the jobs folder in this Workspace.", http.StatusInternalServerError)
		return
	}
	state := readSearch(r.URL.Query())
	data := a.buildSearch(state, apps)
	if target := r.Header.Get("HX-Target"); htmx && (target == "rows" || target == "row-list") {
		a.renderPart(w, t, "search-parts", searchScreen, data)
		return
	}
	a.render(w, t, searchScreen, data)
}

func readSearch(q url.Values) listState {
	return listState{text: readText(q), page: readPage(q)}
}

func (a *app) buildSearch(state listState, apps []store.Application) searchPage {
	env, _ := a.env()
	words := tracker.Words(state.text)
	p := searchPage{Path: a.path(searchScreen.Path), Blank: len(words) == 0, Pages: a.pagesFor(words),
		Search: searchField{Label: searchScreen.Name, Name: "Search names, people, your notes, interviews and ads", Value: state.text, Placeholder: "A company, a person, or something you noted"}}
	all := a.find(apps, words, env)
	pages := pagesOf(len(all))
	state.page = min(max(state.page, 1), pages)
	p.URL = a.address(searchScreen, state)
	a.lists.set(searchScreen.Path, state.query())
	if p.Blank {
		return p
	}
	p.Count = "Nothing found"
	if len(all) > 0 {
		p.Count = plural(len(all), "match", "matches")
	}
	from := (state.page - 1) * pageRows
	to := min(len(all), from+pageRows)
	byName := len(all)
	if i := slices.IndexFunc(all, func(f found) bool { return !f.ByName }); i >= 0 {
		byName = i
	}
	group := func(title string, start, end int) {
		g := resultGroup{Title: title, Count: end - start}
		for _, f := range all[min(max(start, from), to):min(max(end, from), to)] {
			g.Rows = append(g.Rows, a.result(f))
		}
		if len(g.Rows) > 0 {
			p.Groups = append(p.Groups, g)
		}
	}
	if byName == 0 || byName == len(all) {
		group("Matches", 0, len(all))
	} else {
		group("By name", 0, byName)
		group("Mentioned in notes, interviews and ads", byName, len(all))
	}
	if pages > 1 {
		p.Pager = a.pagerOf(searchScreen, state, len(all))
	}
	if len(all) == 0 && len(p.Pages) == 0 {
		p.Empty = &emptyState{Heading: "Nothing matches “" + state.text + "”", Text: "Try one word, a first name, or a place.", Clear: a.path(searchScreen.Path)}
		if len(apps) == 0 {
			p.Empty.Clear, p.Empty.Primary = "", &emptyAction{Label: wordAddLead, Get: a.path(addPath)}
		}
	}
	return p
}

// find is every match, those that cannot be read last of the ones found by name: a record is never
// out of reach because its file is damaged.
func (a *app) find(apps []store.Application, words []string, env tracker.Env) []found {
	if len(words) == 0 {
		return nil
	}
	read := func(file string) func(tracker.Entry) string {
		return func(e tracker.Entry) string {
			if file == fileNotes && !e.App.HasNotes || file == fileJD && !e.App.JDHasText {
				return ""
			}
			text, _ := a.readingText(e.App.Folder, file)
			return plainText(string(untitled(text)))
		}
	}
	var out, mentioned []found
	for _, m := range tracker.Search(tracker.Entries(apps, a.workEvents(), env), words, read(fileNotes), read(fileJD)) {
		if m.ByName {
			out = append(out, found{Match: m})
		} else {
			mentioned = append(mentioned, found{Match: m})
		}
	}
	for i, x := range apps {
		if x.Malformed != nil && tracker.Found(a.id(x.Folder), words) {
			out = append(out, found{Match: tracker.Match{ByName: true}, broken: &apps[i]})
		}
	}
	return append(out, mentioned...)
}

func (a *app) result(f found) resultRow {
	if f.broken != nil {
		id := a.id(f.broken.Folder)
		return resultRow{ID: "found-" + id, Href: a.path(unreadablePath), Company: id, Status: "Can’t be read"}
	}
	r := f.Entry.App
	id := a.id(r.Folder)
	status := r.Status
	if r.Filtered() {
		status = labelFiltered
	}
	return resultRow{ID: "found-" + id, Href: a.homeFrom(fromSearch, r), Company: name(id, r), Title: r.Title, Status: status, Stage: stageClass(r.Status), Label: f.Label, Hit: f.Text}
}

// plainText is Markdown without the marks that open its lines.
func plainText(text string) string {
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = plainLine(listMark.ReplaceAllString(line, ""))
	}
	return strings.Join(lines, "\n")
}

// pageHit is a page of Rolecall and the words that lead to it besides its name.
type pageHit struct {
	name, href, words string
}

// maxPageHits keeps the pages from crowding out the Applications.
const maxPageHits = 4

// pagesFor finds Rolecall's own pages.
func (a *app) pagesFor(words []string) []link {
	if len(words) == 0 || len(words) == 1 && len([]rune(words[0])) < 2 {
		return nil
	}
	hits := []pageHit{
		{todayScreen.Name, a.path(todayScreen.Path), "agenda due late"},
		{leadsScreen.Name, a.path(leadsScreen.Path), "decide shortlist dismiss"},
		{"Dismissed Leads", a.address(leadsScreen, listState{view: leadsList.views[1].value}), "restore"},
		{"Filtered Leads", a.address(leadsScreen, listState{view: leadsList.views[2].value}), "search rule"},
		{preparingScreen.Name, a.path(preparingScreen.Path), "draft resume cover letter documents"},
		{waitingScreen.Name, a.path(waitingScreen.Path), "follow up applied silence"},
		{talkingScreen.Name, a.path(talkingScreen.Path), "interview offer"},
		{"Closed applications", a.address(allScreen, listState{view: toneClosed}), "rejected withdrawn"},
		{statsScreen.Name, a.path(statsScreen.Path), "stats statistics response rate tracks gaps"},
		{profileScreen.Name, a.path(profileScreen.Path), "experience achievements skills resume facts"},
		{helpScreen.Name, a.path(helpScreen.Path), "words meaning"},
	}
	for _, group := range settingsSections {
		for _, spec := range group.Pages {
			hits = append(hits, pageHit{spec.Name, a.settingsHref(settingsView{Page: spec.Slug}), pageWords[spec.Slug]})
		}
	}
	for _, group := range profileGroups {
		for _, page := range group.Pages {
			hits = append(hits, pageHit{page.Name, a.profileHref(page.Parts[0]), "profile " + partWords[page.Name]})
		}
	}
	var out []link
	for _, h := range hits {
		if len(out) < maxPageHits && tracker.Found(h.name+" "+h.words, words) {
			out = append(out, link{Label: h.name, Href: h.href})
		}
	}
	return out
}

// pageWords are what the Owner may call a page of Settings.
var pageWords = map[string]string{
	pageJobSearch: "places remote salary visa settings", pageJobBoards: "sources seek linkedin indeed", pageLimits: "age applicants rules listing limits",
	pageTracks: "roles titles", pageDocuments: "pages words pdf pandoc typst", pageGuardrails: "ai guardrails client block allow ask permission",
	pageConnectAI: "mcp claude codex client", pageAboutAI: "read privacy client", pageAppearance: "theme dark light text size", pageReminders: "alerts follow up days warn expires",
	pageFiles: "downloads workspace switch", pageBackup: "back up restore copy zip private", pageWhatsNew: "version release notes what's new",
}

// partWords are what the Owner may call a page of the Profile.
var partWords = map[string]string{
	profileHeadingContact: "name email phone address", pageAnswers: "forms notice period visa work rights", pagePrivate: "private context",
	pageImport: "resume onboarding start interview", pageHistory: "versions restore", pageHeadlines: "title", profileHeadingExperience: "jobs achievements totals",
	profileHeadingProjects: "notes", profileHeadingEducation: "degree course", pageSkills: "key technical", pageEvidence: "professional facts feedback",
	pageWriting: "never claim preferences phrasing bank",
}
