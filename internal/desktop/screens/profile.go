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

// The Profile screen (DESIGN.md, "Secondary workspaces"; docs/reference/spec.md, "Profile screen"):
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

	generalCV  = "general"
	groupOther = "Other sections"
	groupCV    = "CV"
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
	notWritten       = "Not written yet"
)

// profilePart is one page of the Profile: what the directory calls it, and the section, file,
// CV or view it shows. Heading is the section's heading, for one the file may not have yet.
type profilePart struct {
	Name, Heading, File, CV, View string
}

// profileGroups are the directory's groups. A section the Owner added, or repeated, is under
// "Other sections"; further CVs join theirs.
var profileGroups = []profilePartsGroup{
	{"About you", []profilePart{
		{Name: profileHeadingContact, Heading: profileHeadingContact},
		{Name: "Headlines", Heading: "Headlines (approved per track)"},
		{Name: profileHeadingSummary, Heading: profileHeadingSummary},
	}},
	{"History", []profilePart{
		{Name: profileHeadingExperience, Heading: profileHeadingExperience},
		{Name: profileHeadingTotals, Heading: profileHeadingTotals},
		{Name: profileHeadingProjects, Heading: profileHeadingProjects},
		{Name: "Project notes", File: "projects.md"},
		{Name: profileHeadingEducation, Heading: profileHeadingEducation},
	}},
	{"Skills", []profilePart{
		{Name: "Key Skills", Heading: "Key Skills keyword pool"},
		{Name: profileHeadingTechnical, Heading: profileHeadingTechnical},
	}},
	{"Writing rules", []profilePart{
		{Name: "Never claim", Heading: "Facts that are NOT available"},
		{Name: "Writing preferences", File: "writing-preferences.md"},
		{Name: "Phrasing bank", File: "phrasing-bank.md"},
	}},
	{groupOther, nil},
	{groupCV, []profilePart{{Name: "General CV", CV: generalCV}}},
	{"Setup and evidence", []profilePart{
		{Name: "Start or resume Profile", View: onboardingView},
		{Name: "Professional evidence", View: "evidence"},
		{Name: "Reusable answers", View: "answers"},
		{Name: "Private context", View: "private"},
		{Name: "Links to check", View: profileLinksView},
		{Name: "Profile history", View: profileDocumentView},
	}},
}

// profileHints say what goes in a part that the starter file has no words for.
var profileHints = map[string]string{
	profileHeadingProjects:  "Things you built that are not part of a job.",
	profileHeadingEducation: "Your degrees and courses.",
	profileHeadingTechnical: "Your tools and languages, grouped the way a resume lists them.",
}

// profilePage is what the Profile frame draws.
type profilePage struct {
	Nav deskNav
	// ID names the page's own status line and starts the id of every form in it.
	ID, Title, Intro string
	// Error is a Profile that could not be read: the page says so alone.
	Error *errorState
	// Missing is a Workspace with no master-profile.md: the empty state.
	Missing *emptyState

	// One of these is the part shown: a view, text, an editor, entries or a CV.
	View       string
	Onboarding store.Onboarding
	Records    []profileRecord
	// Links are the Profile links the Owner has not trusted, for the links view.
	Links      []documents.ProfileLink
	Text       *profileText
	Editor     *profileEditor
	Entries    *profileEntriesView
	Experience *profileExperience
	CV         *profileCVView

	// Edit is the address of this page as an editor, or "" when it cannot be edited.
	Edit, EditLabel string
	Warning         string
	// Origin is the file the part is in.
	Origin string
	// Saved is the Undo for the change just made to the page as a whole, or nil.
	Saved *undoAction
	// OOB marks the page for the out-of-band swap a POST answers with.
	OOB bool
}

// Status is the id of the page's own status line.
func (p *profilePage) Status() string { return "status-" + p.ID }

// KeepsDrafts reports whether every form on the page carries its text across a redraw. The
// setup and evidence views hold back a live refresh while one is being filled in instead.
func (p *profilePage) KeepsDrafts() bool { return p.View == "" }

// profileText is a part read as Markdown.
type profileText struct {
	HTML        template.HTML
	Empty, Hint string
	Next        string // what to write after this
}

// profileEditor is a part being written: the Contact fields, or one part's Markdown.
type profileEditor struct {
	post
	Note   string
	Was    string
	Fields []field
	// Markdown draws the textarea, with Text in it, which may be empty.
	Markdown     bool
	Label, Text  string
	Placeholder  string
	Commit, Back string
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
	} else if page.Entries != nil {
		page.Entries.openFirst()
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

// profilePartsGroup is a group of the directory with this Profile's own parts in it.
type profilePartsGroup struct {
	Name  string
	Parts []profilePart
}

// groups are the directory's groups with this Profile's own sections and CVs added. A section
// the Profile does not have yet is listed, so it can be written here.
func (r *profileRead) groups(views bool) []profilePartsGroup {
	used, out := map[string]bool{}, []profilePartsGroup{}
	for _, group := range profileGroups {
		g := profilePartsGroup{Name: group.Name}
		for _, part := range group.Parts {
			if part.Heading != "" {
				at := slices.IndexFunc(r.keys, func(key string) bool {
					return key == part.Heading || part.Name != profileHeadingContact && profileShortHeading(key) == part.Name
				})
				if at < 0 && part.Name != profileHeadingContact && !r.headed() {
					continue
				}
				if at >= 0 {
					part.Heading = r.keys[at]
					used[part.Heading] = true
				}
			}
			if part.View == "" || views {
				g.Parts = append(g.Parts, part)
			}
		}
		switch group.Name {
		case groupOther:
			for _, key := range r.keys {
				if !used[key] {
					g.Parts = append(g.Parts, profilePart{Name: key, Heading: key})
				}
			}
		case groupCV:
			for _, cv := range r.CVs {
				if cv.Name != generalCV {
					g.Parts = append(g.Parts, profilePart{Name: cv.FileName(), CV: cv.Name})
				}
			}
		}
		if len(g.Parts) > 0 {
			out = append(out, g)
		}
	}
	return out
}

// profilePartOf is the part an address chooses, or Contact when it names none.
func profilePartOf(groups []profilePartsGroup, v url.Values) profilePart {
	param, value := "", ""
	for _, p := range []string{paramView, profileCVParam, profileFileParam, profileSectionParam} {
		if value = v.Get(p); value != "" {
			param = p
			break
		}
	}
	for _, g := range groups {
		for _, part := range g.Parts {
			if p, is := part.address(); p == param && is == value {
				return part
			}
		}
	}
	return profileGroups[0].Parts[0]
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

// value is what the directory says under a part that needs something done, or "".
func (r *profileRead) value(p profilePart) string {
	switch {
	case p.View != "":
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
	groups := read.groups(a.workspace.Imported())
	part := profilePartOf(groups, v)
	page := &profilePage{ID: part.id(), Title: part.Name, View: part.View, Nav: deskNav{Label: "Profile pages", Current: part.Name}}
	for _, g := range groups {
		group := deskGroup{Name: g.Name}
		for _, p := range g.Parts {
			group.Links = append(group.Links, deskLink{Name: p.Name, Value: read.value(p), Href: a.profileHref(p), Current: p == part})
		}
		page.Nav.Groups = append(page.Nav.Groups, group)
	}
	editing := v.Get(profileEditParam) != ""
	switch {
	case part.View != "":
		return page, a.loadProfileView(page)
	case part.CV != "":
		a.profileCVPage(page, part, read)
	case part.File != "":
		a.profileFilePage(page, part, editing)
	case part.Name == profileHeadingContact:
		a.profileContactPage(page, part, read, editing)
	default:
		a.profileSectionPage(page, part, read, editing)
	}
	return page, nil
}

// profileSectionPage is one `##` section: its entries in their boxes, its text, or its editor.
func (a *app) profileSectionPage(page *profilePage, part profilePart, read *profileRead, editing bool) {
	page.Origin = profilePath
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
	if part.Heading == profileHeadingExperience || part.Heading == profileHeadingTotals || part.Heading == profileHeadingSummary {
		page.Experience = a.profileExperience(part, read)
	}
	if kind, ok := store.ProfileEntryKindOf(part.Heading); ok && read.headed() {
		page.EditLabel = "Edit as text"
		page.Entries = a.profileEntriesPage(page.ID, part, store.ParseProfileEntries(kind, read.rawText(at)), hint)
		return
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
func (p *profilePage) editor(a *app, part profilePart, e profileEditor) {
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
	switch {
	case undo == nil || undo.Setting == "" || p.Editor != nil:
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
		for _, part := range group.Parts {
			if part.Heading == h {
				return part.Name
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
