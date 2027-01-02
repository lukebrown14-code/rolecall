package screens

import (
	"cmp"
	"context"
	"crypto/rand"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

// The Add dialog: internal/tracker's Add fields, the one line that fills them (add_line.go), a URL fetch
// through internal/tracker's Go fetcher, a Likely duplicate warning, and a create through
// internal/store. It is opened from the spine on every page. The whole form is untrusted: every ad
// and every typed value is escaped by html/template.

const (
	// addPath serves the dialog's form.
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

// addKeys are the Add form's internal/tracker fields, the keys its answers are read by.
var addKeys = []tracker.FieldKey{tracker.KeyURL, tracker.KeyTitle, tracker.KeyCompany, tracker.KeyTrack, tracker.KeyCloses, tracker.KeyFit,
	tracker.KeyLocation, tracker.KeyWorkArrangement, tracker.KeyCoverLetterRequirement}

// addView is what templates/lists/add.html draws: the form, and what the last fetch or save said.
type addView struct {
	Action, Fetch string
	Nonce, From   string
	// Line is the one line, or the ad's link. Read is what it says, drawn under it.
	Line, LineHref string
	LineFocus      bool
	LineError      string
	Read           addRead
	Top            []field   // Company and Title
	Role           []addPart // Closes and Track
	More           []addPart // what most Leads do without
	Ad             field
	MoreOpen       bool
	FetchErr       string
	Signals        []string
	Warning        *addWarning
	// Draft is set on every redraw that holds the Owner's text (a refusal, a duplicate
	// warning, a fetch): the typed values come back as the form's defaults, so the browser
	// cannot tell they were typed, and Escape and Cancel must still ask first.
	Draft   bool
	Actions dialogActions
}

// addText is a text input the shared "field" part cannot draw: it answers as it is typed, with
// the date it reads.
type addText struct {
	field
	// EchoHref is where the typed date is read back from; Echoed is what it said for the
	// value drawn. Both empty for a field with no echo.
	EchoHref, Echoed string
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
	// typed holds the form's answers; nil on the first draw, so internal/tracker's defaults
	// (the first Track) stand.
	typed    map[tracker.FieldKey]string
	line     string // the one line as typed, or "" for the ad's link
	errs     map[tracker.FieldKey]string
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
	Today     *page // Today drawn again, when the Lead was added from there
	Feedback  feedback
	Open      *link
}

// addRoutes registers the Add dialog: its form (GET), its fetch (POST) and its create
// (POST). A successful add can redraw the list using the same templates.
func (a *app) addRoutes(r router, t *template.Template) {
	submits := &addSubmits{}
	r.get(addPath, func(w http.ResponseWriter, req *http.Request) {
		draw(w, t, "add-lead", a.buildAddView(addInput{}, rand.Text(), a.addOrigin(req.Header.Get("HX-Current-URL"))))
	})
	r.get(addClosesPath, a.echoCloses)
	r.get(addLinePath, func(w http.ResponseWriter, req *http.Request) {
		draw(w, t, "add-read", a.readLine(req.FormValue(addLine)))
	})
	r.post(addFetchPath, func(w http.ResponseWriter, req *http.Request) { a.fetchAdd(w, req, t) })
	r.post(addPath, func(w http.ResponseWriter, req *http.Request) { a.createAdd(w, req, t, submits) })
}

// buildAddView lays the form out. internal/tracker declares every field, its rules and what
// saving it writes; this only draws them, filling empty fields from the fetch.
func (a *app) buildAddView(in addInput, nonce, from string) addView {
	tracks, _ := a.workspace.Tracks()
	fields := tracker.AddFields(tracks, a.clock)
	for i := range fields {
		if v, ok := in.typed[fields[i].Key]; ok {
			fields[i].Value = v
		}
	}
	// The line takes the focus unless a refusal or the duplicate warning has a better place
	// for it: the refused field and the "different role" box ask for it themselves.
	line := cmp.Or(in.line, fieldByKey(fields, tracker.KeyURL).Value)
	text := func(key tracker.FieldKey) addPart {
		f := addWebField(fieldByKey(fields, key), in.errs[key])
		return addPart{Field: &f}
	}
	choose := func(key tracker.FieldKey) addPart {
		box := addWebSelect(fieldByKey(fields, key), in.errs[key])
		return addPart{Select: &box}
	}
	track := choose(tracker.KeyTrack)
	if fieldByKey(fields, tracker.KeyTrack).Choices == nil {
		track = text(tracker.KeyTrack)
	}
	where := text(tracker.KeyLocation)
	view := addView{
		Action: a.path(addPath), Fetch: a.path(addFetchPath), Nonce: nonce, From: from,
		Line: line, LineHref: a.path(addLinePath), LineError: in.errs[tracker.KeyURL], Read: a.readLine(line),
		LineFocus: len(in.errs) == 0 && in.warning == nil,
		Top:       []field{*text(tracker.KeyCompany).Field, *text(tracker.KeyTitle).Field},
		Role:      []addPart{a.addCloses(fields, in.errs), track},
		More:      []addPart{where, choose(tracker.KeyWorkArrangement), choose(tracker.KeyFit), choose(tracker.KeyCoverLetterRequirement)},
		Ad:        field{ID: addFieldPrefix + adField, Name: adField, Label: "The ad", Kind: kindTextarea, Value: in.ad, Placeholder: "Paste the text. Ads get taken down."},
		Signals:   in.signals, Warning: in.warning,
		FetchErr: in.fetchErr,
		Actions:  dialogActions{Commit: "Add Lead", Error: in.dialog},
		Draft:    in.typed != nil && (in.line != "" || addDrafted(fields, a.addFieldsFrom(nil), in.ad)),
	}
	// What is in there is seen when a fetch or a refusal put it there.
	view.MoreOpen = strings.TrimSpace(in.ad) != "" || where.Field.Value != ""
	for _, part := range view.More {
		view.MoreOpen = view.MoreOpen || part.Select != nil && part.Select.Error != ""
	}
	return view
}

// addCloses is the closing date, which reads back the date it understands.
func (a *app) addCloses(fields []tracker.Field, errs map[tracker.FieldKey]string) addPart {
	f := fieldByKey(fields, tracker.KeyCloses)
	closes := addText{field: addWebField(f, errs[tracker.KeyCloses]), EchoHref: a.path(addClosesPath)}
	closes.Placeholder, closes.Hint = "friday, or 18 dec", tracker.DateHint
	if f.Echo != nil && closes.Error == "" {
		closes.Echoed = f.Echo(f.Value)
	}
	return addPart{Text: &closes}
}

// addDrafted reports whether the form holds anything the Owner put there: a value that
// differs from the fresh form's, or an ad.
func addDrafted(fields, fresh []tracker.Field, ad string) bool {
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

// echoCloses is GET /leads/add/closes?closes=…: the date as understood, drawn under the
// field as it is typed.
func (a *app) echoCloses(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", htmlType)
	f := fieldByKey(a.addFieldsFrom(nil), tracker.KeyCloses)
	if f.Echo != nil {
		_, _ = w.Write([]byte(template.HTMLEscapeString(f.Echo(r.URL.Query().Get(string(tracker.KeyCloses))))))
	}
}

// fieldByKey is one of internal/tracker's fields, or a zero one when it is not there.
func fieldByKey(fields []tracker.Field, key tracker.FieldKey) tracker.Field {
	for _, f := range fields {
		if f.Key == key {
			return f
		}
	}
	return tracker.Field{Key: key}
}

// addWebField is one internal/tracker field as the shared "field" part draws it, with the
// refusal, if any, under the input.
// It is never marked required: the line may hold the answer, and the server says what is missing.
func addWebField(f tracker.Field, errMsg string) field {
	return field{
		ID: addFieldPrefix + string(f.Key), Name: string(f.Key), Label: f.Label, Value: f.Value,
		Kind: addInputKind(f.Kind), Placeholder: f.Placeholder, Hint: f.Note, Error: errMsg,
	}
}

// addInputKind is what a form control takes. Add has no email or datetime field.
func addInputKind(k tracker.FieldKind) inputKind {
	if k == tracker.KindURL {
		return kindURL
	}
	return "" // a line of text, which is what a date field is typed into
}

// addWebSelect is one internal/tracker choice field as the shared "select" part draws it.
func addWebSelect(f tracker.Field, errMsg string) selectBox {
	return selectBox{ID: addFieldPrefix + string(f.Key), Name: string(f.Key), Label: f.Label,
		Options: optionsOf(f), Selected: f.Value, Error: errMsg}
}

// addValue reads one posted answer, falling back to the default letter choice.
func addValue(r *http.Request) func(tracker.FieldKey) string {
	return func(k tracker.FieldKey) string {
		v := r.FormValue(string(k))
		if k == tracker.KeyCoverLetterRequirement && v == "" {
			return store.LetterOmitted
		}
		return v
	}
}

// addTypedValues is every Add field's answer, trimmed of nothing: what the Owner typed is
// kept exactly, so a refused form loses nothing.
func addTypedValues(r *http.Request) map[tracker.FieldKey]string {
	values := make(map[tracker.FieldKey]string, len(addKeys))
	value := addValue(r)
	for _, k := range addKeys {
		values[k] = value(k)
	}
	return values
}

// addFieldErrors runs every field's internal/tracker rule over the answers.
func addFieldErrors(fields []tracker.Field, value func(tracker.FieldKey) string) map[tracker.FieldKey]string {
	errs := map[tracker.FieldKey]string{}
	for _, f := range fields {
		if err := f.Check(value(f.Key)); err != nil {
			errs[f.Key] = err.Error()
		}
	}
	return errs
}

// fetchAdd is POST /leads/add/fetch: it reads the ad at the form's URL through
// internal/tracker's Go fetcher and fills only empty fields, so nothing typed is overwritten. A
// failure is shown in plain words and the form goes on by hand.
func (a *app) fetchAdd(w http.ResponseWriter, r *http.Request, t *template.Template) {
	typed := addTypedValues(r)
	line := r.FormValue(addLine)
	a.takeLine(r, typed)
	ad := r.FormValue(adField)
	nonce, from := r.FormValue(addNonce), r.FormValue(addFrom)
	fields := a.addFieldsFrom(typed)
	if err := fieldByKey(fields, tracker.KeyURL).Check(typed[tracker.KeyURL]); err != nil {
		draw(w, t, "add-lead", a.buildAddView(addInput{typed: typed, line: line, ad: ad, errs: map[tracker.FieldKey]string{tracker.KeyURL: err.Error()}}, nonce, from))
		return
	}
	// A saved URL warns before any request is made; ticking "This is
	// a different role" fetches it anyway.
	if r.FormValue(addOverride) == "" {
		saved, err := a.workspace.FindByURL(strings.TrimSpace(typed[tracker.KeyURL]))
		if err != nil {
			draw(w, t, "add-lead", a.buildAddView(addInput{typed: typed, line: line, ad: ad, dialog: err.Error()}, nonce, from))
			return
		}
		if len(saved) > 0 {
			draw(w, t, "add-lead", a.buildAddView(addInput{typed: typed, line: line, ad: ad, warning: a.addWarningFor(saved)}, nonce, from))
			return
		}
	}
	ctx, cancel := context.WithTimeout(r.Context(), addFetchLimit)
	defer cancel()
	done := tracker.FetchAd(ctx, a.fetcher, a.workspace, strings.TrimSpace(typed[tracker.KeyURL]))
	if done.Failed != "" {
		draw(w, t, "add-lead", a.buildAddView(addInput{typed: typed, line: line, ad: ad, fetchErr: done.Failed}, nonce, from))
		return
	}
	filled := map[tracker.FieldKey]string{}
	for k, v := range typed {
		filled[k] = v
	}
	if strings.TrimSpace(filled[tracker.KeyTitle]) == "" {
		filled[tracker.KeyTitle] = done.Meta.Role
	}
	if strings.TrimSpace(filled[tracker.KeyCompany]) == "" {
		filled[tracker.KeyCompany] = done.Meta.Company
	}
	if strings.TrimSpace(filled[tracker.KeyCloses]) == "" {
		filled[tracker.KeyCloses] = done.Meta.Closes
	}
	if strings.TrimSpace(ad) == "" {
		ad = done.JD
	}
	draw(w, t, "add-lead", a.buildAddView(addInput{typed: filled, line: line, ad: ad, signals: done.Signals}, nonce, from))
}

// createAdd is POST /leads/add: it checks the fields, warns on a Likely duplicate, adds a
// first Track when there is none, and creates the Lead through internal/store. A refused
// form comes back with every typed value; a success closes the dialog with feedback and,
// from Leads, selects the new Lead.
func (a *app) createAdd(w http.ResponseWriter, r *http.Request, t *template.Template, submits *addSubmits) {
	typed := addTypedValues(r)
	line := r.FormValue(addLine)
	a.takeLine(r, typed)
	ad := r.FormValue(adField)
	nonce, from := r.FormValue(addNonce), r.FormValue(addFrom)
	fields := a.addFieldsFrom(typed)
	value := func(k tracker.FieldKey) string { return typed[k] }
	if errs := addFieldErrors(fields, value); len(errs) > 0 {
		draw(w, t, "add-lead", a.buildAddView(addInput{typed: typed, line: line, ad: ad, errs: errs}, nonce, from))
		return
	}
	answers := tracker.ReadAnswers(value, a.clock())
	create := answers.CreateFields()
	if r.FormValue(addOverride) == "" {
		matches, err := a.workspace.LikelyDuplicates(create.Company, "", create.Title, ad, create.URL)
		if err != nil {
			draw(w, t, "add-lead", a.buildAddView(addInput{typed: typed, line: line, ad: ad, dialog: err.Error()}, nonce, from))
			return
		}
		if len(matches) > 0 {
			draw(w, t, "add-lead", a.buildAddView(addInput{typed: typed, line: line, ad: ad, warning: a.addWarningFor(matches)}, nonce, from))
			return
		}
	}
	// A second submit of the same form draws the same nonce; only the first may create.
	if !submits.claim(nonce) {
		a.answerAdd(w, t, addAnswer{Feedback: feedback{Message: "That Lead was already added."}}, from, "")
		return
	}
	folder, err := a.createLead(create)
	if err != nil && !store.Made(err) {
		submits.release(nonce)
		draw(w, t, "add-lead", a.buildAddView(addInput{typed: typed, line: line, ad: ad, dialog: err.Error()}, nonce, from))
		return
	}
	// The folder exists now, so a jd.md failure is said in the feedback rather than
	// retried, which would make a second Lead.
	message := "Added Lead · " + addDisplay(create) + a.warning(err)
	if strings.TrimSpace(ad) != "" {
		if err := a.workspace.WriteDocument(folder, "jd.md", []byte(strings.TrimSpace(ad)+"\n")); store.Made(err) {
			message += " · " + err.Error()
		} else if err != nil {
			message += " · but its ad could not be saved"
		}
	}
	a.hub.broadcast(fullRefresh)
	a.answerAdd(w, t, addAnswer{Feedback: feedback{Message: message}}, from, folder)
}

// createLead makes the folder through the store, as the Owner. With no Tracks yet the
// first Track is added to the settings first, so the new Lead is never on a Track the
// list does not know.
func (a *app) createLead(create store.CreateFields) (string, error) {
	tracks, err := a.workspace.Tracks()
	if err != nil {
		return "", err
	}
	if len(tracks) == 0 {
		if err := a.workspace.AddTrack(create.Track); err != nil && !store.Made(err) {
			return "", err
		}
	}
	return a.workspace.Create(create, a.clock())
}

// addFieldsFrom is internal/tracker's Add fields with the request's typed values over them.
func (a *app) addFieldsFrom(typed map[tracker.FieldKey]string) []tracker.Field {
	tracks, _ := a.workspace.Tracks()
	fields := tracker.AddFields(tracks, a.clock)
	for i := range fields {
		if v, ok := typed[fields[i].Key]; ok {
			fields[i].Value = v
		}
	}
	return fields
}

// addWarningFor is the Likely duplicate warning: a link to each saved Application on the
// screen that lists it, and the Owner's choice to add it anyway.
func (a *app) addWarningFor(matches []store.Application) *addWarning {
	warn := &addWarning{Intro: "A saved Application looks like this one:"}
	for _, m := range matches {
		id := a.id(m.Folder)
		warn.Links = append(warn.Links, link{Label: name(id, m) + " · " + m.Title, Href: a.applicationHref(m)})
	}
	return warn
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
	if addFromScreen(from) == todayScreen.Path && folder != "" {
		if today, err := a.todayPage(true, false); err == nil {
			answer.Today = &page{Screen: todayScreen, Data: today, OOB: true}
		}
	}
	if folder != "" && answer.Selection == nil {
		answer.Open = &link{Label: "Open on Leads", Href: a.path(leadsScreen.Path) + "?app=" + url.QueryEscape(a.id(folder))}
	}
	draw(w, t, "add-answer", answer)
}

// addSelection is the Leads screen as a page with the new Lead chosen, keeping the filters
// the Owner had and widening them only when they would hide it.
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
	if state.app != "" {
		return nil // another Application is open, and stays open
	}
	state.open, state.latest = id, id
	data := a.buildList(leadsList, state, apps, env, ws)
	if !slices.Contains(data.ids, id) {
		data = a.buildList(leadsList, listState{open: id, latest: id}, apps, env, ws)
	}
	return &page{Data: data, OOB: true}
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
	for _, s := range []screen{todayScreen, leadsScreen, preparingScreen, waitingScreen, talkingScreen, allScreen, searchScreen, statsScreen, profileScreen, settingsScreen} {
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
