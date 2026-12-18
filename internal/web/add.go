package web

import (
	"context"
	"crypto/rand"
	"html/template"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	core "github.com/lukebrown14-code/rolecall/internal/app"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// The Add dialog (W7): internal/app's Add fields, laid out as DESIGN.md shows, a URL fetch
// through internal/app's Go fetcher, a Likely duplicate warning, and a create through
// internal/store. It is drawn beside the queue's filter as the "queue-add" block
// (templates/list.html) and opened from Stats too. The whole form is untrusted: every ad
// and every typed value is escaped by html/template.

const (
	// addPath serves the dialog's form; statsAddHref (stats.go) already points here.
	addPath = "/leads/add"
	// addFetchPath fetches the ad at the form's URL. It is a token-checked POST like every
	// other change, so it passes security.go's Origin and page-token checks.
	addFetchPath = "/leads/add/fetch"
	// addClosesPath answers the Closes field as it is typed with the date it reads, as
	// Edit's does (editWhenPath).
	addClosesPath = "/leads/add/closes"

	// adField is the job-description textarea: the fetched or pasted ad, which becomes
	// jd.md.
	adField = "jd"

	// The form's hidden and answer fields.
	addNonce    = "nonce"
	addFrom     = "from"
	addOverride = "override"

	// addFieldPrefix keeps the dialog's ids apart from the page's own (the queue already
	// has "track", "view" and "sort").
	addFieldPrefix = "add-"

	// addFetchLimit bounds one fetch, so a slow site cannot hold the request. The request's
	// own context also ends it the moment the Owner goes away.
	addFetchLimit = 45 * time.Second

	// addSubmitsKept is how many one-shot form tokens are remembered; past it the oldest
	// are forgotten, which at worst lets a very old double submit through again.
	addSubmitsKept = 64
)

// addKeys are the Add form's internal/app fields, the keys its answers are read by.
var addKeys = []core.FieldKey{core.KeyURL, core.KeyTitle, core.KeyCompany, core.KeyTrack, core.KeyCloses, core.KeyFit,
	core.KeyLocation, core.KeyWorkArrangement, core.KeyResumeOnly}

// addView is what templates/add.html draws: the form, and what the last fetch or save said.
type addView struct {
	Action, Fetch string
	Nonce, From   string
	URL           addText
	Top           []field   // Company and Role title
	Role          []addPart // Track, Fit, Closing date, Location and Work arrangement, in the design's order
	ResumeOnly    addCheck
	Ad            field
	AdOpen        bool
	FetchErr      string
	Signals       []string
	Warning       *addWarning
	// Draft is set on every redraw that holds the Owner's text (a refusal, a duplicate
	// warning, a fetch): the typed values come back as the form's defaults, so the browser
	// cannot tell they were typed, and Escape and Cancel must still ask first.
	Draft   bool
	Actions dialogActions
}

// addText is a text input the shared "field" part cannot draw: one that takes the focus
// when the dialog opens (the URL) or answers as it is typed (Closes, with the date it
// reads).
type addText struct {
	field
	Focus bool
	// EchoHref is where the typed date is read back from; Echoed is what it said for the
	// value drawn. Both empty for a field with no echo.
	EchoHref, Echoed string
}

// addCheck is a tick box: Resume only, whose unticked state the browser sends as nothing.
type addCheck struct {
	ID, Name, Label string
	Checked         bool
}

// addPart is one control of the role fieldset: a field, a text input or a select, never
// more than one.
type addPart struct {
	Field  *field
	Text   *addText
	Select *selectBox
}

// addWarning is a Likely duplicate: the saved Applications that look like this one, and the
// way to add it anyway.
type addWarning struct {
	Intro string
	Links []link
}

// addInput is what a draw of the form carries back: everything the Owner typed, the ad, and
// why the last try was refused.
type addInput struct {
	// typed holds the form's answers; nil on the first draw, so internal/app's defaults
	// (the first Track) stand.
	typed    map[core.FieldKey]string
	errs     map[core.FieldKey]string
	ad       string
	dialog   string
	fetchErr string
	signals  []string
	warning  *addWarning
}

// addAnswer is a successful write: feedback always, and the Leads list re-drawn with the
// new Lead selected when the dialog was opened from Leads. From any other screen the
// feedback links to the Lead on Leads instead (Open, Href).
type addAnswer struct {
	Selection *page
	Feedback  feedback
	Open      *link
}

// addRoutes registers the Add dialog: its form (GET), its fetch (POST) and its create
// (POST). Templates are embedded, so a failure to parse is a bug.
func (a *app) addRoutes(r router) {
	t := a.listTemplates()
	submits := &addSubmits{}
	r.get(addPath, func(w http.ResponseWriter, req *http.Request) {
		draw(w, t, "add-lead", a.buildAddView(addInput{}, rand.Text(), a.addOrigin(req.Header.Get("HX-Current-URL"))))
	})
	r.get(addClosesPath, a.addCloses)
	r.post(addFetchPath, func(w http.ResponseWriter, req *http.Request) { a.fetchAdd(w, req, t) })
	r.post(addPath, func(w http.ResponseWriter, req *http.Request) { a.createAdd(w, req, t, submits) })
}

// buildAddView lays the form out. internal/app declares every field, its rules and what
// saving it writes; this only draws them, filling empty fields from the fetch.
func (a *app) buildAddView(in addInput, nonce, from string) addView {
	tracks, _ := a.workspace.Tracks()
	fields := core.DesktopAddFields(tracks, a.clock)
	if in.typed != nil {
		for i := range fields {
			if v, ok := in.typed[fields[i].Key]; ok {
				fields[i].Value = v
			}
		}
	}
	// The URL takes the focus unless a refusal or the duplicate warning has a better place
	// for it: the refused field and the "different role" box ask for it themselves.
	url := addText{field: addWebField(fieldByKey(fields, core.KeyURL), in.errs[core.KeyURL]),
		Focus: len(in.errs) == 0 && in.warning == nil}
	company := addWebField(fieldByKey(fields, core.KeyCompany), in.errs[core.KeyCompany])
	title := addWebField(fieldByKey(fields, core.KeyTitle), in.errs[core.KeyTitle])
	view := addView{
		Action: a.path(addPath), Fetch: a.path(addFetchPath), Nonce: nonce, From: from,
		URL: url, Top: []field{company, title},
		Role: a.roleParts(fields, in.errs),
		ResumeOnly: addCheck{ID: addFieldPrefix + string(core.KeyResumeOnly), Name: string(core.KeyResumeOnly),
			Label: core.LabelResumeOnly, Checked: fieldByKey(fields, core.KeyResumeOnly).Value == "true"},
		Ad:      field{ID: addFieldPrefix + adField, Name: adField, Label: "Job description", Kind: kindTextarea, Value: in.ad, Placeholder: "Paste the job ad here"},
		AdOpen:  strings.TrimSpace(in.ad) != "",
		Signals: in.signals, Warning: in.warning,
		FetchErr: in.fetchErr,
		Draft:    in.typed != nil && addDrafted(fields, a.addFieldsFrom(nil), in.ad),
	}
	if in.dialog != "" {
		view.Actions = dialogActions{Commit: "Add Lead", Error: in.dialog}
	} else {
		view.Actions = dialogActions{Commit: "Add Lead"}
	}
	return view
}

// roleParts are the role fieldset's controls in the design's order (DESIGN.md's Add):
// Track, Fit, the closing date, Location and Work arrangement.
func (a *app) roleParts(fields []core.Field, errs map[core.FieldKey]string) []addPart {
	var parts []addPart
	track := fieldByKey(fields, core.KeyTrack)
	if track.Choices != nil {
		box := addWebSelect(track, errs[core.KeyTrack])
		parts = append(parts, addPart{Select: &box})
	} else {
		f := addWebField(track, errs[core.KeyTrack])
		parts = append(parts, addPart{Field: &f})
	}
	fit := addWebSelect(fieldByKey(fields, core.KeyFit), errs[core.KeyFit])
	parts = append(parts, addPart{Select: &fit})
	closesField := fieldByKey(fields, core.KeyCloses)
	closes := addText{field: addWebField(closesField, errs[core.KeyCloses]), EchoHref: a.path(addClosesPath)}
	if closesField.Echo != nil {
		closes.Echoed = closesField.Echo(closesField.Value)
	}
	parts = append(parts, addPart{Text: &closes})
	where := addWebField(fieldByKey(fields, core.KeyLocation), errs[core.KeyLocation])
	parts = append(parts, addPart{Field: &where})
	how := addWebSelect(fieldByKey(fields, core.KeyWorkArrangement), errs[core.KeyWorkArrangement])
	parts = append(parts, addPart{Select: &how})
	return parts
}

// addDrafted reports whether the form holds anything the Owner put there: a value that
// differs from the fresh form's, or an ad.
func addDrafted(fields, fresh []core.Field, ad string) bool {
	if strings.TrimSpace(ad) != "" {
		return true
	}
	for _, f := range fields {
		if f.Value != fieldByKey(fresh, f.Key).Value {
			return true
		}
	}
	return false
}

// addCloses is GET /leads/add/closes?closes=…: the date as understood, drawn under the
// field as it is typed.
func (a *app) addCloses(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", htmlType)
	f := fieldByKey(a.addFieldsFrom(nil), core.KeyCloses)
	if f.Echo != nil {
		_, _ = w.Write([]byte(template.HTMLEscapeString(f.Echo(r.URL.Query().Get(string(core.KeyCloses))))))
	}
}

// fieldByKey is one of internal/app's fields, or a zero one when it is not there.
func fieldByKey(fields []core.Field, key core.FieldKey) core.Field {
	for _, f := range fields {
		if f.Key == key {
			return f
		}
	}
	return core.Field{Key: key}
}

// addWebField is one internal/app field as the shared "field" part draws it, with the
// refusal, if any, under the input.
func addWebField(f core.Field, errMsg string) field {
	return field{
		ID: addFieldPrefix + string(f.Key), Name: string(f.Key), Label: f.Label, Value: f.Value,
		Kind: addInputKind(f.Kind), Placeholder: f.Placeholder, Hint: f.Note, Required: f.Required, Error: errMsg,
	}
}

// addInputKind is what a form control takes. Add has no email or datetime field.
func addInputKind(k core.FieldKind) inputKind {
	if k == core.KindURL {
		return kindURL
	}
	return "" // a line of text, which is what a date field is typed into
}

// addWebSelect is one internal/app choice field as the shared "select" part draws it.
func addWebSelect(f core.Field, errMsg string) selectBox {
	options := make([]choice, len(f.Choices))
	for i, c := range f.Choices {
		options[i] = choice{Value: c.Value, Label: c.Label}
	}
	return selectBox{ID: addFieldPrefix + string(f.Key), Name: string(f.Key), Label: f.Label,
		Options: options, Selected: f.Value, Error: errMsg}
}

// addValue reads one answer of the posted form. A tick box left unticked sends nothing, which
// is Resume only being "false".
func addValue(r *http.Request) func(core.FieldKey) string {
	return func(k core.FieldKey) string {
		v := r.FormValue(string(k))
		if k == core.KeyResumeOnly && v != "true" {
			return "false"
		}
		return v
	}
}

// addTypedValues is every Add field's answer, trimmed of nothing: what the Owner typed is
// kept exactly, so a refused form loses nothing.
func addTypedValues(r *http.Request) map[core.FieldKey]string {
	values := make(map[core.FieldKey]string, len(addKeys))
	value := addValue(r)
	for _, k := range addKeys {
		values[k] = value(k)
	}
	return values
}

// addFieldErrors runs every field's internal/app rule over the answers.
func addFieldErrors(fields []core.Field, value func(core.FieldKey) string) map[core.FieldKey]string {
	errs := map[core.FieldKey]string{}
	for _, f := range fields {
		if err := f.Check(value(f.Key)); err != nil {
			errs[f.Key] = err.Error()
		}
	}
	return errs
}

// fetchAdd is POST /leads/add/fetch: it reads the ad at the form's URL through
// internal/app's Go fetcher and fills only empty fields, so nothing typed is overwritten. A
// failure is shown in plain words and the form goes on by hand.
func (a *app) fetchAdd(w http.ResponseWriter, r *http.Request, t *template.Template) {
	typed := addTypedValues(r)
	ad := r.FormValue(adField)
	nonce, from := r.FormValue(addNonce), r.FormValue(addFrom)
	fields := a.addFieldsFrom(typed)
	if err := fieldByKey(fields, core.KeyURL).Check(typed[core.KeyURL]); err != nil {
		draw(w, t, "add-lead", a.buildAddView(addInput{typed: typed, ad: ad, errs: map[core.FieldKey]string{core.KeyURL: err.Error()}}, nonce, from))
		return
	}
	// A saved URL warns before any request is made, as internal/ui does; ticking "This is
	// a different role" fetches it anyway.
	if r.FormValue(addOverride) == "" {
		saved, err := a.workspace.FindByURL(strings.TrimSpace(typed[core.KeyURL]))
		if err != nil {
			draw(w, t, "add-lead", a.buildAddView(addInput{typed: typed, ad: ad, dialog: err.Error()}, nonce, from))
			return
		}
		if len(saved) > 0 {
			draw(w, t, "add-lead", a.buildAddView(addInput{typed: typed, ad: ad, warning: a.addWarningFor(saved)}, nonce, from))
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), addFetchLimit)
	defer cancel()
	done := core.FetchAd(ctx, a.workspace, strings.TrimSpace(typed[core.KeyURL]))
	if done.Failed != "" {
		draw(w, t, "add-lead", a.buildAddView(addInput{typed: typed, ad: ad, fetchErr: done.Failed}, nonce, from))
		return
	}
	filled := map[core.FieldKey]string{}
	for k, v := range typed {
		filled[k] = v
	}
	if strings.TrimSpace(filled[core.KeyTitle]) == "" {
		filled[core.KeyTitle] = done.Meta.Role
	}
	if strings.TrimSpace(filled[core.KeyCompany]) == "" {
		filled[core.KeyCompany] = done.Meta.Company
	}
	if strings.TrimSpace(filled[core.KeyCloses]) == "" {
		filled[core.KeyCloses] = done.Meta.Closes
	}
	if strings.TrimSpace(ad) == "" {
		ad = done.JD
	}
	draw(w, t, "add-lead", a.buildAddView(addInput{typed: filled, ad: ad, signals: done.Signals}, nonce, from))
}

// createAdd is POST /leads/add: it checks the fields, warns on a Likely duplicate, adds a
// first Track when there is none, and creates the Lead through internal/store. A refused
// form comes back with every typed value; a success closes the dialog with feedback and,
// from Leads, selects the new Lead.
func (a *app) createAdd(w http.ResponseWriter, r *http.Request, t *template.Template, submits *addSubmits) {
	typed := addTypedValues(r)
	ad := r.FormValue(adField)
	nonce, from := r.FormValue(addNonce), r.FormValue(addFrom)
	fields := a.addFieldsFrom(typed)
	value := addValue(r)
	if errs := addFieldErrors(fields, value); len(errs) > 0 {
		draw(w, t, "add-lead", a.buildAddView(addInput{typed: typed, ad: ad, errs: errs, dialog: firstError(fields, errs)}, nonce, from))
		return
	}
	answers := core.ReadAnswers(value, a.clock())
	create := answers.CreateFields()
	if r.FormValue(addOverride) == "" {
		matches, err := a.workspace.LikelyDuplicates(create.Company, "", create.Title, ad, create.URL)
		if err != nil {
			draw(w, t, "add-lead", a.buildAddView(addInput{typed: typed, ad: ad, dialog: err.Error()}, nonce, from))
			return
		}
		if len(matches) > 0 {
			draw(w, t, "add-lead", a.buildAddView(addInput{typed: typed, ad: ad, warning: a.addWarningFor(matches)}, nonce, from))
			return
		}
	}
	// A second submit of the same form draws the same nonce; only the first may create.
	if !submits.claim(nonce) {
		a.answerAdd(w, t, addAnswer{Feedback: feedback{Message: "That Lead was already added."}}, from, "")
		return
	}
	folder, err := a.createLead(create)
	if err != nil {
		submits.release(nonce)
		draw(w, t, "add-lead", a.buildAddView(addInput{typed: typed, ad: ad, dialog: err.Error()}, nonce, from))
		return
	}
	// The folder exists now, so a jd.md failure is said in the feedback rather than
	// retried, which would make a second Lead.
	message := "Added Lead · " + addDisplay(create)
	if answers.ResumeOnly == "true" {
		// resume_only is not a key a new folder starts with (store.CreateFields), so it is
		// set on the folder just made, like jd.md below.
		if err := a.workspace.Patch(folder, map[string]string{string(core.KeyResumeOnly): "true"}); err != nil {
			message += " · but Resume only could not be saved"
		}
	}
	if strings.TrimSpace(ad) != "" {
		if err := a.workspace.WriteDocument(folder, "jd.md", []byte(strings.TrimSpace(ad)+"\n")); err != nil {
			message += " · but its ad could not be saved"
		}
	}
	a.hub.broadcast(fullRefresh)
	a.answerAdd(w, t, addAnswer{Feedback: feedback{Message: message}}, from, folder)
}

// createLead makes the folder through the store, as the Owner. With no Tracks yet the
// first Track is added to workspace.json first, so the new Lead is never on a Track the
// list does not know (as internal/ui does).
func (a *app) createLead(create store.CreateFields) (string, error) {
	tracks, err := a.workspace.Tracks()
	if err != nil {
		return "", err
	}
	if len(tracks) == 0 {
		if err := a.workspace.AddTrack(create.Track); err != nil {
			return "", err
		}
	}
	return a.workspace.Create(create, a.clock())
}

// addFieldsFrom is internal/app's Add fields with the request's typed values over them.
func (a *app) addFieldsFrom(typed map[core.FieldKey]string) []core.Field {
	tracks, _ := a.workspace.Tracks()
	fields := core.DesktopAddFields(tracks, a.clock)
	for i := range fields {
		if v, ok := typed[fields[i].Key]; ok {
			fields[i].Value = v
		}
	}
	return fields
}

// firstError is the first field refusal, in the form's field order, for the dialog's one
// summary line.
func firstError(fields []core.Field, errs map[core.FieldKey]string) string {
	for _, f := range fields {
		if msg := errs[f.Key]; msg != "" {
			return msg
		}
	}
	return ""
}

// addWarningFor is the Likely duplicate warning: a link to each saved Application on the
// screen that lists it, and the Owner's choice to add it anyway.
func (a *app) addWarningFor(matches []store.Application) *addWarning {
	warn := &addWarning{Intro: "A saved Application looks like this one:"}
	for _, m := range matches {
		id := a.id(m.Folder)
		warn.Links = append(warn.Links, link{Label: name(id, m) + " · " + m.Title, Href: a.addApplicationHref(m)})
	}
	return warn
}

// addApplicationHref is a saved Application as the pages name it, on the screen that lists
// its Status: the README's /<screen>?app=<id>.
func (a *app) addApplicationHref(x store.Application) string {
	screen := pipelineScreen.Path
	switch x.Status {
	case store.StatusLead:
		screen = leadsScreen.Path
	case store.StatusDraft:
		screen = draftsScreen.Path
	}
	return a.path(screen) + "?app=" + url.QueryEscape(a.id(x.Folder))
}

// addDisplay names a new Lead in the feedback line: its title, or its company when the
// title is somehow empty.
func addDisplay(create store.CreateFields) string {
	if strings.TrimSpace(create.Title) != "" {
		return strings.TrimSpace(create.Title)
	}
	return strings.TrimSpace(create.Company)
}

// answerAdd writes a successful save: the feedback, and, when the dialog was opened from
// Leads, the queue and record re-drawn with the new Lead selected; from any other screen
// the feedback links to the Lead on Leads.
func (a *app) answerAdd(w http.ResponseWriter, t *template.Template, answer addAnswer, from, folder string) {
	if addFromScreen(from) == leadsScreen.Path && folder != "" {
		answer.Selection = a.addSelection(folder, from)
	}
	if answer.Selection == nil && folder != "" {
		answer.Open = &link{Label: "Open on Leads", Href: a.path(leadsScreen.Path) + "?app=" + url.QueryEscape(a.id(folder))}
	}
	draw(w, t, "add-answer", answer)
}

// addSelection is the Leads screen as a page with the new Lead chosen, keeping the filters
// the Owner had and widening them only when they would hide it, as internal/ui does.
func (a *app) addSelection(folder, from string) *page {
	apps, err := a.applications(true)
	if err != nil {
		return nil
	}
	env, ws := a.env()
	id := a.id(folder)
	state := listState{}
	if u, err := url.Parse(from); err == nil {
		state = leadsList.readState(u.Query())
	}
	state.app, state.auto = id, false
	data := a.buildList(leadsList, state, apps, env, ws, false)
	if data.Pane.ID != id {
		data = a.buildList(leadsList, listState{app: id}, apps, env, ws, false)
	}
	return &page{Data: data}
}

// addOrigin is the screen the dialog was opened from, as a path under this run's base with
// its query (htmx sends HX-Current-URL on every request). "" when it names no screen.
func (a *app) addOrigin(current string) string {
	u, err := url.Parse(current)
	if err != nil {
		return ""
	}
	if !strings.HasPrefix(u.Path, a.base+"/") {
		return ""
	}
	path := strings.TrimPrefix(u.Path, a.base)
	for _, s := range []screen{todayScreen, leadsScreen, draftsScreen, pipelineScreen, searchScreen, statsScreen, profileScreen, settingsScreen} {
		if s.Path != path {
			continue
		}
		if u.RawQuery != "" {
			return path + "?" + u.RawQuery
		}
		return path
	}
	return ""
}

// addFromScreen is the screen part of a carried origin, without its query.
func addFromScreen(from string) string {
	path, _, _ := strings.Cut(from, "?")
	return path
}

// addSubmits remembers the Add form's one-shot tokens, so a double submit cannot create two
// Leads.
type addSubmits struct {
	mu   sync.Mutex
	used map[string]bool
}

// claim reports whether nonce may create a Lead. A form without one (an old page, or a
// direct POST) is allowed through; a token already used is refused.
func (s *addSubmits) claim(nonce string) bool {
	if nonce == "" {
		return true
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.used[nonce] {
		return false
	}
	if s.used == nil || len(s.used) >= addSubmitsKept {
		s.used = map[string]bool{}
	}
	s.used[nonce] = true
	return true
}

// release forgets a token whose create failed, so the Owner can try again.
func (s *addSubmits) release(nonce string) {
	if nonce == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.used, nonce)
}
