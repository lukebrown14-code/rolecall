package screens

import (
	"errors"
	"fmt"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

const (
	labelAddTrack = "Add a Track"
	notSuchTrack  = "There is no such Track."

	trackStatePath  = "/settings/track/state"
	trackMovePath   = "/settings/track/move"
	trackRemovePath = "/settings/track/remove"
	trackInUsePath  = "/settings/track/in-use"
	trackRenamePath = "/settings/track/rename"
	trackAdoptPath  = "/settings/track/adopt"
	trackNewPath    = "/settings/track/new"
)

func trackID(name string) string { return "track-" + cssID(name) }

func (a *app) tracksValue(read *settingsRead) string {
	if len(read.ws.Tracks) == 0 {
		return "None yet"
	}
	value := strings.Join(read.ws.Tracks, ", ")
	paused := 0
	for _, t := range read.ws.Tracks {
		if read.paused[t] {
			paused++
		}
	}
	if paused > 0 {
		value += ", " + strconv.Itoa(paused) + " paused"
	}
	return value
}

// tracksPage lists the Tracks, then the ones only Applications name; or, when the view names
// one, that Track's own page.
func (a *app) tracksPage(page *settingsPage, read *settingsRead) error {
	counts, _ := a.workspace.TrackUseAll()
	apps, _ := a.applications(false)
	uses := func(t string) string {
		return plural(counts[t], "application", "applications") + trackBreakdown(t, counts[t], apps)
	}
	if name := page.View.Track; slices.Contains(read.ws.Tracks, name) {
		return a.trackPage(page, read, name, uses(name), counts[name] > 0)
	}
	page.View.Track = ""
	for i, t := range read.ws.Tracks {
		id := trackID(t)
		on := !read.paused[t]
		row := setting{ID: id, Label: t, Why: uses(t),
			Switch: &switchControl{post: post{ID: id + "-on", Row: id, Action: a.path(trackStatePath), Hidden: []hiddenField{{Name: fieldName, Value: t}}},
				Name: "paused", Value: strconv.FormatBool(on), Label: "Search for " + t + " roles", On: on, State: searching(on)}}
		actions := []rowAction{{Label: "Open " + t, Href: a.settingsHref(settingsView{Page: pageTracks, Track: t}), Link: true}}
		if i > 0 {
			actions = append(actions, rowAction{Label: "Move up", AccessibleName: "Move " + t + " up", Href: a.path(trackMovePath), Post: true, Quiet: true, Field: fieldName, Value: t})
		}
		row.Controls = []control{{Actions: actions}}
		page.Settings = append(page.Settings, row)
	}
	for _, t := range offListTracks(read.ws.Tracks, counts) {
		page.Settings = append(page.Settings, setting{ID: trackID(t), Label: t,
			Why:      plural(counts[t], "application uses", "applications use") + " this Track, but it is not on your list.",
			Controls: []control{{Actions: []rowAction{{Label: "Add to Tracks", AccessibleName: "Add " + t + " to Tracks", Href: a.path(trackAdoptPath), Post: true, Field: fieldName, Value: t}}}}})
	}
	if len(page.Settings) == 0 {
		page.Empty = "No Tracks yet. A Track groups similar roles, such as Data or Platform. Each Lead and Application belongs to one."
	}
	page.Add = &rowAction{Label: labelAddTrack, Href: a.path(trackNewPath)}
	return nil
}

func searching(on bool) string {
	if on {
		return "Searching"
	}
	return "Paused"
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

// daysUnit is "day" for one, "days" otherwise.
func daysUnit(n int) string {
	if n == 1 {
		return "day"
	}
	return unitDays
}

// labelRemove is the action that takes a Track or a job board away.
const labelRemove = "Remove"

// trackRemoveAction takes a Track off the list. A Track Applications still carry cannot go,
// so its Remove opens the Track in use dialog instead of posting.
func (a *app) trackRemoveAction(name string, inUse bool) rowAction {
	action := rowAction{Label: labelRemove, AccessibleName: "Remove " + name, Href: a.path(trackRemovePath), Post: true, Quiet: true, Field: fieldName, Value: name}
	if inUse {
		action.Href, action.Post, action.Field, action.Value = a.path(trackInUsePath)+"?"+fieldName+"="+url.QueryEscape(name), false, "", ""
	}
	return action
}

// trackBreakdown is how a Track's count adds up, so the number matches the lists and the
// rename dialog: ": 9 active, 2 closed, 2 dismissed, 1 unreadable". Closed is Rejected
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
		case store.ClosedStatus(x.Status):
			closed++
		case x.Status == store.StatusDismissed:
			dismissed++
		}
	}
	closed = min(closed, use)
	dismissed = min(dismissed, use-closed)
	unreadable = min(unreadable, use-closed-dismissed)
	if use == 0 {
		return ""
	}
	out := ": " + strconv.Itoa(use-closed-dismissed-unreadable) + " active"
	for _, part := range []struct {
		n     int
		label string
	}{{closed, "closed"}, {dismissed, "dismissed"}, {unreadable, "unreadable"}} {
		if part.n > 0 {
			out += ", " + strconv.Itoa(part.n) + " " + part.label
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

// trackNameForm is the Add a Track dialog: one Name field.
func (a *app) trackNameForm(value, errMsg string) settingsForm {
	f := field{ID: "track-name", Name: fieldName, Label: "Name", Value: value, Placeholder: "Data, Platform", Required: true, Error: errMsg}
	return settingsForm{Title: "Add a Track", Action: a.path("/settings/track/add"), Fields: []field{f}, Actions: dialogActions{Commit: "Add Track"}}
}

// trackNewHandler serves GET /settings/track/new.
func (a *app) trackNewHandler(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		draw(w, t, "settings-form", a.trackNameForm("", ""))
	}
}

// addTrack is POST /settings/track/add: a new Track, appended. A name workspace.json would
// refuse, such as a case twin of one already listed, is refused with nothing written.
func (a *app) addTrack(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimSpace(r.FormValue(fieldName))
		ws, expected, err := a.currentSettings()
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		if err := addTrackRefusal(name, ws.Tracks); err != nil {
			draw(w, t, "settings-form", a.trackNameForm(name, err.Error()))
			return
		}
		back, err := a.addTrackUndoable(expected, ws.Tracks, name)
		if err != nil {
			draw(w, t, "settings-form", a.trackNameForm(name, settingsError(err)))
			return
		}
		a.answerSaved(w, r, t, settingsView{Page: pageTracks}, saved{ID: trackID(name), Message: "Added Track " + name,
			Undo: "Track " + name + " removed", Back: back})
	}
}

// trackRead is the Track called name: which one it is, and whether it is paused.
func trackRead(name string) func(*store.Store) (store.Held, error) {
	return func(s *store.Store) (store.Held, error) {
		id, err := s.TrackID(name)
		if err != nil {
			return store.Held{}, err
		}
		paused, err := s.PausedTracks()
		return store.Held{ID: id, Fields: map[string]any{"paused": paused[name]}}, err
	}
}

// addTrackUndoable appends name to tracks, with an Undo that takes that Track off again.
func (a *app) addTrackUndoable(expected *store.Store, tracks []string, name string) (func() error, error) {
	return a.undoable(expected, trackRead(name),
		func(s *store.Store) error { return s.SetTracks(append(slices.Clone(tracks), name)) },
		func(s *store.Store, _ map[string]any) error { return s.UndoAddTrack(name) },
		name+" is no longer the Track you added: it has been changed, renamed or removed since. Check the Tracks page.")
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
	f := field{ID: "track-name", Name: fieldName, Label: "New name", Value: value, Required: true, Error: errMsg}
	return settingsForm{Title: "Rename Track " + old, Action: a.path(trackRenamePath),
		Fields: []field{f}, Hidden: []hiddenField{{Name: fieldOld, Value: old}},
		Actions: dialogActions{Commit: "Review rename"}}
}

// renameTrack is POST /settings/track/rename. Without confirm it reviews what the rename
// will touch; with confirm it changes every Application on the Track through internal/store.
// A name the Track list would refuse is refused with nothing written.
func (a *app) renameTrack(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		old := strings.TrimSpace(r.FormValue(fieldOld))
		name := strings.TrimSpace(r.FormValue(fieldName))
		ws, err := a.workspace.Settings()
		if err != nil || ws.Err != nil {
			a.formError(w, t, err, ws.Err)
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
		view := settingsView{Page: pageTracks, Track: name}
		if shown, ok := a.settingsShown(r, view); ok && shown.Track == old {
			// The page open is the Track's own, which has a new address now.
			w.Header().Set("HX-Replace-Url", a.settingsHref(view))
			r.Header.Del("HX-Current-URL")
		}
		a.answerSettings(w, r, t, view, feedback{Message: renameSaved(old, name, res)})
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
	if a.workspace.Imported() {
		note = fmt.Sprintf("%s will show the new Track name. Related roles, Documents and history stay linked.",
			plural(impact.Applications, "Application", "Applications"))
	}
	return settingsForm{Title: "Rename Track " + old, Action: a.path(trackRenamePath),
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

// renameSaved names what a rename changed.
func renameSaved(old, name string, res store.RenameImpact) string {
	return fmt.Sprintf("Renamed %s to %s (%s)", old, name, plural(res.Applications, "Application", "Applications"))
}

// adoptTrack is POST /settings/track/adopt: it lists a Track Applications already use, so
// it can be filtered by and renamed like any other. Every refusal writes nothing.
func (a *app) adoptTrack(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimSpace(r.FormValue(fieldName))
		ws, expected, err := a.currentSettings()
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		if err := addTrackRefusal(name, ws.Tracks); err != nil {
			refuse(w, t, trackID(name), errors.New("can’t list "+name+": "+err.Error()))
			return
		}
		back, err := a.addTrackUndoable(expected, ws.Tracks, name)
		if err != nil {
			refuse(w, t, trackID(name), err)
			return
		}
		a.answerSaved(w, r, t, settingsView{Page: pageTracks}, saved{ID: trackID(name), Message: "Added Track " + name,
			Undo: "Track " + name + " off the list again", Back: back})
	}
}

// moveTrack is POST /settings/track/move: it moves a Track one place up, reordering
// workspace.json's tracks. Only the order changes.
func (a *app) moveTrack(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimSpace(r.FormValue(fieldName))
		ws, expected, err := a.currentSettings()
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		i := slices.Index(ws.Tracks, name)
		if i < 0 {
			draw(w, t, "feedback", feedback{Message: notSuchTrack})
			return
		}
		to := i - 1
		if to < 0 {
			refuse(w, t, trackID(name), errors.New(name+" is already first"))
			return
		}
		tracks := slices.Clone(ws.Tracks)
		tracks[i], tracks[to] = tracks[to], tracks[i]
		back, err := a.undoable(expected, func(s *store.Store) (store.Held, error) {
			order, err := s.Tracks()
			return store.Held{Fields: map[string]any{"order": order}}, err
		},
			func(s *store.Store) error { return s.SetTracks(tracks) },
			func(s *store.Store, _ map[string]any) error { return s.SetTracks(slices.Clone(ws.Tracks)) },
			"Your Tracks have changed since the move, so they were left as they are. Use Move up to reorder them.")
		if err != nil {
			refuse(w, t, trackID(name), err)
			return
		}
		a.answerSaved(w, r, t, settingsView{Page: pageTracks}, saved{ID: trackID(name), Message: "Moved Track " + name,
			Undo: "Tracks back in their old order", Back: back})
	}
}

// removeTrack is POST /settings/track/remove: it takes a Track off the list. A Track any
// Application still carries is refused, naming how many, so nothing is orphaned.
func (a *app) removeTrack(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := strings.TrimSpace(r.FormValue(fieldName))
		ws, expected, err := a.currentSettings()
		if err != nil {
			a.formError(w, t, err, nil)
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
			refuse(w, t, trackID(name), fmt.Errorf(
				"%s is used by %s; move them to another Track first", name, plural(n, "Application", "Applications")))
			return
		}
		roles, err := a.workspace.TargetRoles()
		if err != nil {
			refuse(w, t, trackID(name), err)
			return
		}
		if n := len(slices.DeleteFunc(roles, func(role store.TargetRole) bool { return role.Track != name })); n > 0 {
			refuse(w, t, trackID(name), fmt.Errorf("%s has %s, so it cannot be removed", name, plural(n, "target role", "target roles")))
			return
		}
		removed, err := expected.RemoveTrack(name)
		if err != nil {
			refuse(w, t, trackID(name), err)
			return
		}
		a.answerSaved(w, r, t, settingsView{Page: pageTracks}, saved{ID: trackID(name), Message: "Removed Track " + name,
			Undo: "Track " + name + " restored", Back: func() error { return a.workspace.RestoreTrack(removed) }})
	}
}

// setTrackState is POST /settings/track/state: it pauses or resumes a Track's search.
func (a *app) setTrackState(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		name := r.FormValue(fieldName)
		paused, err := strconv.ParseBool(r.FormValue("paused"))
		if err != nil {
			refuse(w, t, trackID(name), errors.New("choose pause or resume"))
			return
		}
		back, err := a.undoable(a.workspace, trackRead(name),
			func(s *store.Store) error { return s.SetTrackPaused(name, paused) },
			func(s *store.Store, was map[string]any) error { return s.SetTrackPaused(name, was["paused"].(bool)) },
			name+" has changed since, or was renamed or removed, so nothing was undone. Pause or resume it on the Tracks page.")
		if err != nil {
			refuse(w, t, trackID(name), err)
			return
		}
		message, undone := "Resumed search for "+name, name+" back to Paused"
		if paused {
			message, undone = "Paused search for "+name, name+" back to Searching"
		}
		a.answerSaved(w, r, t, settingsView{Page: pageTracks}, saved{ID: trackID(name), Message: message, Undo: undone, Back: back})
	}
}
