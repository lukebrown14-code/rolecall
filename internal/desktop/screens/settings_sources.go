package screens

import (
	"encoding/json"
	"html/template"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// Sources: the registry the Sweep reads. The list, add, edit, enable, disable, remove and
// check. Saving a Source rewrites its form fields in place and never changes whether it is
// on; every key rolecall does not know is kept (store.UpdateSource).

// sourceRows are the Sources group's rows: each Source with its actions, then the add
// button (page.Add).
func (a *app) sourceRows(ws store.WorkspaceSettings) []settingRow {
	rows := make([]settingRow, len(ws.SourceList))
	for i, src := range ws.SourceList {
		remove := rowAction{Label: labelRemove, Href: a.path("/settings/source/remove"), Post: true, Field: fieldName, Value: src.Name}
		rows[i] = settingRow{
			Label:  src.Name,
			Value:  onOff(src.On()),
			Detail: sourceDetail(src),
			Access: sourceAccessLabel(src.Access),
			Remove: &remove,
			Actions: []rowAction{
				a.editAction(a.path("/settings/source/edit") + "?name=" + urlQueryEscape(src.Name)),
				{Label: sourceToggleVerb(src), Href: a.path("/settings/source/toggle"), Post: true, Field: fieldName, Value: src.Name},
				{Label: "Check access", Href: a.path("/settings/source/check"), Post: true, Field: fieldName, Value: src.Name,
					Indicator: "check-" + itoa(i), Progress: "Checking " + src.Name + "…"},
			},
		}
	}
	return rows
}

// sourceDetail describes the registry entry independently of its on/off state and access.
func sourceDetail(src store.Source) string {
	if src.Type == store.SourceAPI {
		return strings.Join([]string{src.Type, src.Platform, plural(len(src.Targets), "target", "targets")}, " · ")
	}
	return src.Type
}

func sourceAccessLabel(access string) string {
	switch access {
	case "works":
		return "Reachable"
	case "403":
		return "Forbidden (403)"
	case "login wall":
		return "Sign-in required"
	case "cloudflare":
		return "Cloudflare challenge"
	default:
		return "Unknown"
	}
}

// onOff is whether a Source is on, as its row reads.
func onOff(on bool) string {
	if on {
		return "On"
	}
	return labelOff
}

// sourceToggleVerb is what the toggle action does: "Turn off" or "Turn on".
func sourceToggleVerb(src store.Source) string {
	if src.On() {
		return "Turn off"
	}
	return "Turn on"
}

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
	case strings.Contains(errMsg, "access must"):
		accessBox.Error = errMsg
	case errMsg != "":
		name.Error = errMsg
	}
	return settingsForm{
		Title: title, Action: a.path("/settings/source/save"),
		Fields:   []field{name, platform, targets, sourceURL},
		Selects:  []selectBox{typeBox, accessBox},
		Hidden:   []hiddenField{{Name: "old", Value: old}, {Name: hiddenRevision, Value: string(rev)}},
		Actions:  dialogActions{Commit: "Save source"},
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
		draw(w, t, "settings-form", a.sourceForm("Add a Source", "", store.Source{Type: store.SourceBrowser}, rev, "", ""))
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
		draw(w, t, "settings-form", a.sourceForm("Edit Source "+src.Name, src.Name, src, rev, "", ""))
	}
}

// saveSource is POST /settings/source/save: an add when old is empty, an edit otherwise.
func (a *app) saveSource(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		old := strings.TrimSpace(r.FormValue("old"))
		src := formSource(r)
		rev, err := a.settingsRevision(r)
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		// The Source as it was, so an edit can be undone with its own fields back.
		var previous store.Source
		if old != "" {
			ws, err := a.workspace.Settings()
			if err != nil {
				a.formError(w, t, err, nil)
				return
			}
			previous, _ = findSource(ws, old)
		}
		expected := a.workspace.Expect(rev)
		if old == "" {
			err = expected.AddSource(src)
		} else {
			err = expected.UpdateSource(old, src)
		}
		if err != nil {
			a.refuseSource(w, t, old, src, rev, err)
			return
		}
		title := "Added Source " + src.Name
		var undo *undoAction
		if old == "" {
			undo = a.undoLog.record("Source "+src.Name+" removed", a.undoRemoveSource(src.Name))
		} else {
			title = "Saved Source " + src.Name
			// Undo looks the entry up by the name it has now and puts its old fields back,
			// the name included, so a rename is undone too.
			undo = a.undoLog.record("Source "+old+" as it was", a.undoSource(src.Name, previous))
		}
		a.answerSettings(w, t, groupSources, feedback{Message: title, Undo: undo})
	}
}

// refuseSource shows the Source form again with the typed values and, when the file
// changed under the form, a note of what is on disk.
func (a *app) refuseSource(w http.ResponseWriter, t *template.Template, old string, src store.Source, rev store.Revision, err error) {
	title := "Add a Source"
	if old != "" {
		title = "Edit Source " + old
	}
	conflict := ""
	if err == store.ErrWorkspaceChanged {
		conflict = "workspace.json changed while you were editing. Reload the form and try again."
	}
	draw(w, t, "settings-form", a.sourceForm(title, old, src, rev, err.Error(), conflict))
}

// toggleSource is POST /settings/source/toggle: it turns one Source off or on, and offers
// Undo. It never changes anything else.
func (a *app) toggleSource(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.FormValue(fieldName)
		ws, err := a.workspace.Settings()
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		src, ok := findSource(ws, name)
		if !ok {
			draw(w, t, "feedback", feedback{Message: noSuchSource})
			return
		}
		rev, err := a.settingsRevision(r)
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		on := !src.On()
		if err := a.workspace.Expect(rev).SetSourceEnabled(src.Name, on); err != nil {
			a.answerSettings(w, t, groupSources, feedback{Message: err.Error()})
			return
		}
		word := map[bool]string{true: "on", false: valueOff}
		a.answerSettings(w, t, groupSources, feedback{Message: "Turned " + word[on] + " " + src.Name,
			Undo: a.undoLog.record(src.Name+" back "+word[!on], a.undoSetEnabled(src.Name, !on))})
	}
}

// removeSource is POST /settings/source/remove: it takes a Source off the registry and
// offers Undo, which puts every key it had back.
func (a *app) removeSource(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.FormValue(fieldName)
		ws, err := a.workspace.Settings()
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		if _, ok := findSource(ws, name); !ok {
			draw(w, t, "feedback", feedback{Message: noSuchSource})
			return
		}
		raw, err := a.workspace.SourcesRaw()
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		rev, err := a.settingsRevision(r)
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		if err := a.workspace.Expect(rev).RemoveSource(name); err != nil {
			a.answerSettings(w, t, groupSources, feedback{Message: err.Error()})
			return
		}
		a.answerSettings(w, t, groupSources, feedback{Message: "Removed Source " + name,
			Undo: a.undoLog.record("Source "+name+" restored", a.undoRestoreSources(raw))})
	}
}

// checkSource is POST /settings/source/check: it fetches one Source in Go through the
// Sweep's guarded transport, refusing local and private addresses, bounded in time and
// writing nothing. It reports the access and the count in words.
func (a *app) checkSource(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.FormValue(fieldName)
		check, err := a.fetcher.CheckSource(r.Context(), a.workspace, name)
		if err != nil {
			a.answerSettings(w, t, groupSources, feedback{Message: err.Error()})
			return
		}
		msg := check.Name + ": " + check.Access
		if check.OK {
			msg += " · " + plural(check.Count, "job", "jobs")
		}
		if check.Note != "" {
			msg += " · " + check.Note
		}
		a.answerSettings(w, t, groupSources, feedback{Message: msg})
	}
}

// formSource is the Source a saved Settings form describes.
func formSource(r *http.Request) store.Source {
	return store.Source{
		Name:     strings.TrimSpace(r.FormValue(fieldName)),
		Type:     r.FormValue("type"),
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

// undoSetEnabled puts a Source's on/off state back.
func (a *app) undoSetEnabled(name string, on bool) func() error {
	return func() error {
		rev, err := a.workspace.WorkspaceRevision()
		if err != nil {
			return err
		}
		return a.workspace.Expect(rev).SetSourceEnabled(name, on)
	}
}

// undoRemoveSource takes a Source added by mistake back off the registry.
func (a *app) undoRemoveSource(name string) func() error {
	return func() error {
		rev, err := a.workspace.WorkspaceRevision()
		if err != nil {
			return err
		}
		return a.workspace.Expect(rev).RemoveSource(name)
	}
}

// undoSource rewrites a Source's form fields as they were, looking the entry up by the
// name it has now and keeping its other keys.
func (a *app) undoSource(name string, was store.Source) func() error {
	return func() error {
		rev, err := a.workspace.WorkspaceRevision()
		if err != nil {
			return err
		}
		return a.workspace.Expect(rev).UpdateSource(name, was)
	}
}

// undoRestoreSources puts the whole sources registry back as it was, every key and its
// order included.
func (a *app) undoRestoreSources(raw json.RawMessage) func() error {
	return func() error {
		rev, err := a.workspace.WorkspaceRevision()
		if err != nil {
			return err
		}
		return a.workspace.Expect(rev).SetSourcesRaw(raw)
	}
}

// urlQueryEscape escapes a name that goes in a query, never a path.
func urlQueryEscape(s string) string { return url.QueryEscape(s) }

// itoa is strconv.Itoa for the row's indicator id.
func itoa(n int) string { return strconv.Itoa(n) }
