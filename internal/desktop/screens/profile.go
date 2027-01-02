package screens

import (
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/documents"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// The Profile screen (docs/reference/spec.md, "Profile screen"):
// a directory of the Profile's parts and the chosen one, changed where it is shown. It is the
// one screen that writes profile/master-profile.md, the Contact table or one section at a
// time, and, as whole files, profile/projects.md, profile/writing-preferences.md and
// profile/phrasing-bank.md. It writes no other Profile file, and no CV.
//
// Nothing is cached: each request reads the Workspace afresh. Forms carry a fingerprint of
// the part they were drawn with (settings_controls.go), so a change made meanwhile to that
// part is noticed and one to any other part is not in the way.

const (
	profileSectionFormPath = "/profile/section"
	profileEntryPath       = "/profile/entry"
	profileFileFormPath    = "/profile/file"
	profileContactFormPath = "/profile/contact"
	profileCVAttachPath    = "/profile/cv/attach"
	profileCVRemovePath    = "/profile/cv/remove"
	profileCVDownloadPath  = "/profile/cv/download"
	profileCVReadPath      = "/profile/cv/read"

	profileDocumentView = "document"
	profileSectionParam = "section"
	profileFileParam    = "file"
	profileCVParam      = "cv"
	profileEditParam    = "edit"
	profileWas          = "was"

	generalCV = "general"
)

// Headings of master-profile.md's sections, and the Contact's two required fields.
const (
	profileHeadingContact    = "Contact"
	profileHeadingExperience = store.ExperienceHeading
	profileHeadingTotals     = store.ExperienceTotalsHeading
	profileHeadingSummary    = "Summary"
	profileHeadingProjects   = "Projects"
	profileHeadingEducation  = "Education"
	profileHeadingTechnical  = "Technical Skills"
	profileContactName       = "Name"
	profileContactEmail      = "Email"
)

const (
	// profileEditNote is the quiet line over an editor: documents are written from the
	// Profile, so one already built may no longer match it.
	profileEditNote  = "Documents already built may no longer match the Profile."
	profileEmptyHint = "Nothing here yet. Use Edit to write it."
	editAsText       = "Edit as text"
	notWritten       = "Empty"
)

// profilePart is one part of the Profile: the section, file, CV or view it shows. Heading is
// the section's heading, for one the file may not have yet. Why is a line on what it is for.
// Add is the placeholder of the field that adds a line, for a part that is a list; Commas
// makes the list words on one line.
type profilePart struct {
	Name, Heading, File, CV, View, Why string
	Add                                string
	Commas                             bool
}

// profilePageSpec is one page of the directory: what it is called, what it is for, and the
// parts on it. Each part keeps an address of its own, which opens its page.
type profilePageSpec struct {
	Name, Intro string
	Parts       []profilePart
}

// profileGroup is a group of the directory. AI marks the one an AI client writes from, which
// folds away while none has connected.
type profileGroup struct {
	Name  string
	AI    bool
	Pages []profilePageSpec
}

// The pages other code names.
const (
	pageAnswers   = "Reusable answers"
	pagePrivate   = "Private notes"
	pageHeadlines = "Headlines and summary"
	pageSkills    = "Skills"
	pageEvidence  = "Evidence"
	pageImport    = "Import"
	pageHistory   = "History"
	partHeadlines = "Headlines"
	pageWriting   = "Writing rules"

	answersView  = "answers"
	privateView  = "private"
	evidenceView = "evidence"
)

var contactPart = profilePart{Name: profileHeadingContact, Heading: profileHeadingContact}

// profileGroups are the directory. What is under You works on its own; the rest is what an AI
// client writes documents from. A section the Owner added, or repeated, and a CV besides the
// general one each have a page of their own at the end.
var profileGroups = []profileGroup{
	{Name: "You", Pages: []profilePageSpec{
		{profileHeadingContact, "Your name and how to reach you, printed on every document.", []profilePart{contactPart}},
		{pageAnswers, "Answers you reuse on application forms. Rolecall never fills a form in for you. An AI client you connect can read them.", []profilePart{{Name: pageAnswers, View: answersView}}},
		{"General CV", "Your CV for no particular application.", []profilePart{{Name: "General CV", CV: generalCV}}},
		{pagePrivate, "Notes about your career that only you see. Your AI client cannot read them, and no document uses them.", []profilePart{{Name: pagePrivate, View: privateView}}},
		{pageImport, "Build the Profile from a resume you already have, or answer one question at a time.", []profilePart{{Name: pageImport, View: onboardingView}}},
		{pageHistory, "Each save keeps the version before it. You can compare one with what is there now, and bring it back.", []profilePart{{Name: pageHistory, View: profileDocumentView}}},
	}},
	{Name: groupAI, AI: true, Pages: []profilePageSpec{
		{pageHeadlines, "", []profilePart{
			{Name: partHeadlines, Heading: "Headlines (approved per track)", Why: "The title line for each Track."},
			{Name: profileHeadingSummary, Heading: profileHeadingSummary, Why: "An opening paragraph documents may adapt."},
		}},
		{profileHeadingExperience, "Each job, with approved titles and what you did. Documents take their facts from here, Projects, Education, Skills and Evidence.", []profilePart{
			{Name: profileHeadingExperience, Heading: profileHeadingExperience},
			{Name: profileHeadingTotals, Heading: profileHeadingTotals, Why: "Only needed if your documents state a total, such as “8 years of experience”."},
		}},
		{profileHeadingProjects, "Things you built that are not part of a job.", []profilePart{
			{Name: profileHeadingProjects, Heading: profileHeadingProjects},
			{Name: "Project notes", File: "projects.md", Why: "More about each project, for your AI client to draw on."},
		}},
		{profileHeadingEducation, "Your degrees and courses.", []profilePart{{Name: profileHeadingEducation, Heading: profileHeadingEducation}}},
		{pageSkills, "", []profilePart{
			{Name: "Key Skills", Heading: "Key Skills keyword pool", Why: "What a resume’s skills are chosen from. Keep to skills you can talk about.", Add: "Add skills, with commas between them", Commas: true},
			{Name: profileHeadingTechnical, Heading: profileHeadingTechnical, Why: "Grouped lines for your general CV.", Add: "Languages: …"},
		}},
		{pageEvidence, "Facts documents may draw on, such as a figure or a piece of feedback. Keep advice and doubts in Private notes.", []profilePart{{Name: pageEvidence, View: evidenceView}}},
		{pageWriting, "", []profilePart{
			{Name: "Never claim", Heading: "Facts that are NOT available", Why: "Facts no document may state or imply.", Add: "No …"},
			{Name: "Writing preferences", File: "writing-preferences.md", Why: "How your documents should sound.", Add: "Add a preference"},
			{Name: "Phrasing bank", File: "phrasing-bank.md", Why: "Wording you have approved."},
		}},
	}},
}

// linksPage is not in the directory: a notice on every page leads to it while a link waits.
var linksPage = profilePageSpec{"Links to check", "", []profilePart{{Name: "Links to check", View: profileLinksView}}}

// profilePageNamed is a page of the directory by name.
func profilePageNamed(name string) profilePageSpec {
	for _, g := range profileGroups {
		for _, page := range g.Pages {
			if page.Name == name {
				return page
			}
		}
	}
	return profileGroups[0].Pages[0]
}

// profileHints say what goes in a part that the starter file has no words for.
var profileHints = map[string]string{
	profileHeadingProjects:  "Things you built that are not part of a job.",
	profileHeadingEducation: "Your degrees and courses.",
	profileHeadingTechnical: "Your tools and languages, grouped the way a resume lists them.",
}

// profilePage is what the Profile frame draws.
type profilePage struct {
	Nav          deskNav
	Title, Intro string
	// Guard says what the AI client may do here, on the pages it writes from.
	Guard *profileGuard
	// Unchecked is how many links in the Profile the Owner has not trusted.
	Unchecked  int
	LinksCheck string
	// Error is a Profile that could not be read: the page says so alone.
	Error *errorState

	// A page is its Sections, or one of these views.
	Sections   []*profileSection
	View       string
	Onboarding store.Onboarding
	Records    []profileRecord
	Answers    *profileAnswers
	// Links are the Profile links the Owner has not trusted, for the links view.
	Links []documents.ProfileLink
	// OOB marks the page for the out-of-band swap a POST answers with.
	OOB bool
}

// profileGuard is the line on what an AI client may do to the Profile.
type profileGuard struct{ Connected, Blocked, Asks bool }

// profileSection is one part as its page shows it: a list, text, an editor, entries or a CV.
type profileSection struct {
	// ID names the part's own status line and starts the id of every form in it.
	ID, Title, Why string
	// Untitled is a part whose page already has its name.
	Untitled bool
	// At marks the part the address chose, when it is not the first.
	At bool

	List       *profileList
	Text       *profileText
	Editor     *profileEditor
	Entries    *profileEntriesView
	Experience *profileExperience
	CV         *profileCVView

	// Edit is the address of this part as an editor, or "" when it cannot be edited.
	Edit, EditLabel string
	Warning, Next   string
	// Also are Contact fields the form does not have. A save keeps them.
	Also []store.ProfilePair
	// Saved is the Undo for the change just made to the part as a whole, or nil.
	Saved *undoAction
}

// Status is the id of the part's own status line.
func (p *profileSection) Status() string { return "status-" + p.ID }

// KeepsDrafts reports whether every form on the page carries its text across a redraw. The
// setup and evidence views hold back a live refresh while one is being filled in instead.
func (p *profilePage) KeepsDrafts() bool { return p.View == "" || p.View == answersView }

// profileText is a part read as Markdown.
type profileText struct {
	HTML        template.HTML
	Empty, Hint string
}

// profileEditor is a part being written: the Contact fields, or one part's Markdown.
type profileEditor struct {
	post
	Note   string
	Was    string
	Fields []profileField
	// Markdown draws the textarea, with Text in it, which may be empty.
	Markdown     bool
	Label, Text  string
	Placeholder  string
	Commit, Back string
}

// profileField is one field of an editor, under a heading of its own when it starts a part.
type profileField struct {
	field
	Part string
	Wide bool
}

// profileAnswer is a POST's success: the page redrawn, out of band, and the message.
type profileAnswer struct {
	Page     *profilePage
	Feedback feedback
}

// profileRoutes registers the Profile screen: its page, the writes to its parts, and the
// general CV's attachment controls.
func (a *app) profileRoutes(r router, t *template.Template) {
	r.post(onboardingImportPath, a.onboard(t))
	r.post("/profile/onboarding", a.onboard(t))
	r.post("/profile/history", a.changeProfileRecord(t))
	r.post(profileLinksPath, a.trustProfileLink(t))
	r.get(profileScreen.Path, func(w http.ResponseWriter, q *http.Request) { a.profilePageHandler(w, q, t) })
	r.post(profileSectionFormPath, a.saveProfileSection(t))
	r.post(profileEntryPath, a.changeProfileEntry(t))
	r.post(profileLinePath, a.changeProfileList(t))
	r.post(profileHeadlinesPath, a.saveHeadlines(t))
	r.post(profileAnswerPath, a.saveFormAnswer(t))
	r.post(profileExperienceKeep, a.keepExperience(t))
	r.post(profileFileFormPath, a.saveProfileFile(t))
	r.post(profileContactFormPath, a.saveProfileContact(t))
	r.post(profileCVAttachPath, a.profileCVAttach(t))
	r.get(profileCVRemovePath, a.profileCVRemoveDialog(t))
	r.post(profileCVRemovePath, a.profileCVRemove(t))
	r.get(profileCVDownloadPath, a.profileCVDownload)
	r.get(profileCVReadPath, a.profileCVRead(t))
}

// profilePageHandler serves GET /profile.
func (a *app) profilePageHandler(w http.ResponseWriter, q *http.Request, t *template.Template) {
	page, err := a.profilePageFor(q.URL.Query())
	if err != nil {
		http.Error(w, cannotDraw, http.StatusInternalServerError)
		return
	}
	if q.Header.Get(htmxRequestHeader) != "" {
		// A live refresh keeps the note beside what was just saved.
		page.markSaved(a.undoLog.current())
	}
	a.render(w, t, profileScreen, page)
}

// profileRead is the Profile as one request reads it.
type profileRead struct {
	store.Profile
	text     string // master-profile.md as it stands
	revision string
	// keys address the sections, in file order: a heading, numbered when it is repeated.
	keys []string
	// bare are the views with nothing in them.
	bare map[string]bool
}

func (a *app) readProfile() (*profileRead, error) {
	prof, err := a.workspace.Profile()
	if err != nil {
		return nil, err
	}
	read := &profileRead{Profile: prof}
	return read, a.readMaster(read)
}

// readMaster reads master-profile.md alone, which is all a write to it needs.
func (a *app) readMaster(read *profileRead) error {
	doc, err := a.workspace.ReadMasterProfile()
	if err != nil {
		return err
	}
	read.Exists, read.text, read.revision = doc.Exists(), string(doc.Bytes()), doc.Revision()
	if read.Exists {
		read.Sections = store.ProfileSectionsOf(read.text)
	}
	read.keys = sectionKeys(read.Sections)
	return nil
}

// sectionKeys are the sections' addresses. They are headings rather than positions, so a
// section an AI client adds or moves never turns an open editor into another section's.
func sectionKeys(sections []store.ProfileSection) []string {
	seen, keys := map[string]int{}, make([]string, 0, len(sections))
	for _, s := range sections {
		seen[s.Heading]++
		key := s.Heading
		if n := seen[s.Heading]; n > 1 {
			key += " (" + strconv.Itoa(n) + ")"
		}
		keys = append(keys, key)
	}
	return keys
}

// headed reports a Profile split into sections. Text with no headings reads as one part that
// cannot be written a section at a time.
func (r *profileRead) headed() bool {
	_, ok := store.ProfileSectionText(r.text, 0)
	return ok
}

// groups are the directory with this Profile's own sections and CVs added. A section the
// Profile does not have yet is listed, so it can be written here.
func (r *profileRead) groups(views bool) []profileGroup {
	used, out := map[string]bool{}, []profileGroup{}
	for _, group := range profileGroups {
		g := profileGroup{Name: group.Name, AI: group.AI}
		for _, page := range group.Pages {
			p := profilePageSpec{Name: page.Name, Intro: page.Intro}
			for _, part := range page.Parts {
				if part, ok := r.found(part, used); ok && (part.View == "" || views) {
					p.Parts = append(p.Parts, part)
				}
			}
			if len(p.Parts) > 0 {
				g.Pages = append(g.Pages, p)
			}
		}
		out = append(out, g)
	}
	own := func(part profilePart) {
		last := &out[len(out)-1]
		last.Pages = append(last.Pages, profilePageSpec{Name: part.Name, Parts: []profilePart{part}})
	}
	for _, key := range r.keys {
		if !used[key] {
			own(profilePart{Name: key, Heading: key})
		}
	}
	for _, cv := range r.CVs {
		if cv.Name != generalCV {
			own(profilePart{Name: cv.FileName(), CV: cv.Name})
		}
	}
	return out
}

// found is a part with the key its section has in this Profile, or false when it cannot be
// shown: text with no headings has no section to write.
func (r *profileRead) found(part profilePart, used map[string]bool) (profilePart, bool) {
	if part.Heading == "" {
		return part, true
	}
	contact := part.Name == profileHeadingContact
	at := slices.IndexFunc(r.keys, func(key string) bool {
		return key == part.Heading || !contact && profileShortHeading(key) == part.Name
	})
	if at >= 0 {
		part.Heading = r.keys[at]
		used[part.Heading] = true
	}
	return part, at >= 0 || contact || r.headed()
}

// profilePartOf is the page an address chooses and the part of it, or Contact when it names
// none.
func profilePartOf(groups []profileGroup, v url.Values) (profilePageSpec, profilePart) {
	param, value := "", ""
	for _, p := range []string{paramView, profileCVParam, profileFileParam, profileSectionParam} {
		if value = v.Get(p); value != "" {
			param = p
			break
		}
	}
	if param == paramView && value == profileLinksView {
		return linksPage, linksPage.Parts[0]
	}
	for _, g := range groups {
		for _, page := range g.Pages {
			for _, part := range page.Parts {
				if p, is := part.address(); p == param && is == value {
					return page, part
				}
			}
		}
	}
	return groups[0].Pages[0], contactPart
}

// address is the part's parameter and its value.
func (p profilePart) address() (param, value string) {
	switch {
	case p.View != "":
		return paramView, p.View
	case p.CV != "":
		return profileCVParam, p.CV
	case p.File != "":
		return profileFileParam, p.File
	}
	return profileSectionParam, p.Heading
}

// profileHref is a part's address, with more parameters after it.
func (a *app) profileHref(p profilePart, more ...string) string {
	param, value := p.address()
	if p.Name == profileHeadingContact {
		return a.addressOf(profileScreen.Path, more...)
	}
	return a.addressOf(profileScreen.Path, append([]string{param, value}, more...)...)
}

// id names the part in a page's ids.
func (p profilePart) id() string {
	param, value := p.address()
	return cssID(param + "=" + value)
}

// valueOf is what the directory says under a page that needs something done, or "".
func (r *profileRead) valueOf(page profilePageSpec) string {
	empty := 0
	for _, part := range page.Parts {
		switch value := r.value(part); value {
		case "":
		case notWritten:
			empty++
		default:
			return value
		}
	}
	if empty == len(page.Parts) {
		return notWritten
	}
	return ""
}

func (r *profileRead) value(p profilePart) string {
	switch {
	case p.View != "":
		if r.bare[p.View] {
			return notWritten
		}
		return ""
	case p.CV != "":
		cv := profileCVNamed(r.CVs, p.CV)
		switch {
		case cv == nil:
			return ""
		case cv.PDF == "":
			return "No PDF built"
		case cv.Stale:
			return "PDF is out of date"
		}
		return ""
	case p.File != "":
		if profileFileNamed(r.Files, p.File) == nil {
			return notWritten
		}
		return ""
	case p.Name == profileHeadingContact:
		if r.Exists && len(r.Missing) > 0 {
			return strings.Join(r.Missing, " and ") + " missing"
		}
		return ""
	}
	if at := slices.Index(r.keys, p.Heading); at < 0 || r.Sections[at].Body == "" {
		return notWritten
	}
	return ""
}

// profilePageFor builds the page an address chooses.
func (a *app) profilePageFor(v url.Values) (*profilePage, error) {
	read, err := a.readProfile()
	if err != nil {
		return &profilePage{Title: profileScreen.Name, Error: &errorState{Heading: "Profile could not be read", Problem: a.problem(err), File: profilePath, Rescan: true}}, nil
	}
	imported := a.workspace.Imported()
	read.bare = map[string]bool{}
	if imported {
		for _, view := range []string{privateView, evidenceView} {
			records, err := a.profileRecords(view)
			if err != nil {
				return nil, err
			}
			read.bare[view] = len(records) == 0
		}
	}
	groups := read.groups(imported)
	spec, chosen := profilePartOf(groups, v)
	page := &profilePage{Title: spec.Name, Intro: spec.Intro, Nav: deskNav{Label: "Profile pages", Current: spec.Name}}
	for _, g := range groups {
		group := deskGroup{Name: g.Name}
		for _, p := range g.Pages {
			group.Links = append(group.Links, deskLink{Name: p.Name, Value: read.valueOf(p), Href: a.profileHref(p.Parts[0]), Current: p.Name == spec.Name && p.Parts[0] == spec.Parts[0]})
		}
		if g.AI {
			group.foldAI(a.aiConnected(), "Skip it if you write your own")
			if slices.ContainsFunc(group.Links, func(l deskLink) bool { return l.Current }) {
				if page.Guard, err = a.profileGuard(); err != nil {
					return nil, err
				}
			}
		}
		page.Nav.Groups = append(page.Nav.Groups, group)
	}
	if imported {
		links, err := documents.UntrustedProfileLinks(a.workspace)
		if err != nil {
			return nil, err
		}
		page.Links, page.Unchecked = links, len(links)
		page.LinksCheck = a.profileHref(linksPage.Parts[0])
	}
	if chosen.View != "" {
		page.View = chosen.View
		return page, a.loadProfileView(page)
	}
	for i, part := range spec.Parts {
		section := &profileSection{ID: part.id(), Title: part.Name, Why: part.Why, Untitled: len(spec.Parts) == 1 || part.Name == spec.Name, At: i > 0 && part == chosen}
		editing := part == chosen && v.Get(profileEditParam) != ""
		switch {
		case part.CV != "":
			a.profileCVPage(section, part, read)
		case part.File != "":
			a.profileFilePage(section, part, editing)
		case part.Name == profileHeadingContact:
			a.profileContactPage(section, read)
		default:
			a.profileSectionPage(section, part, read, editing)
		}
		page.Sections = append(page.Sections, section)
	}
	return page, nil
}

// profileGuard reads what the AI client may do to the Profile. Without an import there is no
// Guardrail yet, and it is asked each time.
func (a *app) profileGuard() (*profileGuard, error) {
	guard := &profileGuard{Connected: a.aiConnected(), Asks: true}
	if !a.workspace.Imported() {
		return guard, nil
	}
	modes, err := a.workspace.GuardrailModes()
	if err != nil {
		return nil, err
	}
	guard.Blocked, guard.Asks = modes[store.GuardrailProfile] == store.GuardrailBlock, modes[store.GuardrailProfile] == store.GuardrailAsk
	return guard, nil
}

// profileSectionPage is one `##` section: its entries in their boxes, its text, or its editor.
func (a *app) profileSectionPage(page *profileSection, part profilePart, read *profileRead, editing bool) {
	at := slices.Index(read.keys, part.Heading)
	var section store.ProfileSection
	if at >= 0 {
		section = read.Sections[at]
	}
	hint := section.Hint
	if hint == "" {
		hint = profileHint(part)
	}
	if read.headed() {
		page.Edit = a.profileHref(part, profileEditParam, "1")
	}
	if editing && page.Edit != "" {
		text := read.sectionText(at)
		page.editor(a, part, profileEditor{Label: part.Name, Markdown: true, Text: text, Placeholder: hint, Was: fingerprint(text),
			post: post{Action: a.addressOf(profileSectionFormPath, profileSectionParam, part.Heading)}})
		return
	}
	if part.Name == profileHeadingTotals {
		page.Experience = a.profileExperience(part, read)
	}
	if kind, ok := store.ProfileEntryKindOf(part.Heading); ok && read.headed() {
		page.EditLabel = editAsText
		page.Entries = a.profileEntriesPage(page.ID, part, store.ParseProfileEntries(kind, read.rawText(at)), hint)
		return
	}
	if part.Name == partHeadlines && read.headed() && a.headlinesForm(page, part, read.rawText(at)) {
		return
	}
	if part.Add != "" && read.headed() {
		if page.List = a.profileListOf(page.ID, part, read.rawText(at)); page.List != nil {
			page.EditLabel = editAsText
			return
		}
	}
	page.Text = &profileText{HTML: proseOf(section.Body), Empty: profileEmptyHint, Hint: hint}
}

// rawText is a section's Markdown as it stands, or "" for one the Profile does not have.
func (r *profileRead) rawText(at int) string {
	text, _ := store.ProfileSectionText(r.text, at)
	return text
}

// sectionText is rawText to be edited: a section holding only its how-to starts empty.
func (r *profileRead) sectionText(at int) string {
	if at < 0 || at >= len(r.Sections) || r.Sections[at].Body == "" {
		return ""
	}
	return store.DocumentText(r.rawText(at))
}

func profileHint(part profilePart) string {
	for _, g := range store.ProfileGuide {
		if g.Heading == part.Heading {
			return g.How
		}
	}
	return profileHints[part.Heading]
}

// editor turns the page into e, with what every editor has.
func (p *profileSection) editor(a *app, part profilePart, e profileEditor) {
	e.ID = p.ID
	e.Back = a.profileHref(part)
	if e.Commit == "" {
		e.Commit = "Save " + part.Name
	}
	if e.Note == "" {
		e.Note = profileEditNote
	}
	p.Editor, p.Edit = &e, ""
}

// markSaved puts the last change's Undo beside what it changed, when that is on this page.
func (p *profilePage) markSaved(undo *undoAction) bool {
	if undo == nil || undo.Setting == "" {
		return false
	}
	if p.Answers != nil && markSaved(p.Answers.Settings, undo) {
		return true
	}
	return slices.ContainsFunc(p.Sections, func(s *profileSection) bool { return s.markSaved(undo) })
}

func (p *profileSection) markSaved(undo *undoAction) bool {
	switch {
	case p.Editor != nil && p.Editor.Back != "":
		return false
	case undo.Setting == p.ID:
		p.Saved = undo
		return true
	case p.Entries != nil:
		return p.Entries.markSaved(undo)
	}
	return false
}

// proseOf is Markdown as a page shows it, or nothing when there is none to show: a
// section holding only whitespace draws no empty wrapper, so its empty text can show.
func proseOf(body string) template.HTML {
	if strings.TrimSpace(body) == "" {
		return ""
	}
	return prose([]byte(body))
}

// profileShortHeading is a section's directory name: without a trailing "(…)" aside, and
// shortened where the template's heading is long.
func profileShortHeading(h string) string {
	for _, group := range profileGroups {
		for _, page := range group.Pages {
			for _, part := range page.Parts {
				if part.Heading == h {
					return part.Name
				}
			}
		}
	}
	if i := strings.LastIndex(h, " ("); i > 0 && strings.HasSuffix(h, ")") {
		return h[:i]
	}
	return h
}

// profileFileNamed and profileCVNamed find a directory entry by name.
func profileFileNamed(files []store.ProfileFile, name string) *store.ProfileFile {
	for i := range files {
		if files[i].Name == name {
			return &files[i]
		}
	}
	return nil
}

func profileCVNamed(cvs []store.CV, name string) *store.CV {
	for i := range cvs {
		if cvs[i].Name == name {
			return &cvs[i]
		}
	}
	return nil
}

// answerProfile writes a successful write: the page redrawn out of band and the message,
// which stays unseen when the page says "Saved" itself. An editor closes, so the address
// becomes the one of the page it was opened from.
func (a *app) answerProfile(w http.ResponseWriter, t *template.Template, at url.Values, fb feedback, more ...func(*profilePage)) {
	page, err := a.profilePageFor(at)
	if err != nil {
		draw(w, t, "feedback", fb)
		return
	}
	page.OOB = true
	fb.Quiet = page.markSaved(fb.Undo)
	for _, change := range more {
		change(page)
	}
	w.Header().Set("HX-Replace-Url", a.path(profileScreen.Path)+"?"+at.Encode())
	draw(w, t, "profile-answer", profileAnswer{Page: page, Feedback: fb})
}

// profilePath is the master profile file the Profile screen names, and profileDir the
// folder the other Profile files are in.
const (
	profilePath = "profile/master-profile.md"
	profileDir  = "profile/"
)
