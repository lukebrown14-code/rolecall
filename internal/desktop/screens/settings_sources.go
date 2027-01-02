package screens

import (
	"cmp"
	"errors"
	"html/template"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/sweep"
)

// Job boards are the Source registry: where a search looks. A board is on or off; one that is
// on can be left out of searches or limited by applicants. Saving a Source rewrites its form
// fields in place and never changes whether it is on; every key rolecall does not know is
// kept (store.UpdateSource).

const (
	sourceTogglePath = "/settings/source/toggle"
	sourceCapPath    = "/settings/source/limit"
	sourceRemovePath = "/settings/source/remove"
	sourceCheckPath  = "/settings/source/check"
	sourceEditPath   = "/settings/source/edit"
	sourceNewPath    = "/settings/source/new"
	paramSourceHow   = "how"
	paramSourceKind  = "kind"
	sourceKindUnset  = "unset"
)

func sourceID(name string) string { return "board-" + cssID(name) }

func (a *app) jobBoardsValue(read *settingsRead) string {
	on := 0
	for _, src := range read.ws.SourceList {
		if src.On() {
			on++
		}
	}
	if len(read.ws.SourceList) == 0 {
		return "None yet"
	}
	return strconv.Itoa(on) + " of " + strconv.Itoa(len(read.ws.SourceList)) + " on"
}

var sourceHowChoices = []choice{
	{Value: store.SourceAPI, Label: "Automatic"},
	{Value: store.SourceBrowser, Label: "In Chrome"},
	{Value: store.SourceManual, Label: "By hand"},
}

var sourceKindChoices = []choice{
	{Value: store.SourceCompany, Label: "Company board"},
	{Value: store.SourceJobBoard, Label: "Job board"},
}

type sourceFilters struct {
	Action, Clear, Count string
	How, Kind            selectBox
}

func sourceFilter(id, name, label, selected string, options []choice) selectBox {
	if !slices.ContainsFunc(options, func(option choice) bool { return option.Value == selected }) {
		selected = ""
	}
	return selectBox{ID: id, Name: name, Label: label, Selected: selected,
		Options: append([]choice{{Label: "All"}}, options...)}
}

func (a *app) jobBoardsPage(page *settingsPage, read *settingsRead) error {
	filters := &sourceFilters{
		Action: a.path(settingsScreen.Path),
		How:    sourceFilter("source-filter-how", paramSourceHow, "How it is searched", page.View.SourceHow, sourceHowChoices),
		Kind: sourceFilter("source-filter-kind", paramSourceKind, "What it is", page.View.SourceKind,
			append(slices.Clone(sourceKindChoices), choice{Value: sourceKindUnset, Label: "Not set"})),
	}
	page.SourceFilters = filters
	listed, err := sweep.JobBoards(a.workspace)
	if err != nil {
		// The boards can still be changed, which may be what puts it right.
		page.Settings = append(page.Settings, setting{ID: "board-searches", Label: "Search records", Warning: "Rolecall could not read when each job board was searched: " + sentence(err.Error())})
	}
	shown := 0
	for _, src := range read.ws.SourceList {
		if filters.How.Selected != "" && filters.How.Selected != src.Type ||
			filters.Kind.Selected != "" && filters.Kind.Selected != cmp.Or(src.EffectiveKind(), sourceKindUnset) {
			continue
		}
		shown++
		row := a.sourceSetting(read, src)
		if board, ok := findBoard(listed.Sources, src.Name); ok {
			a.addTrust(&row, board)
		}
		page.Settings = append(page.Settings, row)
	}
	filters.Count = strconv.Itoa(shown) + " of " + strconv.Itoa(len(read.ws.SourceList)) + " Sources match"
	page.Add = &rowAction{Label: "Add a job board", Href: a.path(sourceNewPath)}
	if filters.How.Selected != "" || filters.Kind.Selected != "" {
		filters.Clear = a.settingsHref(settingsView{Page: pageJobBoards})
		if shown == 0 {
			page.Empty = "No Sources match these filters."
		}
		return nil
	}
	// A limit can outlive the board it was for. It is shown so that it can be lifted.
	for _, name := range slices.Sorted(maps.Keys(read.ws.Rules.MaxApplicants)) {
		if _, ok := findSource(read.ws, name); !ok {
			row := setting{ID: sourceID(name), Label: name, Why: "This board is no longer listed, but its applicant limit is still saved."}
			row.Controls = []control{a.sourceCap(row.ID, name, read.ws)}
			page.Settings = append(page.Settings, row)
		}
	}
	heading := "Searched by default"
	for _, board := range listed.Sources {
		if _, ok := findSource(read.ws, board.Name); !ok {
			row := setting{ID: "default-" + sourceID(board.Name), Heading: heading, Label: board.Name, Why: sourceHow(board.Source)}
			a.addTrust(&row, board)
			page.Settings, heading = append(page.Settings, row), ""
		}
	}
	if len(read.ws.SourceList) == 0 {
		page.Empty = "Rolecall searches the default boards listed here. If you add a board of your own, your list replaces them all, so add every board you want to keep."
	}
	return nil
}

func (a *app) sourceSetting(read *settingsRead, src store.Source) setting {
	id := sourceID(src.Name)
	named := []hiddenField{{Name: fieldName, Value: src.Name}}
	row := setting{ID: id, Label: src.Name, Why: sourceChoiceLabel(sourceHowChoices, src.Type) + " · " +
		cmp.Or(sourceChoiceLabel(sourceKindChoices, src.EffectiveKind()), "Not set") + ". " +
		sourceHow(src) + " " + sourceAccessLabel(src.Access) + "."}
	row.Switch = &switchControl{post: post{ID: id + "-on", Row: id, Action: a.path(sourceTogglePath), Hidden: named},
		Name: fieldValue, Value: switchValue(!src.On()), Label: src.Name, On: src.On(), State: onOff(src.On())}
	if src.On() {
		used := slices.Contains(*read.prefs.Effective.Sources, src.Name)
		use := &checkControl{post: post{ID: id + "-use", Row: id, Action: a.path(preferencePath),
			Hidden: []hiddenField{{Name: fieldKey, Value: store.PreferenceSources}, {Name: fieldRow, Value: id}}},
			Name: fieldAdd, Value: src.Name, Label: "Include in searches", On: used}
		if used {
			use.Name = fieldRemove
		}
		row.Controls = append(row.Controls, control{Check: use})
		if own, ok := src.Rules[store.RuleMaxApplicants]; ok {
			row.Controls = append(row.Controls, control{Note: "Skips ads with more than " + plural(own, "applicant", "applicants") + ", from this board’s own rules."})
		} else {
			row.Controls = append(row.Controls, a.sourceCap(id, src.Name, read.ws))
		}
		if own, ok := src.Rules[store.RuleMaxPostingAge]; ok {
			row.Controls = append(row.Controls, control{Note: "Skips ads older than " + plural(own, "day", "days") + ", from this board’s own rules."})
		}
	} else {
		row.Controls = append(row.Controls, control{Note: "Not searched while it is off."})
	}
	row.Controls = append(row.Controls, control{Actions: []rowAction{
		{Label: "Check access (goes online)", AccessibleName: "Check access to " + src.Name + " (goes online)", Href: a.path(sourceCheckPath), Post: true, Quiet: true,
			Field: fieldName, Value: src.Name, Indicator: id + "-checking", Progress: "Checking " + src.Name + "…"},
		{Label: "Edit details", AccessibleName: "Edit details of " + src.Name, Href: a.path(sourceEditPath) + "?name=" + url.QueryEscape(src.Name), Quiet: true},
		{Label: labelRemove, AccessibleName: "Remove " + src.Name, Href: a.path(sourceRemovePath), Post: true, Quiet: true, Field: fieldName, Value: src.Name},
	}})
	return row
}

// sourceCap is the most applicants an ad from one board may have.
func (a *app) sourceCap(row, name string, ws store.WorkspaceSettings) control {
	return typed(post{ID: row + "-limit", Row: row, Action: a.path(sourceCapPath), Hidden: []hiddenField{{Name: fieldName, Value: name}}},
		typedInput{Value: capText(ws, name), Lead: "Skip ads with more than", Unit: "applicants", Label: "Applicant limit for " + name, Number: true})
}

// capText is a board's applicant limit as typed, or "" for none. Names match in any case.
func capText(ws store.WorkspaceSettings, source string) string {
	for name, most := range ws.Rules.MaxApplicants {
		if strings.EqualFold(name, source) {
			return strconv.Itoa(most)
		}
	}
	return ""
}

func sourceChoiceLabel(choices []choice, value string) string {
	for _, option := range choices {
		if option.Value == value {
			return option.Label
		}
	}
	return ""
}

// sourceHow says how a board is read, in words.
func sourceHow(src store.Source) string {
	switch src.Type {
	case store.SourceAPI:
		return "Read through the " + src.Platform + " API, " + plural(len(src.Targets), "company", "companies") + "."
	case store.SourceBrowser:
		return "Read in a browser."
	}
	return "Checked by hand."
}

func sourceAccessLabel(access string) string {
	switch access {
	case "works":
		return "Reachable"
	case "403":
		return "Refuses automatic visits (403)"
	case "login wall":
		return "Needs you to sign in"
	case "cloudflare":
		return "Blocked by a Cloudflare check"
	default:
		return "Not checked yet"
	}
}

// onOff is whether something is on, in words; switchValue is the same as a form sends it.
func onOff(on bool) string {
	if on {
		return "On"
	}
	return labelOff
}

func switchValue(on bool) string { return strings.ToLower(onOff(on)) }

// sourceForm is the add and edit dialog of a Source, opening with src's values. old is the
// name it had, empty while adding.
func (a *app) sourceForm(title, old string, src store.Source, rev store.Revision, errMsg, conflict string) settingsForm {
	choices := func(values ...string) []choice {
		out := make([]choice, len(values))
		for i, v := range values {
			out[i] = choice{Value: v, Label: v}
		}
		return out
	}
	name := field{ID: "source-name", Name: fieldName, Label: "Name", Value: src.Name, Placeholder: "linkedin", Required: true}
	platform := field{ID: "source-platform", Name: "platform", Label: "API platform", Value: src.Platform,
		Placeholder: "greenhouse", Hint: "api only: " + strings.Join(store.SourcePlatforms, ", ")}
	targets := field{ID: "source-targets", Name: "targets", Label: "API targets", Value: strings.Join(src.Targets, ", "),
		Placeholder: "cultureamp, buildkite", Hint: "api only · comma-separated"}
	sourceURL := field{ID: "source-url", Name: "url", Label: "Listing URL", Value: src.URL, Placeholder: "https://…",
		Hint: "the search page, for browser or manual"}
	typeBox := selectBox{ID: "source-type", Name: "type", Label: "Type", Options: choices(store.SourceTypes...), Selected: src.Type}
	kindBox := selectBox{ID: "source-kind", Name: "kind", Label: "What it is",
		Options: append([]choice{{Label: "Use platform default"}}, sourceKindChoices...), Selected: src.Kind,
		Hint: "Shows as Not set when the platform has no default."}
	accessBox := selectBox{ID: "source-access", Name: "access", Label: "Access",
		Options: choices(store.SourceAccess...), Selected: src.AccessText()}
	if old != "" && src.Access == "" {
		// A Source the Owner never tested has no access key; saving it must not add one.
		accessBox.Options = append([]choice{{Value: "", Label: "not set"}}, accessBox.Options...)
		accessBox.Selected = ""
	}
	// The refusal goes under the field it names, as the design shows it, so the form never
	// says the same thing twice.
	switch {
	case strings.Contains(errMsg, "platform"):
		platform.Error = errMsg
	case strings.Contains(errMsg, "type must"):
		typeBox.Error = errMsg
	case strings.Contains(errMsg, "kind must"):
		kindBox.Error = errMsg
	case strings.Contains(errMsg, "access must"):
		accessBox.Error = errMsg
	case errMsg != "":
		name.Error = errMsg
	}
	return settingsForm{
		Title: title, Action: a.path("/settings/source/save"),
		Fields:   []field{name, platform, targets, sourceURL},
		Selects:  []selectBox{typeBox, kindBox, accessBox},
		Hidden:   []hiddenField{{Name: "old", Value: old}, {Name: hiddenRevision, Value: string(rev)}},
		Actions:  dialogActions{Commit: "Save job board"},
		Conflict: conflict,
	}
}

// sourceNewHandler serves GET /settings/source/new.
func (a *app) sourceNewHandler(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, rev, err := a.workspace.SettingsRevision()
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		draw(w, t, "settings-form", a.sourceForm("Add a job board", "", store.Source{Type: store.SourceBrowser}, rev, "", ""))
	}
}

// sourceEditHandler serves GET /settings/source/edit?name=….
func (a *app) sourceEditHandler(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ws, rev, err := a.workspace.SettingsRevision()
		if err != nil || ws.Err != nil {
			a.formError(w, t, err, ws.Err)
			return
		}
		src, ok := findSource(ws, r.URL.Query().Get(fieldName))
		if !ok {
			draw(w, t, "feedback", feedback{Message: noSuchSource})
			return
		}
		draw(w, t, "settings-form", a.sourceForm("Edit "+src.Name, src.Name, src, rev, "", ""))
	}
}

// saveSource is POST /settings/source/save: an add when old is empty, an edit otherwise.
func (a *app) saveSource(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if tooMuchText(w, r) {
			return
		}
		old := strings.TrimSpace(r.FormValue("old"))
		src := formSource(r)
		rev, err := a.settingsRevision(r)
		if err != nil {
			keepForm(w, err.Error())
			return
		}
		back, err := a.workspace.Expect(rev).Undoable(func(s *store.Store) error {
			if old == "" {
				return s.AddSource(src)
			}
			return s.UpdateSource(old, src)
		}, staleSource(src.Name))
		if err != nil {
			a.refuseSource(w, r, t, old, src, rev, err)
			return
		}
		done := saved{ID: sourceID(src.Name), Message: "Added " + src.Name, Undo: src.Name + " removed", Back: back}
		if old != "" {
			done.Message, done.Undo = "Saved "+src.Name, old+" as it was"
		}
		a.answerSaved(w, r, t, settingsView{Page: pageJobBoards}, done)
	}
}

// staleSource is why the Undo of a change to a Source is refused.
func staleSource(name string) string {
	return name + " has been changed, used, renamed, added or removed since, so nothing was undone. Check it on the Job boards page."
}

// refuseSource shows the Source form again with the typed values and, when the file
// changed under the form, a note of what is on disk.
func (a *app) refuseSource(w http.ResponseWriter, r *http.Request, t *template.Template, old string, src store.Source, rev store.Revision, err error) {
	title := "Add a job board"
	if old != "" {
		title = "Edit " + old
	}
	conflict := ""
	if err == store.ErrWorkspaceChanged {
		conflict = "Your settings changed while you were editing. Close this and open it again to see them."
	}
	draw(w, t, "settings-form", asTyped(a.sourceForm(title, old, src, rev, err.Error(), conflict), r))
}

// sourceChange is what every POST for one board starts from: the settings, a Store that
// writes only while they stand, and the board named. ok is false once it has answered.
func (a *app) sourceChange(w http.ResponseWriter, r *http.Request, t *template.Template) (ws store.WorkspaceSettings, expected *store.Store, src store.Source, ok bool) {
	ws, expected, err := a.currentSettings()
	if err != nil {
		a.formError(w, t, err, nil)
		return ws, expected, src, false
	}
	if src, ok = findSource(ws, r.FormValue(fieldName)); !ok {
		draw(w, t, "feedback", feedback{Message: noSuchSource})
	}
	return ws, expected, src, ok
}

// toggleSource is POST /settings/source/toggle: it turns one board on or off, as value says.
// It never changes anything else.
func (a *app) toggleSource(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, expected, src, ok := a.sourceChange(w, r, t)
		if !ok {
			return
		}
		on := r.FormValue(fieldValue) == switchValue(true)
		back, err := expected.Undoable(func(s *store.Store) error { return s.SetSourceEnabled(src.Name, on) }, staleSource(src.Name))
		if err != nil {
			refuse(w, t, sourceID(src.Name), err)
			return
		}
		a.answerSaved(w, r, t, settingsView{Page: pageJobBoards}, saved{ID: sourceID(src.Name),
			Message: "Turned " + switchValue(on) + " " + src.Name, Undo: src.Name + " back " + switchValue(!on),
			Back: back})
	}
}

// saveSourceCap is POST /settings/source/limit: the most applicants an ad from one board may
// have. Empty text lifts the limit. The board need not be listed any more.
func (a *app) saveSourceCap(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		ws, expected, err := a.currentSettings()
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		name := r.FormValue(fieldName)
		id, was := sourceID(name), capText(ws, name)
		if overtaken(r, was) {
			refuseOvertaken(w, t, post{ID: id + "-limit", Row: id}, was, was)
			return
		}
		text := strings.TrimSpace(r.FormValue(fieldValue))
		most, err := strconv.Atoi(cmp.Or(text, "0"))
		if err != nil || most < 0 || (most == 0 && text != "") {
			refuse(w, t, id, errors.New("enter a whole number above 0, or leave it empty for no limit"))
			return
		}
		back, err := expected.Undoable(func(s *store.Store) error { return s.SetApplicantCap(name, most) }, staleSetting)
		if err != nil {
			refuse(w, t, id, err)
			return
		}
		a.answerSaved(w, r, t, settingsView{Page: pageJobBoards}, saved{ID: id, Message: "Saved the applicant limit for " + name,
			Undo: "Applicant limit for " + name + " back to " + cmp.Or(was, "none"),
			Back: back})
	}
}

// removeSource is POST /settings/source/remove: it takes a board off the registry and offers
// Undo, which puts every key it had back.
func (a *app) removeSource(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		_, expected, src, ok := a.sourceChange(w, r, t)
		if !ok {
			return
		}
		back, err := expected.Undoable(func(s *store.Store) error { return s.RemoveSource(src.Name) }, staleSource(src.Name))
		if err != nil {
			refuse(w, t, sourceID(src.Name), err)
			return
		}
		a.answerSaved(w, r, t, settingsView{Page: pageJobBoards}, saved{ID: sourceID(src.Name), Message: "Removed " + src.Name,
			Undo: src.Name + " restored", Back: back})
	}
}

// checkSource is POST /settings/source/check: it fetches one board in Go through the Sweep's
// guarded transport, refusing local and private addresses, bounded in time and writing
// nothing. It says beside the board what it found.
func (a *app) checkSource(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.FormValue(fieldName)
		check, err := a.fetcher.CheckSource(r.Context(), a.workspace, name)
		if err != nil {
			refuse(w, t, sourceID(name), err)
			return
		}
		msg := check.Name + ": " + check.Access
		if check.OK {
			msg += " · " + plural(check.Count, "job", "jobs")
		}
		if check.Note != "" {
			msg += " · " + check.Note
		}
		draw(w, t, "setting-refused", refusal{ID: sourceID(name), Note: msg})
	}
}

// formSource is the Source a saved Settings form describes.
func formSource(r *http.Request) store.Source {
	return store.Source{
		Name:     strings.TrimSpace(r.FormValue(fieldName)),
		Type:     r.FormValue("type"),
		Kind:     r.FormValue("kind"),
		Platform: strings.TrimSpace(r.FormValue("platform")),
		Targets:  store.SplitPlaces(r.FormValue("targets")),
		URL:      strings.TrimSpace(r.FormValue("url")),
		Access:   r.FormValue("access"),
	}
}

// findSource is the named Source of a registry, matched ignoring case.
func findSource(ws store.WorkspaceSettings, name string) (store.Source, bool) {
	for _, src := range ws.SourceList {
		if strings.EqualFold(src.Name, strings.TrimSpace(name)) {
			return src, true
		}
	}
	return store.Source{}, false
}
