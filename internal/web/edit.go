package web

import (
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	core "github.com/lukebrown14-code/rolecall/internal/app"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// The Edit dialog of a record (W8). internal/app declares the fields, their rules and what
// saving them writes; this draws them, reads the answer back and says why it was refused.
// The form carries each field as it opened beside what the Owner typed, so a save writes
// only what they changed, and a meta.yml that moved on in the meantime is shown first. A
// save can be undone, as a move can: the Session puts meta.yml and jd.md back byte for byte
// while they still hold what the save left.

const (
	editPath       = "/edit"
	editPeoplePath = "/edit/people"
	editWhenPath   = "/edit/when"

	// paramFocus is the field the dialog opens on, paramAnyway the meta.yml revision the
	// Owner was shown and chose to save over.
	paramFocus  = "focus"
	paramAnyway = "anyway"
	paramOp     = "op"
	paramRow    = "row"

	focusPeople = "people"

	// editFieldPrefix keeps the dialog's ids apart from the page's own; editWas marks the
	// hidden value a field opened with.
	editFieldPrefix = "edit-"
	editWas         = "was_"

	editRevision  = "rev"
	editStatusWas = "was_status"
	editPeopleWas = "people_was"
	editAdWas     = "jd_was"

	personName     = "person_name"
	personRole     = "person_role"
	personReach    = "person_reach"
	personWasName  = "person_was_name"
	personWasRole  = "person_was_role"
	personWasEmail = "person_was_email"
	personWasURL   = "person_was_url"

	// metaName is the file the dialog edits, named when it cannot be read.
	metaName = "meta.yml"

	// editAdMax is the longest ad the dialog edits: a form is sent URL-encoded, and every
	// POST is limited (security.go).
	editAdMax = 200 << 10
	// editPeopleMax is the most People rows a form is read for.
	editPeopleMax = 100
)

// TimingEdit is the field the pencil beside the record's main date opens on, "" for no
// pencil: a Dismissed Application has no date to edit there.
func (v recordView) TimingEdit() string {
	switch {
	case v.App == nil || v.App.Status == store.StatusDismissed:
		return ""
	case v.App.Unsent():
		return string(core.KeyCloses)
	case core.CarriesCloseReason(v.App.Status):
		return string(core.KeyCloseReason)
	}
	return string(core.KeyNextAt)
}

// editRoutes registers the Edit dialog with the list screens' templates, whose parts a
// save answers with.
func (a *app) editRoutes(r router, t *template.Template) {
	r.get(editPath, func(w http.ResponseWriter, q *http.Request) { a.editDialog(w, q, t) })
	r.get(editWhenPath, a.editWhen)
	r.post(editPath, func(w http.ResponseWriter, q *http.Request) { a.saveEdit(w, q, t) })
	r.post(editPeoplePath, func(w http.ResponseWriter, q *http.Request) { a.editPeople(w, q, t) })
}

// editField is one control of the dialog: an input, a select (Options), a textarea or a
// checkbox, with the value it opened with.
type editField struct {
	ID, Name, Label, Value, Was string
	Placeholder, Hint, Error    string
	Options                     []choice
	Textarea, Checkbox, Focus   bool
	// Echo is set for a date: Echoed is the typed value as understood.
	Echo   string
	Echoed string
}

// editPerson is one row of the People list.
type editPerson struct {
	N                                int
	Name, Role, Reach                editField
	Was                              store.Contact
	First, Last                      bool
	UpHref, DownHref, RemoveHref, ID string
}

// editDiff is a value meta.yml now holds that the form did not open with.
type editDiff struct {
	Label, Was, Now string
	Yours           bool // the Owner changed it too
}

// editConflict is the question asked when meta.yml changed since the form opened.
type editConflict struct {
	Changes []editDiff
	Anyway  string // saves over the revision shown
}

// editView is the Edit dialog.
type editView struct {
	Title, ID, Action, Reload string
	// Broken is set instead of the form for a meta.yml that cannot be read.
	Broken *errorState

	Top, Role, Step, Closed     []editField
	People                      []editPerson
	AddPerson                   string
	Listing, Pay, Asked         []editField
	Completeness                *editField
	Ad                          *editField
	AdNote, AdNow               string
	MoreOpen, FocusAdd, AdMoved bool
	Draft                       bool
	Revision, Status, PeopleWas string
	AdWas                       string
	Conflict                    *editConflict
	Actions                     dialogActions
}

// editState is what a draw of the form carries back.
type editState struct {
	form   *core.EditForm // nil on the first draw
	was    url.Values     // the posted form, for what stays as it was
	errs   []core.EditError
	focus  string
	error  string
	rev    string // the revision the form opened with
	status string
	people []core.PersonInput
	drop   bool // the rows changed without a save, so closing asks
}

// editTarget reads the Application the dialog is about. problem says why it cannot be
// edited, broken that its meta.yml cannot be read.
func (a *app) editTarget(id string) (now store.Application, broken *errorState, problem string) {
	folder := a.folderOf(id)
	if folder == "" || !store.MetaInJobs(a.workspace.Root(), folder) {
		return store.Application{}, nil, notInWorkspace
	}
	read := a.workspace.ScanFolder(folder)
	switch {
	case read == nil:
		return store.Application{}, nil, "Nothing was changed · its folder is gone."
	case read.Malformed != nil:
		return store.Application{}, a.unreadable(*read), ""
	}
	return *read, nil, ""
}

// metaRevision names meta.yml as it is now, "" when it cannot be read.
func (a *app) metaRevision(folder string) string {
	text, err := a.workspace.ReadText(folder, metaName)
	if err != nil {
		return ""
	}
	return core.Revision(string(text))
}

// editDialog is GET /edit?app=, with focus= the field to start on. It writes nothing.
func (a *app) editDialog(w http.ResponseWriter, r *http.Request, t *template.Template) {
	id := r.URL.Query().Get(paramApp)
	// The revision is read before the values, so a write between the two is asked about.
	rev := a.metaRevision(a.folderOf(id))
	now, broken, problem := a.editTarget(id)
	switch {
	case broken != nil:
		broken.Rescan = false
		draw(w, t, "edit-unreadable", editView{Title: "Edit application", ID: id, Broken: broken})
	case problem != "":
		draw(w, t, "feedback", feedback{Message: problem})
	default:
		draw(w, t, "edit-dialog", a.editViewOf(now, editState{rev: rev, status: now.Status, focus: r.URL.Query().Get(paramFocus)}))
	}
}

// editAdOf is jd.md as the form shows it, or why it does not.
func (a *app) editAdOf(folder string) (text, note string) {
	raw, problem := a.readingText(folder, fileJD)
	text = core.AdText(string(raw))
	switch {
	case problem != "":
		return "", problem
	case len(text) > editAdMax:
		return "", fileJD + " is too large to edit here."
	}
	return text, ""
}

// editViewOf lays the dialog out for now, with what was typed over it.
func (a *app) editViewOf(now store.Application, s editState) editView {
	id := a.id(now.Folder)
	v := editView{Title: "Edit " + name(id, now), ID: id, Action: a.dialogHref(editPath, id), Reload: a.dialogHref(editPath, id),
		AddPerson: a.dialogHref(editPeoplePath, id, paramOp, "add"), Revision: s.rev, Status: s.status,
		Actions: dialogActions{Commit: "Save changes", Error: s.error}, Draft: s.drop}

	errs := map[core.FieldKey]string{}
	rowErrs := map[int]map[core.FieldKey]string{}
	for _, e := range s.errs {
		if e.Row < 0 {
			errs[e.Key] = e.Message
			continue
		}
		if rowErrs[e.Row] == nil {
			rowErrs[e.Row] = map[core.FieldKey]string{}
		}
		rowErrs[e.Row][e.Key] = e.Message
	}
	focus := s.focus
	if focus == "" && s.form == nil {
		focus = string(core.KeyCompany)
	}

	tracks, _ := a.workspace.Tracks()
	for _, f := range core.DesktopEditFields(now, tracks, a.clock) {
		out := editFieldOf(f)
		out.Error = errs[f.Key]
		out.Focus = focus == out.Name && out.Error == ""
		if s.form != nil {
			// A field the form did not have, such as a close reason that appeared since, opens
			// fresh; one it had keeps the value it opened with and what was typed.
			if was, ok := s.was[editWas+out.Name]; ok {
				out.Was, out.Value = was[0], s.form.Typed[f.Key]
			}
		}
		if f.Echo != nil {
			out.Echo, out.Echoed = a.path(editWhenPath), f.Echo(out.Value)
		}
		// A Track the form opened with, or a value a refusal sends back, stays in its select, so
		// what was typed is shown rather than dropped for the first choice.
		if out.Value != "" && len(out.Options) > 0 && (f.Key == core.KeyTrack || out.Error != "") {
			out.Options = withChoice(out.Options, out.Value)
		}
		inMore := out.Error != "" || out.Focus
		switch f.Group {
		case "Role":
			if f.Key == core.KeyTitle || f.Key == core.KeyCompany {
				v.Top = append(v.Top, out)
				continue
			}
			if f.Key == core.KeyURL {
				v.Listing = append([]editField{out}, v.Listing...)
				v.MoreOpen = v.MoreOpen || inMore
				continue
			}
			if f.Key == core.KeyResumeOnly {
				out.Checkbox, out.Options = true, nil
			}
			v.Role = append(v.Role, out)
		case "Next step":
			v.Step = append(v.Step, out)
		case "Closed":
			v.Closed = append(v.Closed, out)
		case "Listing":
			v.MoreOpen = v.MoreOpen || inMore
			if f.Key == core.KeyJDCompleteness {
				v.Completeness = &out
				continue
			}
			v.Listing = append(v.Listing, out)
		case "Pay":
			v.Pay, v.MoreOpen = append(v.Pay, out), v.MoreOpen || inMore
		default:
			v.Asked, v.MoreOpen = append(v.Asked, out), v.MoreOpen || inMore
		}
	}
	// Company comes first, as the design draws it.
	if len(v.Top) == 2 && v.Top[0].Name == string(core.KeyTitle) {
		v.Top[0], v.Top[1] = v.Top[1], v.Top[0]
	}

	ad, note := a.editAdOf(now.Folder)
	v.AdNote = note
	if note == "" {
		text, was := ad, core.Revision(ad)
		if s.form != nil && s.form.HasAd {
			text, was = s.form.Ad, s.form.AdWas
		}
		v.AdWas = was
		v.Ad = &editField{ID: editFieldPrefix + string(core.KeyAd), Name: string(core.KeyAd), Label: "Job description · Markdown",
			Value: text, Error: errs[core.KeyAd], Textarea: true, Focus: focus == string(core.KeyAd)}
		if v.Ad.Error != "" {
			v.MoreOpen, v.AdMoved, v.AdNow = true, true, ad
		}
	} else if s.form != nil && s.form.HasAd {
		v.AdNote += " What you typed for it was not saved."
	}

	v.People, v.FocusAdd = a.editPeopleOf(now, id, s, rowErrs, focus == focusPeople)
	v.PeopleWas = core.ContactsRevision(now.Contacts)
	if s.form != nil {
		v.PeopleWas = s.form.PeopleWas
	}
	return v
}

func withChoice(options []choice, value string) []choice {
	for _, o := range options {
		if o.Value == value {
			return options
		}
	}
	return append(options, choice{Value: value, Label: value})
}

// editFieldOf is one internal/app field as the dialog draws it, opened with its value.
func editFieldOf(f core.Field) editField {
	out := editField{ID: editFieldPrefix + string(f.Key), Name: string(f.Key), Label: f.Label, Value: f.Value, Was: f.Value,
		Placeholder: f.Placeholder, Hint: f.Note}
	if f.Kind == core.KindDate || f.Kind == core.KindDateTime {
		out.Hint = core.DateHint
	}
	for _, c := range f.Choices {
		out.Options = append(out.Options, choice{Value: c.Value, Label: c.Label})
	}
	return out
}

// editPeopleOf are the People rows: the posted ones, else now's. focusFirst puts the
// cursor on the first, or says to put it on Add when there is none.
func (a *app) editPeopleOf(now store.Application, id string, s editState, errs map[int]map[core.FieldKey]string, focusFirst bool) ([]editPerson, bool) {
	rows := s.people
	if s.form == nil {
		for _, c := range now.Contacts {
			rows = append(rows, core.PersonInput{Was: c, Name: c.Name, Role: c.Role, Reach: c.Reach()})
		}
	}
	var out []editPerson
	for i, row := range rows {
		n := strconv.Itoa(i)
		field := func(key core.FieldKey, name, label, value, placeholder string) editField {
			return editField{ID: editFieldPrefix + name + "-" + n, Name: name, Label: label, Value: value, Placeholder: placeholder, Error: errs[i][key]}
		}
		href := func(op string) string { return a.dialogHref(editPeoplePath, id, paramOp, op, paramRow, n) }
		p := editPerson{N: i + 1, Was: row.Was, First: i == 0, Last: i == len(rows)-1, ID: n,
			Name:   field(core.KeyContactName, personName, "Name", row.Name, "their name"),
			Role:   field(core.KeyContactRole, personRole, "Their role", row.Role, "e.g. Recruiter"),
			Reach:  field(core.KeyContactReach, personReach, "Email/link", row.Reach, "email or https:// link"),
			UpHref: href("up"), DownHref: href("down"), RemoveHref: href("remove")}
		p.Name.Focus = focusFirst && i == 0 && p.Name.Error == ""
		out = append(out, p)
	}
	return out, focusFirst && len(rows) == 0
}

// editWhen is GET /edit/when?closes=… or ?next_step_at=…: the date as understood.
func (a *app) editWhen(w http.ResponseWriter, r *http.Request) {
	for _, f := range core.DesktopEditFields(store.Application{}, nil, a.clock) {
		if f.Echo == nil || !r.URL.Query().Has(string(f.Key)) {
			continue
		}
		w.Header().Set("Content-Type", htmlType)
		_, _ = w.Write([]byte(template.HTMLEscapeString(f.Echo(r.URL.Query().Get(string(f.Key))))))
		return
	}
	w.Header().Set("Content-Type", htmlType)
}

// readEdit reads the posted form.
func readEdit(r *http.Request) (form core.EditForm, people []core.PersonInput, problem string) {
	if err := r.ParseForm(); err != nil {
		return form, nil, "That is too much text to save at once."
	}
	form = core.EditForm{Opened: map[core.FieldKey]string{}, Typed: map[core.FieldKey]string{}, PeopleWas: r.PostForm.Get(editPeopleWas),
		HasAd: r.PostForm.Has(editAdWas), Ad: r.PostForm.Get(string(core.KeyAd)), AdWas: r.PostForm.Get(editAdWas)}
	for name, values := range r.PostForm {
		if key, ok := strings.CutPrefix(name, editWas); ok {
			form.Opened[core.FieldKey(key)] = values[0]
			form.Typed[core.FieldKey(key)] = r.PostForm.Get(key)
		}
	}
	// A box left unticked sends nothing.
	if _, ok := form.Opened[core.KeyResumeOnly]; ok && !r.PostForm.Has(string(core.KeyResumeOnly)) {
		form.Typed[core.KeyResumeOnly] = "false"
	}
	names := []string{personName, personRole, personReach, personWasName, personWasRole, personWasEmail, personWasURL}
	n := len(r.PostForm[personName])
	for _, name := range names {
		if len(r.PostForm[name]) != n || n > editPeopleMax {
			return form, nil, "Reload the page and try again."
		}
	}
	for i := range n {
		at := func(name string) string { return r.PostForm[name][i] }
		people = append(people, core.PersonInput{Name: at(personName), Role: at(personRole), Reach: at(personReach),
			Was: store.Contact{Name: at(personWasName), Role: at(personWasRole), Email: at(personWasEmail), URL: at(personWasURL)}})
	}
	form.People = people
	return form, people, ""
}

// editPeople is POST /edit/people: add, remove or move a row. It writes nothing and draws
// the form again with everything typed.
func (a *app) editPeople(w http.ResponseWriter, r *http.Request, t *template.Template) {
	form, people, bad := readEdit(r)
	if bad != "" {
		http.Error(w, bad, http.StatusBadRequest)
		return
	}
	q := r.URL.Query()
	now, _, problem := a.editTarget(q.Get(paramApp))
	if problem != "" || now.Folder == "" {
		http.Error(w, gone, http.StatusNotFound)
		return
	}
	row, err := strconv.Atoi(q.Get(paramRow))
	valid := err == nil && row >= 0 && row < len(people)
	focus := focusPeople
	switch op := q.Get(paramOp); {
	case op == "add" && len(people) < editPeopleMax:
		people = append(people, core.PersonInput{})
		focus = ""
	case op == "remove" && valid:
		people = append(people[:row], people[row+1:]...)
	case op == "up" && valid && row > 0:
		people[row-1], people[row] = people[row], people[row-1]
	case op == "down" && valid && row < len(people)-1:
		people[row+1], people[row] = people[row], people[row+1]
	}
	v := a.editViewOf(now, editState{form: &form, was: r.PostForm, people: people, focus: focus, drop: true,
		rev: r.PostForm.Get(editRevision), status: r.PostForm.Get(editStatusWas)})
	if q.Get(paramOp) == "add" && len(v.People) > 0 {
		v.People[len(v.People)-1].Name.Focus = true
	}
	draw(w, t, "edit-dialog", v)
}

// saveEdit is POST /edit?app=, with anyway= the revision the Owner chose to save over.
func (a *app) saveEdit(w http.ResponseWriter, r *http.Request, t *template.Template) {
	form, people, bad := readEdit(r)
	if bad != "" {
		http.Error(w, bad, http.StatusBadRequest)
		return
	}
	before := a.viewing(r)
	id := r.URL.Query().Get(paramApp)
	state := editState{form: &form, was: r.PostForm, people: people,
		rev: r.PostForm.Get(editRevision), status: r.PostForm.Get(editStatusWas)}

	// What meta.yml and jd.md hold is read, compared with what the form opened with, and
	// written under one hold of the Workspace lock, so no other program writes between. The
	// Session keeps what the write replaced for Undo, and the page is drawn after the lock is
	// let go.
	var save editSave
	var wrote bool
	var err error
	undo := a.undoLog.change(func() (string, undoFunc) {
		wrote, err = a.session.SaveEdit(r.Context(), a.folderOf(id), func(tx *store.Store) *core.EditPlan {
			save = a.saveEditIn(tx, w, r, t, form, state, before)
			if save.respond != nil {
				return nil
			}
			return &save.plan
		})
		if !wrote {
			return "", nil
		}
		return save.company + " · Edited", a.sessionUndo(save.company)
	})
	switch {
	case save.respond != nil && err == nil:
		save.respond()
	case err != nil:
		now, _, _ := a.editTarget(id)
		state.error = "Not saved · " + a.problem(err)
		if wrote {
			a.changedNow(id)
			state.error = "Not all of it was saved · " + a.problem(err) + " · Undo under More takes back what was."
		}
		draw(w, t, "edit-dialog", a.editViewOf(now, state))
	default:
		a.changedNow(id)
		a.answerChange(w, t, before, feedback{Message: save.message(form), Undo: undo})
	}
}

// editSave is what saveEditIn found: the plan to write, or what answers the Owner instead.
type editSave struct {
	now     store.Application
	company string
	plan    core.EditPlan
	// respond, when not nil, answers without a write.
	respond func()
}

// message is what a saved Edit answers with.
func (s editSave) message(form core.EditForm) string {
	message := s.company + " · Saved"
	fit := s.now.Fit
	if f, ok := s.plan.Patch.Scalars[string(core.KeyFit)]; ok {
		fit = f
	}
	if _, changedFit := s.plan.Patch.Scalars[string(core.KeyFit)]; s.plan.Ad != nil && !changedFit && fit != "" {
		message += " · " + fit + " fit was judged on the earlier ad: ask your AI client to assess it again"
	}
	if reason := form.Typed[core.KeyCloseReason]; reason != form.Opened[core.KeyCloseReason] && !core.CarriesCloseReason(s.now.Status) {
		message += " · close reason not saved: the Status is " + s.now.Status
	}
	return message
}

// saveEditIn reads, with the lock held, through tx, what saving the form writes, or what
// answers the Owner instead, which the caller does once the lock is let go. It writes nothing.
func (a *app) saveEditIn(tx *store.Store, w http.ResponseWriter, r *http.Request, t *template.Template,
	form core.EditForm, state editState, before *viewed) editSave {
	q := r.URL.Query()
	id := q.Get(paramApp)
	rev := a.metaRevision(a.folderOf(id))
	now, broken, problem := a.editTarget(id)
	switch {
	case broken != nil:
		broken.Rescan = false
		return editSave{respond: func() { draw(w, t, "edit-unreadable", editView{Title: "Edit application", ID: id, Broken: broken}) }}
	case problem != "":
		return editSave{respond: func() { a.answerChange(w, t, before, feedback{Message: problem}) }}
	}

	tracks, _ := tx.Tracks()
	ad, _ := a.editAdOf(now.Folder)
	plan, refused := form.Plan(now, ad, tracks, a.clock)
	company := name(id, now)
	switch {
	case len(refused) > 0:
		state.errs, state.error = refused, refused[0].Message
		return editSave{respond: func() { draw(w, t, "edit-dialog", a.editViewOf(now, state)) }}
	case plan.Empty():
		return editSave{respond: func() { a.answerChange(w, t, before, feedback{Message: company + " · Nothing changed"}) }}
	case rev != state.rev && rev != q.Get(paramAnyway):
		changes := a.editChanges(now, form, state.status, ad)
		return editSave{respond: func() {
			v := a.editViewOf(now, state)
			v.Draft = true
			v.Conflict = &editConflict{Changes: changes, Anyway: a.dialogHref(editPath, id, paramAnyway, rev)}
			draw(w, t, "edit-dialog", v)
		}}
	}
	return editSave{now: now, company: company, plan: plan}
}

// editChanges is what meta.yml and jd.md hold now that the form did not open with.
func (a *app) editChanges(now store.Application, form core.EditForm, status, ad string) []editDiff {
	var out []editDiff
	if status != now.Status {
		out = append(out, editDiff{Label: "Status", Was: status, Now: now.Status})
	}
	tracks, _ := a.workspace.Tracks()
	flat := strings.NewReplacer("\r", "", "\n", "").Replace
	for _, f := range core.DesktopEditFields(now, tracks, a.clock) {
		was, ok := form.Opened[f.Key]
		if !ok || flat(was) == flat(f.Value) {
			continue
		}
		shown := func(value string) string {
			for _, c := range f.Choices {
				if c.Value == value {
					return c.Label
				}
			}
			if value == "" {
				return "empty"
			}
			return value
		}
		out = append(out, editDiff{Label: f.Label, Was: shown(was), Now: shown(f.Value), Yours: flat(form.Typed[f.Key]) != flat(was)})
	}
	if form.PeopleWas != core.ContactsRevision(now.Contacts) {
		var names []string
		for _, c := range now.Contacts {
			names = append(names, c.Label())
		}
		was := "a different list"
		current := strings.Join(names, "; ")
		if current == "" {
			current = "no one"
		}
		out = append(out, editDiff{Label: "People", Was: was, Now: current})
	}
	if form.HasAd && form.AdWas != core.Revision(ad) {
		out = append(out, editDiff{Label: "Job description", Was: "the text you opened", Now: "a newer text", Yours: core.Revision(core.AdText(form.Ad)) != form.AdWas})
	}
	return out
}
