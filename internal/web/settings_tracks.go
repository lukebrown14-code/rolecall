package web

import (
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"slices"
	"strconv"
	"strings"

	configfile "github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

const (
	labelAddTrack = "+ add a Track"
	notSuchTrack  = "There is no such Track."
)

// trackingSettings lists the Tracks, the ones only Applications name, then Follow-up due
// after. A config.toml that cannot be read still shows the Tracks, with the reason on the
// Follow-up row.
func (a *app) trackingSettings(page *settingsPage, ws store.WorkspaceSettings) {
	counts, _ := a.workspace.TrackUseAll()
	apps, _ := a.applications(false)
	paused, err := a.workspace.PausedTracks()
	if err != nil {
		page.Error = &errorState{Heading: "Tracks unavailable", Reason: err.Error()}
		return
	}
	var roles []store.TargetRole
	if a.workspace.ManagesTrackDiscovery() {
		roles, err = a.workspace.TargetRoles()
		if err != nil {
			page.Error = &errorState{Heading: "Roles unavailable", Reason: err.Error()}
			return
		}
	}
	rows := a.trackRows(ws.Tracks, counts, apps, paused, roles)
	// The Add button draws among the rows, before the Reminders heading, as the design has it.
	rows = append(rows, settingRow{Add: true, Actions: []rowAction{{Label: labelAddTrack, Href: a.path("/settings/track/new")}}})
	cfg, err := a.machineConfig()
	rows = append(rows, a.followUpRow(cfg, err))
	if err == nil {
		for _, set := range configSettings {
			if set.alert != nil {
				rows = append(rows, settingRow{Label: set.Label, Value: configDisplay(set, configRaw(set, cfg)), Actions: []rowAction{a.editAction(a.configHref(set.Key))}})
			}
		}
	}
	page.Rows = rows
	if len(ws.Tracks) == 0 && len(offListTracks(ws.Tracks, counts)) == 0 {
		page.Empty = "No Tracks yet. A Track groups related roles, such as Data or Platform; Leads and Applications each belong to one."
	}
}

// trackRows are one row per Track with its actions, then the Tracks only Applications name.
func (a *app) trackRows(tracks []string, counts map[string]int, apps []store.Application, paused map[string]bool, roles []store.TargetRole) []settingRow {
	rows := make([]settingRow, 0, len(tracks)+1)
	for i, t := range tracks {
		actions := []rowAction{a.trackRenameAction(t)}
		var more []rowAction
		if i > 0 {
			actions = append(actions, a.trackMoveAction(t))
		}
		remove := a.trackRemoveAction(t, counts[t] > 0)
		value := plural(counts[t], "application", "applications") + trackBreakdown(t, counts[t], apps)
		if paused != nil && a.workspace.ManagesTrackDiscovery() {
			label := "Pause search"
			if paused[t] {
				label = "Resume search"
				value += " · Paused"
			}
			actions = append(actions, rowAction{Label: label, Post: true, Field: fieldName, Value: t,
				Href: a.path("/settings/track/state") + "?paused=" + strconv.FormatBool(!paused[t])})
			for _, category := range searchPreferenceCategories {
				more = append(more, a.searchPreferenceAction(t, category.Key, category.Label))
			}
			roleURL := a.path(trackRolePath) + "?name=" + urlQueryEscape(t)
			more = append(more, rowAction{Label: "Add role", Href: roleURL},
				rowAction{Label: "Edit positioning", Href: a.path(trackPositioningPath) + "?name=" + urlQueryEscape(t)})
			for _, role := range roles {
				if role.Track == t && len(role.Titles) > 0 {
					more = append(more, rowAction{Label: "Edit " + role.Titles[0], Href: roleURL + "&" + roleIDField + "=" + urlQueryEscape(role.ID)})
				}
			}
		}
		rows = append(rows, settingRow{Label: t, Value: value, Actions: actions, MoreActions: more, Remove: &remove})
	}
	for _, t := range offListTracks(tracks, counts) {
		rows = append(rows, settingRow{Label: t, Value: plural(counts[t], "application", "applications") + " · not listed",
			Detail:  "Applications use this Track, but " + settingsFileName + " does not list it.",
			Actions: []rowAction{{Label: "Add to Tracks", Href: a.path("/settings/track/adopt"), Post: true, Field: fieldName, Value: t}}})
	}
	return rows
}

// offListTracks are the Tracks Applications use that workspace.json does not list, in name
// order. A Track with no Application at all is not one: there is no name to add.
func offListTracks(tracks []string, counts map[string]int) []string {
	var out []string
	for t, n := range counts {
		if t != "" && n > 0 && !slices.Contains(tracks, t) {
			out = append(out, t)
		}
	}
	slices.Sort(out)
	return out
}

// followUpRow is the config.toml Follow-up period as the Tracking group shows it.
func (a *app) followUpRow(cfg configfile.Config, err error) settingRow {
	row := settingRow{Label: labelFollowUp, Section: "Reminders"}
	switch {
	case err != nil:
		row.Value = notSet
		row.Warning = configProblemText(err)
	default:
		row.Value = strconv.Itoa(cfg.FollowUpDays)
		row.Unit = daysUnit(cfg.FollowUpDays)
		row.Origin = settingOrigin(configFileName, cfg.FollowUpDaysSource == configfile.SourceConfig)
		row.Warning = configWarning(cfg, cfgKeyFollowUp)
		row.Actions = []rowAction{a.editAction(a.configHref(cfgKeyFollowUp))}
	}
	return row
}

// daysUnit is "day" for one, "days" otherwise.
func daysUnit(n int) string {
	if n == 1 {
		return "day"
	}
	return unitDays
}

// trackRenameAction opens a Track's rename dialog.
func (a *app) trackRenameAction(name string) rowAction {
	return rowAction{Label: "Rename", Href: a.path("/settings/track/rename") + "?" + fieldName + "=" + urlQueryEscape(name)}
}

// trackMoveAction moves a Track one place up, so the list can be reordered.
func (a *app) trackMoveAction(name string) rowAction {
	return rowAction{Label: "Move up", Href: a.path("/settings/track/move"), Post: true, Field: fieldName, Value: name}
}

// labelRemove is the row action that takes a Track or a Source away.
const labelRemove = "Remove"

// trackRemoveAction takes a Track off the list. A Track Applications still carry cannot go,
// so its Remove opens the Track in use dialog instead of posting.
func (a *app) trackRemoveAction(name string, inUse bool) rowAction {
	if inUse {
		return rowAction{Label: labelRemove, Href: a.path("/settings/track/in-use") + "?" + fieldName + "=" + urlQueryEscape(name)}
	}
	return rowAction{Label: labelRemove, Href: a.path("/settings/track/remove"), Post: true, Field: fieldName, Value: name}
}

// trackBreakdown is how a Track's count adds up, so the number matches the lists and the
// rename dialog: " · 9 active · 2 closed · 2 dismissed · 1 unreadable". Closed is Rejected
// or Withdrawn, as the Pipeline screen's Closed view holds them; an unreadable meta.yml is
// counted by its raw Track. Applications the lists do not hold (archived) stay in active,
// as the use count has them. "" while nothing is known of the Track.
func trackBreakdown(track string, use int, apps []store.Application) string {
	closed, dismissed, unreadable := 0, 0, 0
	for _, x := range apps {
		if x.Track != track {
			continue
		}
		switch {
		case x.Malformed != nil:
			unreadable++
		case x.Status == store.StatusRejected, x.Status == store.StatusWithdrawn:
			closed++
		case x.Status == store.StatusDismissed:
			dismissed++
		}
	}
	closed = min(closed, use)
	dismissed = min(dismissed, use-closed)
	unreadable = min(unreadable, use-closed-dismissed)
	out := " · " + strconv.Itoa(use-closed-dismissed-unreadable) + " active"
	for _, part := range []struct {
		n     int
		label string
	}{{closed, "closed"}, {dismissed, "dismissed"}, {unreadable, "unreadable"}} {
		if part.n > 0 {
			out += " · " + strconv.Itoa(part.n) + " " + part.label
		}
	}
	return out
}

// trackInUseView is the dialog that says why a Track cannot be removed and where its
// Applications are.
type trackInUseView struct {
	Title, Text, Includes, ViewHref string
}

// trackShown is how many Applications the Track in use dialog names before "and n more".
const trackShown = 3

// trackInUseHandler serves GET /settings/track/in-use?name=…: the Track in use dialog, with
// the first Applications on the Track and a button that lists them all.
func (a *app) trackInUseHandler(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimSpace(r.URL.Query().Get(fieldName))
		ws, err := a.workspace.Settings()
		if err != nil || ws.Err != nil {
			a.formError(w, t, err, ws.Err)
			return
		}
		if !slices.Contains(ws.Tracks, name) {
			draw(w, t, "feedback", feedback{Message: notSuchTrack})
			return
		}
		use, err := a.workspace.TrackUse(name)
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		if use == 0 {
			draw(w, t, "feedback", feedback{Message: name + " is not used by any Application."})
			return
		}
		apps, _ := a.applications(false)
		draw(w, t, "settings-track-in-use", a.trackInUse(name, use, apps))
	}
}

// trackInUse words the Track in use dialog: "SWE · 14 applications including A, B and C",
// then what the lists do not show at first sight (Dismissed, unreadable, archived).
func (a *app) trackInUse(track string, use int, apps []store.Application) trackInUseView {
	var names []string
	listed, dismissed, unreadable := 0, 0, 0
	for _, x := range apps {
		if x.Track != track {
			continue
		}
		listed++
		switch {
		case x.Malformed != nil:
			unreadable++
			continue
		case x.Status == store.StatusDismissed:
			dismissed++
		}
		names = append(names, applicationName(x))
	}
	text := track + " · " + plural(use, "application", "applications")
	if shown := names[:min(len(names), trackShown)]; len(shown) > 0 {
		text += " including " + joinWords(shown)
		if more := use - len(shown); more > 0 {
			text += " and " + strconv.Itoa(more) + " more"
		}
	}
	var includes []string
	if dismissed > 0 {
		includes = append(includes, strconv.Itoa(dismissed)+" Dismissed")
	}
	if unreadable > 0 {
		includes = append(includes, strconv.Itoa(unreadable)+" unreadable")
	}
	if archived := use - listed; archived > 0 {
		includes = append(includes, strconv.Itoa(archived)+" archived")
	}
	view := trackInUseView{Title: "Track in use", Text: text + ". Move them to another Track before removing it.",
		ViewHref: a.address(searchScreen, listState{track: trackPrefix + track})}
	if len(includes) > 0 {
		view.Includes = "Includes " + strings.Join(includes, ", ") + "."
	}
	return view
}

// applicationName names an Application in a sentence: its company and title.
func applicationName(x store.Application) string {
	switch {
	case x.Company == "":
		return x.Title
	case x.Title == "":
		return x.Company
	}
	return x.Company + " · " + x.Title
}

// joinWords is a list as words: "A", "A and B", "A, B and C".
func joinWords(items []string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	}
	return strings.Join(items[:len(items)-1], ", ") + " and " + items[len(items)-1]
}

// trackNameForm is the Add a Track and the refused Rename dialog: one Name field.
func (a *app) trackNameForm(title, action, value, errMsg string) settingsForm {
	f := field{ID: "track-name", Name: fieldName, Label: "Name", Value: value, Placeholder: "Data, Platform", Required: true}
	if errMsg != "" {
		f.Error = errMsg
	}
	return settingsForm{Title: title, Action: action, Fields: []field{f}, Actions: dialogActions{Commit: commitFor(action)}}
}

// commitFor is the commit button of a Track form.
func commitFor(action string) string {
	if strings.HasSuffix(action, "/rename") {
		return "Review rename"
	}
	return "Add Track"
}

// trackNewHandler serves GET /settings/track/new.
func (a *app) trackNewHandler(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		draw(w, t, "settings-form", a.trackNameForm("Add a Track", a.path("/settings/track/add"), "", ""))
	}
}

// addTrack is POST /settings/track/add: a new Track, appended. A name workspace.json would
// refuse, such as a case twin of one already listed, is refused with nothing written.
func (a *app) addTrack(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimSpace(r.FormValue(fieldName))
		ws, err := a.workspace.Settings()
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		if ws.Err != nil {
			a.formError(w, t, nil, ws.Err)
			return
		}
		if err := addTrackRefusal(name, ws.Tracks); err != nil {
			draw(w, t, "settings-form", a.trackNameForm("Add a Track", a.path("/settings/track/add"), name, err.Error()))
			return
		}
		rev, err := a.settingsRevision(r)
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		tracks := append(slices.Clone(ws.Tracks), name)
		if err := a.workspace.Expect(rev).SetTracks(tracks); err != nil {
			draw(w, t, "settings-form", a.trackNameForm("Add a Track", a.path("/settings/track/add"), name, err.Error()))
			return
		}
		a.answerSettings(w, t, groupTracking, feedback{Message: "Added Track " + name,
			Undo: a.undoLog.record("Track "+name+" removed", a.undoTracks(ws.Tracks))})
	}
}

// addTrackRefusal is why a Track may not be appended to tracks, or nil.
func addTrackRefusal(name string, tracks []string) error {
	if err := store.ValidTrackName(name, tracks); err != nil {
		return err
	}
	return store.ValidTrackList(append(slices.Clone(tracks), name))
}

// trackRenameHandler serves GET /settings/track/rename?name=….
func (a *app) trackRenameHandler(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.URL.Query().Get(fieldName)
		ws, err := a.workspace.Settings()
		if err != nil || ws.Err != nil {
			a.formError(w, t, err, ws.Err)
			return
		}
		if !slices.Contains(ws.Tracks, name) {
			draw(w, t, "feedback", feedback{Message: notSuchTrack})
			return
		}
		draw(w, t, "settings-form", a.renameForm(name, name, ""))
	}
}

// renameForm is a Track's rename dialog, which goes on to a review before anything is
// written.
func (a *app) renameForm(old, value, errMsg string) settingsForm {
	f := field{ID: "track-name", Name: fieldName, Label: "New name", Value: value, Required: true}
	if errMsg != "" {
		f.Error = errMsg
	}
	return settingsForm{Title: "Rename Track " + old, Action: a.path("/settings/track/rename"),
		Fields: []field{f}, Hidden: []hiddenField{{Name: fieldOld, Value: old}},
		Actions: dialogActions{Commit: "Review rename"}}
}

// renameTrack is POST /settings/track/rename. Without confirm it reviews what the rename
// will touch; with confirm it rewrites every meta.yml on the Track through internal/store.
// A name workspace.json would refuse is refused with nothing written.
func (a *app) renameTrack(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		old := strings.TrimSpace(r.FormValue(fieldOld))
		name := strings.TrimSpace(r.FormValue(fieldName))
		ws, err := a.workspace.Settings()
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		if ws.Err != nil {
			a.formError(w, t, nil, ws.Err)
			return
		}
		if !slices.Contains(ws.Tracks, old) {
			draw(w, t, "feedback", feedback{Message: notSuchTrack})
			return
		}
		others := slices.DeleteFunc(slices.Clone(ws.Tracks), func(t string) bool { return t == old })
		if err := store.ValidTrackName(name, others); err != nil {
			draw(w, t, "settings-form", a.renameForm(old, name, err.Error()))
			return
		}
		if r.FormValue("confirm") == "" {
			impact, err := a.workspace.TrackRenameImpact(old)
			if err != nil {
				a.formError(w, t, err, nil)
				return
			}
			draw(w, t, "settings-form", a.renameConfirmForm(old, name, impact))
			return
		}
		res, err := a.workspace.RenameTrack(old, name)
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		a.snapshot.drop()
		a.hub.broadcast(fullRefresh)
		a.answerSettings(w, t, groupTracking, feedback{Message: renameSaved(old, name, res)})
	}
}

// renameConfirmForm says what the rename will change before it commits. The rename cannot
// be undone, so it carries no Undo.
func (a *app) renameConfirmForm(old, name string, impact store.RenameImpact) settingsForm {
	note := renameImpactLine(impact.Applications)
	if impact.Roles {
		note += " jobs/roles.json: its roles on " + old + " move to " + name + "."
	}
	note += " Folders stay where they are, under jobs/" + old + "/. This cannot be undone."
	if a.workspace.ManagesTrackDiscovery() {
		note = fmt.Sprintf("%s will show the new Track name. Related roles, Documents and history stay linked.",
			plural(impact.Applications, "Application", "Applications"))
	}
	return settingsForm{Title: "Rename Track " + old, Action: a.path("/settings/track/rename"),
		Note:    note,
		Hidden:  []hiddenField{{Name: fieldOld, Value: old}, {Name: fieldName, Value: name}, {Name: "confirm", Value: "1"}},
		Actions: dialogActions{Commit: "Rename Track"}}
}

// renameImpactLine is how many Applications a rename rewrites, with the verb agreeing.
func renameImpactLine(n int) string {
	if n == 1 {
		return "1 Application changes its Track, archived ones included."
	}
	return fmt.Sprintf("%d Applications change their Track, archived ones included.", n)
}

// renameSaved names what a rename changed, and any malformed meta.yml it left to fix.
func renameSaved(old, name string, res store.RenameResult) string {
	msg := fmt.Sprintf("Renamed %s to %s (%s)", old, name, plural(res.Applications, "Application", "Applications"))
	if len(res.Skipped) > 0 {
		msg += " · " + plural(len(res.Skipped), "unreadable Application skipped", "unreadable Applications skipped")
	}
	return msg
}

// adoptTrack is POST /settings/track/adopt: it lists a Track Applications already use, so
// it can be filtered by and renamed like any other. Every refusal writes nothing.
func (a *app) adoptTrack(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimSpace(r.FormValue(fieldName))
		ws, err := a.workspace.Settings()
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		if ws.Err != nil {
			a.formError(w, t, nil, ws.Err)
			return
		}
		if err := addTrackRefusal(name, ws.Tracks); err != nil {
			a.answerSettings(w, t, groupTracking, feedback{Message: "Can't list " + name + ": " + err.Error()})
			return
		}
		rev, err := a.settingsRevision(r)
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		tracks := append(slices.Clone(ws.Tracks), name)
		if err := a.workspace.Expect(rev).SetTracks(tracks); err != nil {
			a.answerSettings(w, t, groupTracking, feedback{Message: err.Error()})
			return
		}
		a.answerSettings(w, t, groupTracking, feedback{Message: "Added Track " + name,
			Undo: a.undoLog.record("Track "+name+" off the list again", a.undoTracks(ws.Tracks))})
	}
}

// moveTrack is POST /settings/track/move: it moves a Track one place up, reordering
// workspace.json's tracks. Only the order changes.
func (a *app) moveTrack(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimSpace(r.FormValue(fieldName))
		ws, err := a.workspace.Settings()
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		if ws.Err != nil {
			a.formError(w, t, nil, ws.Err)
			return
		}
		i := slices.Index(ws.Tracks, name)
		if i < 0 {
			draw(w, t, "feedback", feedback{Message: notSuchTrack})
			return
		}
		to := i - 1
		if to < 0 {
			a.answerSettings(w, t, groupTracking, feedback{Message: name + " is already first."})
			return
		}
		tracks := slices.Clone(ws.Tracks)
		tracks[i], tracks[to] = tracks[to], tracks[i]
		rev, err := a.settingsRevision(r)
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		if err := a.workspace.Expect(rev).SetTracks(tracks); err != nil {
			a.answerSettings(w, t, groupTracking, feedback{Message: err.Error()})
			return
		}
		a.answerSettings(w, t, groupTracking, feedback{Message: "Moved Track " + name,
			Undo: a.undoLog.record("Tracks back in their old order", a.undoTracks(ws.Tracks))})
	}
}

// removeTrack is POST /settings/track/remove: it takes a Track off the list. A Track any
// Application still carries is refused, naming how many, so nothing is orphaned.
func (a *app) removeTrack(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimSpace(r.FormValue(fieldName))
		ws, err := a.workspace.Settings()
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		if ws.Err != nil {
			a.formError(w, t, nil, ws.Err)
			return
		}
		i := slices.Index(ws.Tracks, name)
		if i < 0 {
			draw(w, t, "feedback", feedback{Message: notSuchTrack})
			return
		}
		n, err := a.workspace.TrackUse(name)
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		if n > 0 {
			a.answerSettings(w, t, groupTracking, feedback{Message: fmt.Sprintf(
				"%s is used by %s; move them to another Track first.", name, plural(n, "Application", "Applications"))})
			return
		}
		tracks := slices.Delete(slices.Clone(ws.Tracks), i, i+1)
		rev, err := a.settingsRevision(r)
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		if err := a.workspace.Expect(rev).SetTracks(tracks); err != nil {
			a.answerSettings(w, t, groupTracking, feedback{Message: err.Error()})
			return
		}
		a.answerSettings(w, t, groupTracking, feedback{Message: "Removed Track " + name,
			Undo: a.undoLog.record("Track "+name+" restored", a.undoTracks(ws.Tracks))})
	}
}

// undoTracks puts the Track list back as it was.
func (a *app) undoTracks(was []string) func() error {
	return func() error {
		rev, err := a.workspace.WorkspaceRevision()
		if err != nil {
			return err
		}
		return a.workspace.Expect(rev).SetTracks(slices.Clone(was))
	}
}

func (a *app) setTrackState(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		value := r.FormValue("paused")
		if value != "true" && value != "false" {
			a.formError(w, t, errors.New("Choose pause or resume"), nil)
			return
		}
		name := r.FormValue(fieldName)
		if err := a.workspace.SetTrackPaused(name, value == "true"); err != nil {
			a.formError(w, t, err, nil)
			return
		}
		message := "Resumed search for "
		if value == "true" {
			message = "Paused search for "
		}
		a.answerSettings(w, t, groupTracking, feedback{Message: message + name})
	}
}
