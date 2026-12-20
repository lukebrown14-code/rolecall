package screens

import (
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/doctor"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// The Profile screen (DESIGN.md, "Secondary workspaces"; docs/reference/spec.md, "Profile screen"):
// the desk frame with a directory of the `##` sections of profile/master-profile.md, the
// other Profile files and the CVs; the chosen one rendered with the shared Markdown
// renderer; and the general CV's attachment controls in the rail. It is the one screen
// that writes profile/master-profile.md, the Contact table or one section at a time, and,
// as whole files from a built-in editor, profile/projects.md, profile/writing-preferences.md
// and profile/phrasing-bank.md. It writes no other Profile file, and no CV.
//
// The watcher covers jobs/ only, so this page does not refresh by itself: Refresh re-reads
// the Workspace and reloads the page. A write answers with the part it changed out of band.

const (
	profileSectionFormPath = "/profile/section"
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
	profileWas          = "was"
)

// The kinds a Profile selection is, as profileSelectionOf reads it.
const (
	profileKindContact = "contact"
	profileKindSection = "section"
	profileKindFile    = "file"
	profileKindCV      = "cv"
)

// profileHeadingContact is the Contact section's heading, and profileContactName its
// required Name field.
const (
	profileHeadingContact = "Contact"
	profileContactName    = "Name"
)

// profileEditNote is the quiet line under an edit form's title: documents are written from
// the Profile, so one already built may no longer match it.
const profileEditNote = "Documents already built may no longer match the Profile."

// profileGone is a selection or a file that has gone since the page was drawn.
const profileGone = "That part of the Profile is no longer there. Refresh the page and choose it again."

// profileShortHeadings are the directory names of the template's long headings; the
// content pane keeps the heading as written.
var profileShortHeadings = map[string]string{
	"Key Skills keyword pool":      "Key Skills",
	"Facts that are NOT available": "Never claim",
}

// profilePage is what the Profile frame draws.
type profilePage struct {
	Onboarding store.Onboarding
	View       string
	Records    []profileRecord
	// Error is a Profile that could not be read: the page says so alone.
	Error *errorState
	// Missing is a Workspace with no master-profile.md: the empty state.
	Missing *emptyState

	// Views, Sections, Files and CVs are the directory.
	Views    []profileEntry
	Sections []profileEntry
	Files    []profileEntry
	CVs      []profileEntry

	// Chosen is the content pane.
	Chosen profileChosen
	// Rail is the general CV's attachment controls.
	Rail profileRail
	// OOB marks the page for the out-of-band swap a POST answers with.
	OOB bool
}

// CurrentDestination is the selected entry shown in the narrow directory summary.
func (p *profilePage) CurrentDestination() string {
	for _, group := range [][]profileEntry{p.Views, p.Sections, p.Files, p.CVs} {
		for _, entry := range group {
			if entry.Current {
				return entry.Name
			}
		}
	}
	return ""
}

// profileEntry is one directory link: a section, another Profile file or a CV.
type profileEntry struct {
	Name, Href string
	Current    bool
	Count      int
	Kind       string // entries, rows, bullets or items; "" for no count
	Mark       string // Contact's ✓/○, or a CV's PDF mark
	MarkLabel  string
	Warn       bool
}

// profileChosen is the content pane's selection.
type profileChosen struct {
	Name string // the title, as written for a section
	HTML template.HTML
	Edit string // the GET address of the edit form, "" when the selection is read-only
	// EditLabel is the Edit button's word: "Create" for a file that is not there yet.
	EditLabel string
	Origin    string // the file the selection is in
	Warning   string // Contact completeness, when a required field is missing
	Empty     string // what an empty selection says
	Hint      string // a starter file's how-to for an empty section
	Guide     *profileGuide
	PDF       *fileLink
}

// profileGuide is what a Profile with only a Contact still needs: each expected section
// and how to fill it by hand.
type profileGuide struct {
	Intro   string
	Entries []store.ProfileGuideEntry
}

// profileRail is the rail's attachments panel: the general CV's one file.
type profileRail struct {
	Upload   string
	Attached *fileLink
	Remove   string
	Accept   string
	MaxBytes int
}

// profileAnswer is a POST's success: the refreshed content and rail, out of band, and the
// message.
type profileAnswer struct {
	Page     *profilePage
	Feedback feedback
}

// profileRoutes registers the Profile screen: its page, the Contact and section edit forms,
// the file editor, and the general CV's attachment controls.
func (a *app) profileRoutes(r router, t *template.Template) {
	r.post(onboardingImportPath, a.onboard(t))
	r.post("/profile/onboarding", a.onboard(t))
	r.post("/profile/history", a.changeProfileRecord(t))
	r.get(profileScreen.Path, func(w http.ResponseWriter, q *http.Request) { a.profilePageHandler(w, q, t) })
	r.get(profileSectionFormPath, a.profileSectionForm(t))
	r.post(profileSectionFormPath, a.saveProfileSection(t))
	r.get(profileFileFormPath, a.profileFileForm(t))
	r.post(profileFileFormPath, a.saveProfileFile(t))
	r.get(profileContactFormPath, a.profileContactForm(t))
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
	a.render(w, t, profileScreen, page)
}

// profileSelection is what the URL chooses.
type profileSelection struct {
	kind  string // contact, section, file or cv
	index int
	name  string
}

// profileSelectionOf reads the selection from a query or a form.
func profileSelectionOf(v url.Values) profileSelection {
	switch {
	case v.Get(profileCVParam) != "":
		return profileSelection{kind: profileKindCV, name: v.Get(profileCVParam)}
	case v.Get(profileFileParam) != "":
		return profileSelection{kind: profileKindFile, name: v.Get(profileFileParam)}
	case v.Get(profileSectionParam) != "":
		if n, ok := profileSectionIndex(v.Get(profileSectionParam)); ok {
			return profileSelection{kind: profileKindSection, index: n}
		}
	}
	return profileSelection{kind: profileKindContact}
}

// profilePageFor builds the page for one selection. Nothing here is cached: the Workspace
// is read afresh, so Refresh always shows the file as it is now.
func (a *app) profilePageFor(v url.Values) (*profilePage, error) {
	prof, err := a.workspace.Profile()
	if err != nil {
		return &profilePage{Error: &errorState{Heading: "Profile could not be read", Problem: a.problem(err), File: profilePath, Rescan: true}}, nil
	}
	page := &profilePage{Rail: a.profileRail()}
	if err := a.loadProfileHistory(page, v.Get(paramView)); err != nil {
		return nil, err
	}
	if !prof.Exists {
		page.Missing = &emptyState{
			Heading: "No Profile yet",
			Text:    "Add your name and email to start your Profile. You can add professional details later.",
			Primary: &emptyAction{Label: "Add contact details", Get: a.path(profileContactFormPath)},
			Actions: []link{{Label: "How to connect your AI client", Href: doctor.MCPDocsURL}},
		}
		return page, nil
	}

	sections := prof.Sections
	contactIndex := -1
	for i, s := range sections {
		if s.Heading == profileHeadingContact {
			contactIndex = i
			break
		}
	}
	sel := profileSelectionOf(v)
	file, cv := profileFileNamed(prof.Files, sel.name), profileCVNamed(prof.CVs, sel.name)
	editableFiles := store.EditableProfileFiles()
	switch {
	case page.View != "":
		sel = profileSelection{}
	case sel.kind == profileKindFile && file != nil:
		page.Chosen = a.profileFileChosen(*file)
	case sel.kind == profileKindFile && slices.Contains(editableFiles, sel.name):
		page.Chosen = a.profileMissingFileChosen(sel.name)
	case sel.kind == profileKindCV && cv != nil:
		page.Chosen = a.profileCVChosen(*cv)
	case sel.kind == profileKindSection && sel.index < len(sections) && sel.index != contactIndex:
		page.Chosen = a.profileSectionChosen(sel.index, sections[sel.index])
	default:
		sel = profileSelection{kind: profileKindContact}
		page.Chosen = a.profileContactChosen(sections, contactIndex, prof)
	}

	page.Sections = append(page.Sections, a.profileContactEntry(prof, sel.kind == profileKindContact))
	for i, s := range sections {
		if i == contactIndex {
			continue
		}
		page.Sections = append(page.Sections, a.profileSectionEntry(i, s, sel))
	}
	for _, name := range editableFiles {
		e := profileEntry{Name: name, Href: a.profilePick(profileFileParam, name), Current: sel.kind == profileKindFile && sel.name == name}
		if profileFileNamed(prof.Files, name) == nil {
			e.Mark, e.MarkLabel = "○", "Not created yet"
		}
		page.Files = append(page.Files, e)
	}
	for _, cv := range prof.CVs {
		mark, label, warn := cvMark(cv)
		page.CVs = append(page.CVs, profileEntry{Name: cv.FileName(), Href: a.profilePick(profileCVParam, cv.Name),
			Current: sel.kind == profileKindCV && sel.name == cv.Name, Mark: mark, MarkLabel: label, Warn: warn})
	}
	return page, nil
}

// profileContactEntry is the Contact row, always first: ✓ when Name and Email are both
// there, ○ with the reason in the content pane when either is missing.
func (a *app) profileContactEntry(prof store.Profile, current bool) profileEntry {
	e := profileEntry{Name: profileHeadingContact, Href: a.path(profileScreen.Path), Current: current}
	if len(prof.Missing) == 0 {
		e.Mark, e.MarkLabel = "✓", "Complete"
	} else {
		e.Mark, e.MarkLabel, e.Warn = "○", "Missing "+strings.Join(prof.Missing, ", "), true
	}
	return e
}

// profileSectionEntry is one `##` section's directory row: its short name and its count.
func (a *app) profileSectionEntry(index int, s store.ProfileSection, sel profileSelection) profileEntry {
	return profileEntry{
		Name: profileShortHeading(s.Heading), Href: a.profilePick(profileSectionParam, strconv.Itoa(index)),
		Current: sel.kind == profileKindSection && sel.index == index, Count: s.Count, Kind: s.Kind,
		MarkLabel: profileUnit(s.Count, s.Kind),
	}
}

// profileUnits are the words a directory count counts, as the store names them, with their
// singular.
var profileUnits = map[string]string{"entries": "entry", "rows": "row", "bullets": "bullet", "items": "item"}

// profileUnit is the word a directory count counts, for the accessible name alone: the
// count reads as "2" and this adds " entries". "" when the section has no count.
func profileUnit(count int, kind string) string {
	if count == 1 {
		if one, ok := profileUnits[kind]; ok {
			return one
		}
	}
	return kind
}

// profileContactChosen is the Contact content: its table, or what is missing. A Contact
// with no fields says so rather than drawing an empty table, and a Profile with only a
// Contact lists the sections it still needs.
func (a *app) profileContactChosen(sections []store.ProfileSection, index int, prof store.Profile) profileChosen {
	c := profileChosen{Name: profileHeadingContact, Edit: a.path(profileContactFormPath),
		Origin: profilePath, Empty: "No Contact details yet. Use Edit to fill them in."}
	if index >= 0 && index < len(sections) && len(prof.Contact) > 0 {
		c.HTML = proseOf(sections[index].Body)
	}
	if len(prof.Missing) > 0 {
		c.Warning = profileContactWarning(prof.Missing)
	}
	c.Guide = profileGuideFor(sections, index)
	return c
}

// profileGuideFor is the guide for a Profile whose only content is its Contact, or nil once
// another section has any. A section the file lacks is listed with how to write it; a
// starter file already holds every heading, so each section's own page says how.
func profileGuideFor(sections []store.ProfileSection, contact int) *profileGuide {
	have := map[string]bool{}
	for i, s := range sections {
		if i != contact && strings.TrimSpace(s.Body) != "" {
			return nil
		}
		have[s.Heading] = true
	}
	g := &profileGuide{Intro: "The rest of your Profile: select each section in the list to see what goes in it."}
	for _, e := range store.ProfileGuide {
		if !have[e.Heading] {
			g.Entries = append(g.Entries, e)
		}
	}
	if len(g.Entries) > 0 {
		g.Intro = "The rest of your Profile: ask your AI client to write it, or add these sections to " + profilePath + ", each under its own ## heading."
	}
	return g
}

// proseOf is Markdown as a page shows it, or nothing when there is none to show: a
// section holding only whitespace draws no empty wrapper, so its empty text can show.
func proseOf(body string) template.HTML {
	if strings.TrimSpace(body) == "" {
		return ""
	}
	return prose([]byte(body))
}

// profileSectionChosen is one `##` section's content, with the heading as written. A
// starter file's how-to comment is the hint of an empty section.
func (a *app) profileSectionChosen(index int, s store.ProfileSection) profileChosen {
	return profileChosen{Name: s.Heading, HTML: proseOf(s.Body),
		Edit:   a.profileHref(profileSectionFormPath, profileSectionParam, strconv.Itoa(index)),
		Origin: profilePath, Empty: profileEmptyHint, Hint: s.Hint}
}

// profileFileChosen is another Profile file's content, with its editor.
func (a *app) profileFileChosen(f store.ProfileFile) profileChosen {
	return profileChosen{Name: f.Name, HTML: proseOf(f.Body), Origin: f.Path, Empty: profileEmptyHint,
		Edit: a.profileHref(profileFileFormPath, profileFileParam, f.Name)}
}

// profileMissingFileChosen is a Profile file that is not there yet, which the editor can make.
func (a *app) profileMissingFileChosen(name string) profileChosen {
	return profileChosen{Name: name, Origin: profileDir + name, EditLabel: "Create",
		Empty: "This file is not there yet. Use Create to write it.",
		Edit:  a.profileHref(profileFileFormPath, profileFileParam, name)}
}

// profileCVChosen is one CV's content, with its built PDF to download.
func (a *app) profileCVChosen(cv store.CV) profileChosen {
	c := profileChosen{Name: cv.FileName(), HTML: proseOf(cv.Body), Origin: cv.Path,
		Empty: "Nothing here yet. Ask your AI client to write this CV."}
	if cv.PDF != "" {
		c.PDF = &fileLink{Name: cv.PDF, Download: a.profileHref(profileCVDownloadPath, "kind", kindPDF, profileCVParam, cv.Name)}
	}
	return c
}

// profileEmptyHint is an empty section or Profile file.
const profileEmptyHint = "Nothing here yet. Use Edit to write it."

// profileContactWarning names the required Contact fields that are missing, so the Owner
// can fix them before a build fails.
func profileContactWarning(missing []string) string {
	switch len(missing) {
	case 0:
		return ""
	case 1:
		return "Contact is missing " + missing[0] + ". Builds will fail until it is added."
	}
	return "Contact is missing " + strings.Join(missing, " and ") + ". Builds will fail until they are added."
}

// profileRail reads the general CV's attachment controls.
func (a *app) profileRail() profileRail {
	rail := profileRail{Upload: a.profileHref(profileCVAttachPath), Accept: strings.Join(store.AttachedTypes, ","), MaxBytes: store.MaxAttachedSize}
	held, err := a.workspace.Attached(store.CVSlot())
	if err != nil || held == nil {
		return rail
	}
	link := fileLink{Name: held.Name, Download: a.profileHref(profileCVDownloadPath, "kind", kindAttached)}
	if readable(held.Name) {
		link.Read = a.profileHref(profileCVReadPath, "kind", kindAttached)
	}
	rail.Upload = a.profileHref(profileCVAttachPath, profileWas, held.Version())
	rail.Remove = a.profileHref(profileCVRemovePath, profileWas, held.Version())
	rail.Attached = &link
	return rail
}

// profilePick is a directory link: the Profile screen with one thing chosen.
func (a *app) profilePick(param, value string) string {
	return a.profileHref(profileScreen.Path, param, value)
}

// profileHref builds an address under this run's path with query values.
func (a *app) profileHref(path string, more ...string) string {
	q := url.Values{}
	for i := 0; i+1 < len(more); i += 2 {
		q.Set(more[i], more[i+1])
	}
	if len(q) == 0 {
		return a.path(path)
	}
	return a.path(path) + "?" + q.Encode()
}

// profileShortHeading is a section's directory name: without a trailing "(…)" aside, and
// shortened where the template's heading is long.
func profileShortHeading(h string) string {
	if i := strings.LastIndex(h, " ("); i > 0 && strings.HasSuffix(h, ")") {
		h = h[:i]
	}
	if s, ok := profileShortHeadings[h]; ok {
		return s
	}
	return h
}

// cvMark is a CV's directory mark: ✓ built and current, ⚠ built before the last edit, ○ not
// built.
func cvMark(cv store.CV) (mark, label string, warn bool) {
	switch {
	case cv.PDF == "":
		return "○", "No PDF built", true
	case cv.Stale:
		return "⚠", "PDF older than " + cv.FileName(), true
	}
	return "✓", "PDF built", false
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

// profileSectionIndex reads a section index, false when it is not a number.
func profileSectionIndex(s string) (int, bool) {
	n, err := strconv.Atoi(s)
	if err != nil || n < 0 {
		return 0, false
	}
	return n, true
}

// answerProfile writes a successful write: the refreshed content and rail out of band, so
// the dialog closes and the part the write changed is shown, then the message.
func (a *app) answerProfile(w http.ResponseWriter, t *template.Template, sel url.Values, fb feedback) {
	page, err := a.profilePageFor(sel)
	if err != nil {
		draw(w, t, "feedback", feedback{Message: fb.Message, Undo: fb.Undo})
		return
	}
	page.OOB = true
	draw(w, t, "profile-answer", profileAnswer{Page: page, Feedback: fb})
}

// profilePath is the master profile file the Profile screen names, and profileDir the
// folder the other Profile files are in.
const (
	profilePath = "profile/master-profile.md"
	profileDir  = "profile/"
)
