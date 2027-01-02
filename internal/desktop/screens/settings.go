package screens

import (
	"cmp"
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	configfile "github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// Settings is a directory of pages with the current value under each name, and one page of
// settings changed in place (docs/reference/spec.md, "Settings"). Each page builds its own
// settings; the controls they are made of are in settings_controls.go.

// The pages, as their addresses name them.
const (
	pageJobSearch  = "job-search"
	pageJobBoards  = "job-boards"
	pageLimits     = "listing-limits"
	pageTracks     = "tracks"
	pageDocuments  = "documents"
	pageGuardrails = "ai-guardrails"
	pageConnectAI  = "connect-ai-client"
	pageAppearance = "appearance"
	pageReminders  = "reminders"
	pageFiles      = "folders-and-editor"
	pageBackup     = "backup-and-export"
	pageWhatsNew   = "whats-new"
	pageAboutAI    = "about-your-ai"
)

// settingsPageSpec is one page of the directory: how it is named, what it says at the top,
// the value the directory shows for it, and how its settings are built.
type settingsPageSpec struct {
	Slug, Name, Intro string
	// Machine marks a page kept in config.toml rather than in the Workspace.
	Machine bool
	Value   func(*app, *settingsRead) string
	Build   func(*app, *settingsPage, *settingsRead) error
}

// settingsSection is one group of the directory. AI marks the one that only matters to an
// Owner who uses an AI client: it folds away while none has connected.
type settingsSection struct {
	Name  string
	AI    bool
	Pages []settingsPageSpec
}

// groupAI is the group Settings and Profile both end with.
const groupAI = "What your AI uses"

var settingsSections = []settingsSection{
	{Name: "Your job search", Pages: []settingsPageSpec{
		{Slug: pageTracks, Name: "Tracks", Intro: "A Track groups similar roles. Each one can search differently.", Value: (*app).tracksValue, Build: (*app).tracksPage},
		{Slug: pageReminders, Name: "Reminders", Machine: true, Intro: "When Rolecall reminds you on this computer.", Value: (*app).remindersValue, Build: (*app).remindersPage},
	}},
	{Name: "This computer", Pages: []settingsPageSpec{
		{Slug: pageAppearance, Name: "Appearance", Machine: true, Value: (*app).appearanceValue, Build: (*app).appearancePage},
		{Slug: pageFiles, Name: "Folders and editor", Machine: true, Value: (*app).filesValue, Build: (*app).filesPage},
		{Slug: pageBackup, Name: "Backup and export", Value: func(*app, *settingsRead) string { return "Back up, restore, export" }, Build: (*app).backupPage},
		{Slug: pageWhatsNew, Name: "Updates", Machine: true, Value: (*app).whatsNewValue, Build: (*app).whatsNewPage},
	}},
	{Name: groupAI, AI: true, Pages: []settingsPageSpec{
		{Slug: pageAboutAI, Name: "About your AI", Value: func(*app, *settingsRead) string { return "What it can read" }, Build: (*app).aboutAIPage,
			Intro: "Rolecall has no AI of its own. You can connect one you already use, such as Claude or Codex, to find jobs, judge your fit and write documents."},
		{Slug: pageConnectAI, Name: "Connect your AI", Value: (*app).connectAIValue,
			Intro: "Optional. Rolecall works fully without one. An AI client can save Leads, assess Fit and write documents."},
		{Slug: pageGuardrails, Name: "What it may change", Value: (*app).guardrailsValue, Build: (*app).guardrailsPage,
			Intro: "What your AI client may change. Block refuses it. Ask each time has the client ask you first. Allow lets it go ahead. Saving Leads and writing documents always goes ahead."},
		{Slug: pageJobSearch, Name: "Job search", Value: (*app).jobSearchValue, Build: (*app).jobSearchPage,
			Intro: "Used when your AI client, or a sweep, looks for roles. It never hides what you have already saved."},
		{Slug: pageJobBoards, Name: "Job boards", Intro: "Where roles are looked for. Turning one off keeps what you already saved from it.", Value: (*app).jobBoardsValue, Build: (*app).jobBoardsPage},
		{Slug: pageLimits, Name: "Ads to skip", Intro: "Which ads your AI client leaves out when it searches. Roles you already have stay.", Value: (*app).limitsValue, Build: (*app).limitsPage},
		{Slug: pageDocuments, Name: "Document limits", Intro: "Rolecall warns you when a document it builds goes outside these limits.", Value: (*app).documentsValue, Build: (*app).documentsPage},
	}},
}

// settingsSpec is the page a slug names, or the first when it names none.
func settingsSpec(slug string) settingsPageSpec {
	for _, section := range settingsSections {
		for _, spec := range section.Pages {
			if spec.Slug == slug {
				return spec
			}
		}
	}
	return settingsSections[0].Pages[0]
}

// settingsView is which part of Settings is open: a page and, on Tracks, one Track.
type settingsView struct{ Page, Track, SourceHow, SourceKind, Client string }

const paramClient = "client"

// settingsHref is a view's address.
func (a *app) settingsHref(v settingsView) string {
	if v.Track != "" {
		return a.addressOf(settingsScreen.Path, paramPage, v.Page, paramTrack, v.Track)
	}
	return a.addressOf(settingsScreen.Path, paramPage, v.Page)
}

// settingsViewOf reads a view from an address.
func settingsViewOf(q url.Values) settingsView {
	return settingsView{Page: q.Get(paramPage), Track: q.Get(paramTrack), SourceHow: q.Get(paramSourceHow), SourceKind: q.Get(paramSourceKind), Client: q.Get(paramClient)}
}

// settingsRead is everything a draw of Settings reads, read once so that the directory and
// the page agree.
type settingsRead struct {
	ws     store.WorkspaceSettings
	prefs  store.SearchPreferences
	paused map[string]bool
	// guardrails is the mode in force for each AI guardrail.
	guardrails map[store.Guardrail]store.GuardrailMode
	cfg        configfile.Config
	cfgErr     error
}

// settingsPage is what the Settings frame draws.
type settingsPage struct {
	View          settingsView
	Title, Intro  string
	Back          *link
	Nav           deskNav
	Settings      []setting
	SourceFilters *sourceFilters
	ConnectAI     *connectAIView
	AboutAI       []aiReads
	// Connected reports that an AI client has used this Workspace.
	Connected bool
	Updates   *updateView
	// Releases is the Updates page, with the notes of this version and earlier ones.
	Releases     bool
	ReleaseNotes []releaseNote
	// Empty says what a page with nothing in it holds and how to add the first, or "".
	Empty string
	// Add is the button under the settings that adds one more, or nil.
	Add *rowAction
	// Saved says where the page's settings are kept, for anyone who wants to know.
	Saved savedIn
	// These fields are set on Backup and export.
	OfferMigration bool
	// FirstOpenBackup is the backup taken before the first open, or nil.
	FirstOpenBackup *store.FirstOpen
	// PrivacyNotes say who else can read the Workspace.
	PrivacyNotes []string
	BackupPaths  map[string]backupPathField
	ExportURL    string
	// Error is settings this build cannot use, with every write blocked.
	Error *errorState
	// OOB marks the page for the out-of-band swap a POST answers with.
	OOB bool
}

type savedIn struct{ Text, Path string }

// deskNav is a workspace's directory: its groups of links, and the current one's name for
// the narrow window's closed menu.
type deskNav struct {
	Label, Current string
	Groups         []deskGroup
}

// deskGroup is a group of the directory. One with a Note folds away, and starts Open or not.
type deskGroup struct {
	Name, Note string
	Open       bool
	Links      []deskLink
}

// foldAI folds the group that only an AI client uses, unless one has connected or a page of
// it is open. skip is what the note says to an Owner who does without one.
func (g *deskGroup) foldAI(connected bool, skip string) {
	g.Note = "Not in use. Skip it"
	if connected {
		g.Note = skip
	}
	g.Open = connected || slices.ContainsFunc(g.Links, func(l deskLink) bool { return l.Current })
}

type deskLink struct {
	Name, Value, Href string
	Current           bool
}

// rowAction is one local button on a row: a dialog it opens (Get), a page it goes to (Link)
// or a change it posts (Post), with the row's identity carried as a hidden field. Indicator
// names an element htmx marks while the request runs, with Progress the words it shows.
type rowAction struct {
	Label, Href    string
	AccessibleName string
	Post, Link     bool
	Quiet          bool // a text link rather than a button
	Field, Value   string
	Indicator      string
	Progress       string
}

// ID is a stable id, so the keyboard keeps its place when the page is redrawn.
func (r rowAction) ID() string { return cssID(r.Label + r.Href + r.Value) }

// settingsForm is one dialog form, for adding or editing something with several fields.
// Hidden carries its identity and the revision the form read. Actions holds the refusal, if
// any; Conflict says the settings changed under the form.
type settingsForm struct {
	Title    string
	Action   string
	Fields   []field
	Selects  []selectBox
	Hidden   []hiddenField
	Actions  dialogActions
	Conflict string
	// Note is a quiet line under the title, for a dialog that must say something before it
	// commits, such as a Track rename's affected count.
	Note string
}

// hiddenField is a form value the Owner never sees.
type hiddenField struct{ Name, Value string }

// settingsAnswer is a POST's successful reply: the redrawn page when Settings is open,
// and the message.
type settingsAnswer struct {
	Page     *settingsPage
	Feedback feedback
}

// settingsPageHandler serves GET /settings, one page at a time.
func (a *app) settingsPageHandler(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		page, err := a.buildSettings(settingsViewOf(r.URL.Query()))
		if err != nil {
			http.Error(w, cannotDraw, http.StatusInternalServerError)
			return
		}
		if r.Header.Get(htmxRequestHeader) != "" {
			// A live refresh keeps the note beside what was just saved; a fresh visit has
			// nothing just saved.
			page.markSaved(a.undoLog.current())
		}
		a.render(w, t, settingsScreen, page)
	}
}

const htmxRequestHeader = "HX-Request"

// buildSettings reads the settings and builds one view. A page the directory does not name
// falls back to the first.
func (a *app) buildSettings(view settingsView) (*settingsPage, error) {
	read, err := a.readSettings()
	if err != nil {
		return nil, err
	}
	spec := settingsSpec(view.Page)
	view.Page = spec.Slug
	page := &settingsPage{View: view, Title: spec.Name, Intro: spec.Intro, Nav: a.settingsNav(read, spec), Connected: a.aiConnected()}
	switch {
	case spec.Slug == pageAboutAI:
		return page, spec.Build(a, page, read)
	case spec.Slug == pageConnectAI:
		page.ConnectAI, err = a.connectAIPage(view.Client, read)
		return page, err
	case spec.Slug == pageWhatsNew:
		page.Updates, page.Releases = a.updateView(), true
		return page, a.whatsNewPage(page, read)
	case spec.Machine:
		page.Saved = savedIn{"Kept on this computer. It does not move with your Workspace.", a.configFile()}
		if read.cfgErr != nil {
			page.Error = a.configProblem(read.cfgErr)
			return page, nil
		}
	case spec.Slug != pageBackup:
		page.Saved = savedIn{"Kept in your Workspace, so it moves with it.", a.workspace.Root()}
		if read.ws.Err != nil {
			page.Error = &errorState{
				Heading: configCouldNotReload,
				Problem: read.ws.Err.Error(),
				File:    read.ws.Path,
				Line:    read.ws.ErrLine,
				Edit:    a.settingsFileButton(editKindWorkspace, settingsFileName, read.ws.ErrLine),
			}
			return page, nil
		}
		if !a.workspace.Imported() {
			page.Error = &errorState{Heading: "Settings unavailable", Problem: "This Workspace is not imported yet, so its settings cannot be changed here.", File: a.workspace.Root()}
			return page, nil
		}
	}
	return page, spec.Build(a, page, read)
}

// readSettings reads the Workspace's settings and this computer's. Settings that cannot be
// used are reported on the pages that need them, so the others still open.
func (a *app) readSettings() (*settingsRead, error) {
	ws, _, err := a.workspace.SettingsRevision()
	if err != nil {
		return nil, err
	}
	read := &settingsRead{ws: ws}
	read.cfg, read.cfgErr = a.machineConfig()
	if ws.Err != nil || !a.workspace.Imported() {
		return read, nil
	}
	if read.prefs, err = a.workspace.SearchPreferences(""); err != nil {
		return nil, err
	}
	if read.guardrails, err = a.workspace.GuardrailModes(); err != nil {
		return nil, err
	}
	read.paused, err = a.workspace.PausedTracks()
	return read, err
}

// settingsNav is the directory, with each page's value in effect.
func (a *app) settingsNav(read *settingsRead, current settingsPageSpec) deskNav {
	nav := deskNav{Label: "Settings pages", Current: current.Name}
	for _, section := range settingsSections {
		group := deskGroup{Name: section.Name}
		for _, spec := range section.Pages {
			value := ""
			broken := read.ws.Err
			if spec.Machine {
				broken = read.cfgErr
			}
			if broken == nil {
				value = spec.Value(a, read)
			}
			group.Links = append(group.Links, deskLink{Name: spec.Name, Value: value,
				Href: a.settingsHref(settingsView{Page: spec.Slug}), Current: spec.Slug == current.Slug})
		}
		if section.AI {
			group.foldAI(a.aiConnected(), "Skip it if you do it all yourself")
		}
		nav.Groups = append(nav.Groups, group)
	}
	return nav
}

// markSaved puts the last change's Undo beside the setting it changed, when that is here.
func (p *settingsPage) markSaved(undo *undoAction) bool {
	return undo != nil && undo.Setting != "" && markSaved(p.Settings, undo)
}

func markSaved(settings []setting, undo *undoAction) bool {
	for i := range settings {
		if settings[i].ID == undo.Setting {
			settings[i].Saved = undo
			return true
		}
		if markSaved(settings[i].Inside, undo) {
			return true
		}
	}
	return false
}

// The Settings screen's shared words and field names.
const (
	fieldKey         = "key"
	fieldOld         = "old"
	unitDays         = "days"
	settingsFileName = "workspace.json"
	hiddenRevision   = "rev"
	fieldValue       = "value"
	fieldName        = "name"
	noSuchSource     = "There is no such job board."
	noSuchSetting    = "There is no such setting."
)

// yesNo is a Yes/No setting as it reads.
func yesNo(on bool) string {
	if on {
		return labelYes
	}
	return "No"
}

// settingsShown is the view of Settings the page that sent a request is showing, and whether
// it shows Settings at all. A request that does not say, as from a test, is taken as home.
func (a *app) settingsShown(r *http.Request, home settingsView) (settingsView, bool) {
	current := r.Header.Get("HX-Current-URL")
	if current == "" {
		return home, true
	}
	u, err := url.Parse(current)
	if err != nil || u.Path != a.path(settingsScreen.Path) {
		return settingsView{}, false
	}
	return settingsViewOf(u.Query()), true
}

// answerSettings writes a POST's success: Settings redrawn as an out-of-band swap when it is
// the page open, and the message.
func (a *app) answerSettings(w http.ResponseWriter, r *http.Request, t *template.Template, home settingsView, fb feedback) {
	answer := settingsAnswer{Feedback: fb}
	if view, ok := a.settingsShown(r, home); ok {
		page, err := a.buildSettings(view)
		if err != nil {
			draw(w, t, "feedback", feedback{Message: err.Error()})
			return
		}
		page.OOB = true
		answer.Page = page
		// A row that says "Saved. Undo" itself leaves the message only to be read out.
		answer.Feedback.Quiet = page.markSaved(fb.Undo)
	}
	draw(w, t, "settings-answer", answer)
}

// saved is a change to one setting: the row it belongs to, what to say, and how to take it
// back.
type saved struct {
	ID, Message, Undo string
	Back              func() error
}

// answerSaved records a setting's Undo and answers with it beside the setting.
func (a *app) answerSaved(w http.ResponseWriter, r *http.Request, t *template.Template, home settingsView, s saved) {
	// A change that changed nothing has no Back, and offers no Undo.
	var undo *undoAction
	if s.Back != nil {
		undo = a.undoLog.recordSetting(s.ID, s.Undo, s.Back)
	}
	a.answerSettings(w, r, t, home, feedback{Message: s.Message, Undo: undo})
}

// refuse says on a setting's own line why nothing was saved. The page is not redrawn, so
// what was typed stays, here and in every other field.
func refuse(w http.ResponseWriter, t *template.Template, id string, err error) {
	var field fieldError
	errors.As(err, &field)
	draw(w, t, "setting-refused", refusal{ID: id, Error: sentence(settingsError(err)), Field: field.Name})
}

// settingsError is what the Owner reads when a settings change is not made.
func settingsError(err error) string {
	if errors.Is(err, store.ErrWorkspaceChanged) {
		return "Your settings changed while this was saving. Try again."
	}
	return err.Error()
}

// fieldError is a refusal about one field of a form with several, which is then marked.
type fieldError struct{ Name, Problem string }

func (f fieldError) Error() string { return f.Problem }

// refuseOvertaken offers both values when the one drawn was changed by someone else.
func refuseOvertaken(w http.ResponseWriter, t *template.Template, p post, shown string, now ...string) {
	draw(w, t, "setting-refused", refusal{ID: cmp.Or(p.Row, p.ID), Form: "f-" + p.ID, Now: cmp.Or(shown, "empty"), Over: fingerprint(now...)})
}

// sentence turns an error, which starts in lower case, into something to read.
func sentence(text string) string {
	if text == "" {
		return text
	}
	return strings.ToUpper(text[:1]) + strings.TrimSuffix(text[1:], ".") + "."
}

// settingsRevision reads the revision a dialog form carries. A form without one (an old page)
// reads the file fresh, so it is never refused for a revision it never had.
func (a *app) settingsRevision(r *http.Request) (store.Revision, error) {
	rev := store.Revision(r.FormValue(hiddenRevision))
	if rev == "" {
		return a.workspace.WorkspaceRevision()
	}
	return rev, nil
}

// currentSettings are the settings to change, and a Store that writes only while they stand.
func (a *app) currentSettings() (store.WorkspaceSettings, *store.Store, error) {
	ws, rev, err := a.workspace.SettingsRevision()
	if err == nil {
		err = ws.Err
	}
	return ws, a.workspace.Expect(rev), err
}

// staleSetting is why a setting's Undo is refused.
const staleSetting = "That setting has changed since, or another setting now depends on it, so nothing was undone. Change it yourself if you want the old value."

// formError answers a request for settings that cannot be read, naming the file and line and
// never its contents.
func (a *app) formError(w http.ResponseWriter, t *template.Template, ioErr, parseErr error) {
	message := "Rolecall could not read your settings."
	if err := cmp.Or(ioErr, parseErr); err != nil {
		message = err.Error()
	}
	draw(w, t, "feedback", feedback{Message: message})
}

// undo is POST /undo?n=N: it takes back the last change when N names it, and says so. A
// button from before a newer change is refused, so it can never undo the wrong thing.
func (a *app) undo(t, settingsT *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		n, err := strconv.ParseUint(r.FormValue("n"), 10, 64)
		if err != nil {
			draw(w, t, "feedback", feedback{Message: "That Undo button is not one rolecall drew."})
			return
		}
		before := a.rootClass()
		label, about, err := a.undoLog.run(n)
		restyled := a.rootClass() != before
		if restyled {
			a.sendAppearance(w)
		}
		// The button in the spine goes once there is nothing left to undo.
		spent := func() {
			if a.undoLog.current() == nil {
				draw(w, t, "undo-clear", nil)
			}
		}
		if err != nil {
			draw(w, t, "feedback", feedback{Message: err.Error()})
			spent()
			return
		}
		a.dropSnapshot(cmp.Or(about.moved, about.followedUp))
		fb := feedback{Message: "Undone · " + label, Where: a.undoneTo(r, about.moved)}
		// Today puts the row back as it was.
		if id := cmp.Or(about.moved, about.followedUp, about.edited); id != "" {
			view := a.viewing(r)
			if a.takenBack(view, id) {
				a.answerChange(w, t, view, fb)
				spent()
				return
			}
		}
		// A restored list above uses answerChange's refresh policy. Other
		// undos need this page and the other tabs to re-read their views.
		a.hub.broadcast(fullRefresh)
		if view, ok := a.settingsShown(r, settingsView{}); ok && r.Header.Get("HX-Current-URL") != "" {
			a.answerSettings(w, r, settingsT, view, fb)
		} else {
			draw(w, t, "feedback", fb)
		}
		spent()
	}
}
