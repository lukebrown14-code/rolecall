package ui

import (
	"errors"
	"path/filepath"
	"slices"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/lukebrown14-code/rolecall/internal/app"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

var statusLetters = map[string]string{store.StatusLead: "l", store.StatusDraft: "d", store.StatusApplied: "a", store.StatusInterviewing: "i", store.StatusOffer: "o", store.StatusRejected: "r", store.StatusWithdrawn: "w", store.StatusDismissed: "x"}

// newMove is the Move pop-up for apps, which is not empty: one Application's own, or for
// several rows one naming their count, with the Statuses that suit them together.
func newMove(apps ...store.Application) *moveMode {
	mv := &moveMode{app: apps[0]}
	if len(apps) == 1 {
		mv.options, mv.likely = app.MoveTargets(apps[0])
	} else {
		mv.bulk, mv.options = apps, app.BulkTargets(apps)
	}
	return mv
}

// asNow is apps as the rows have them now, leaving out any whose folder is gone.
func (m model) asNow(apps []store.Application) []store.Application {
	out := make([]store.Application, 0, len(apps))
	for _, a := range apps {
		if now, ok := m.application(a.Folder); ok {
			out = append(out, now)
		}
	}
	return out
}

// requestMove moves immediately, except that a non-Ready Application going to Applied
// first asks the Owner, returning the confirm mode. The session looks at the files again, so
// one whose row still shows PDFs that are gone is asked about too.
func (m *model) requestMove(a store.Application, status string) (mode, tea.Cmd) {
	if app.NeedsForce(a, status) {
		return &confirmMode{app: a, status: status}, nil
	}
	r, err := m.session.Move(a, status, app.MoveOptions{})
	if isNotReady(err) {
		m.reload(m.cursorFolder(), a.Folder)
		if now, ok := m.application(a.Folder); ok {
			a = now // the question counts what is there now
		}
		return &confirmMode{app: a, status: status}, nil
	}
	cmd, moved := m.afterMove(a, status, r, err)
	if moved && endedStatus(status) {
		// The move happened; asking why it ended is optional, and esc skips it.
		return m.closeReasonPopup([]store.Application{a}, status), cmd
	}
	return nil, cmd
}

// isNotReady reports a move refused until the Owner says yes to it.
func isNotReady(err error) bool {
	var nr *app.NotReadyError
	return errors.As(err, &nr)
}

// move moves an Application whatever its Documents, as the Owner has been asked, and says
// so in a toast. It returns the command that ends the moved row's flash and whether the
// Application moved.
func (m *model) move(a store.Application, status string) (tea.Cmd, bool) {
	r, err := m.session.Move(a, status, app.MoveOptions{Force: true})
	return m.afterMove(a, status, r, err)
}

// dismiss is move to Dismissed, for a Lead or Draft.
func (m *model) dismiss(a store.Application) (tea.Cmd, bool) {
	r, err := m.session.Dismiss(a)
	return m.afterMove(a, store.StatusDismissed, r, err)
}

func (m *model) afterMove(a store.Application, status string, r store.MoveResult, err error) (tea.Cmd, bool) {
	var changed *app.ChangedError
	if errors.As(err, &changed) && changed.Status == status {
		r, err = store.MoveResult{}, nil // another program made the same move: it is already there
	}
	if err != nil {
		what := "Not moved"
		if status == store.StatusDismissed {
			what = "Not dismissed"
		}
		m.refused(what, a, err)
		return nil, false
	}
	m.reload(a.Folder, a.Folder)
	return m.moved(a, status, r), r.Wrote
}

// refused says why a change to a was not made. One that changed since the rows were read is
// shown as it is now, with a note of what was not done; anything else is an error.
func (m *model) refused(what string, a store.Application, err error) {
	var changed *app.ChangedError
	if !errors.As(err, &changed) {
		m.err = err
		return
	}
	m.reload(a.Folder, a.Folder)
	m.changedNote(what, a, changed.Status)
	*m = m.syncDetail() // the detail closes when its folder is gone
}

// changedNote is the note that a was left alone because it changed elsewhere: what was not
// done, then the Status it is at now ("" when its folder is gone), then which one it is.
func (m *model) changedNote(what string, a store.Application, status string) {
	why := "changed to " + status + " elsewhere"
	if status == "" {
		why = folderGone
	}
	m.toast, m.toastHint, m.toastKind = what+" · "+why+" · "+moveName(a), "", toastNote
}

// folderGone is why nothing could be done to an Application whose folder was deleted or
// renamed.
const folderGone = "its folder is gone"

// moved is what follows a written move once the rows are reloaded: the toast, the offer to
// follow the row and its flash.
func (m *model) moved(a store.Application, status string, r store.MoveResult) tea.Cmd {
	if !r.Wrote {
		// The Application was already there (the rows were stale): nothing to undo.
		m.toast, m.toastHint, m.toastKind = "Already "+status+" · "+moveName(a), "", toastNote
		return nil
	}
	// Each toast leads with where the Application went, then which one it was, so a
	// short footer cuts the Company first and never the Status.
	name := moveName(a)
	hidden := m.hiddenByFilter(a.Folder)
	where := "Moved to " + status
	if status == store.StatusDismissed {
		where = "Dismissed"
	}
	if hidden {
		where += hiddenNote
	}
	if r.KeptSent {
		where += keptSentNote
	}
	m.toast, m.toastHint, m.movedTo = where+" · "+name, undoHint, status
	if status == store.StatusOffer {
		m.toast, m.toastKind = m.offerToast(a), toastOffer
		if hidden {
			m.toast += hiddenNote
		}
		// Land on the Application's new home so the celebration sits over its row, not
		// an empty list left behind. A view that still shows it (Pipeline › All) is kept:
		// reload has put the cursor on the row's new place.
		if !hidden && !m.shown(a.Folder) {
			m.followAfterMove(a.Folder)
		}
	} else {
		m.offerFollow(a.Folder)
	}
	return m.startFlash(a.Folder)
}

// keyFollow goes to the Application a move or an undo just took off the screen: its new
// screen and view, the cursor on its row. The toast offers it for the one next key. g is
// taken (the top of a list and of the detail), and i is free on both.
const keyFollow = "i"

// descFollow is keyFollow's words in the toast.
const descFollow = "go to it"

// offerFollow offers keyFollow in the toast when the Application folder is now somewhere
// the Owner is not: not when the view on screen still lists it, nor when a filter would
// hide it at its new home (following would find no row).
func (m *model) offerFollow(folder string) {
	m.follow = ""
	if m.detail == nil && m.hasTables() && m.shown(folder) {
		return
	}
	probe := *m
	probe.followAfterMove(folder)
	if a, ok := probe.current(); !ok || a.Folder != folder {
		return
	}
	m.follow = folder
	offer := keyFollow + " " + descFollow
	switch {
	case m.toastHint == "":
		m.toastHint = offer
	case strings.HasPrefix(m.toastHint, "u undo"):
		m.toastHint = strings.Replace(m.toastHint, "u undo", "u undo · "+offer, 1)
	default:
		m.toastHint = offer + " · " + m.toastHint
	}
}

// whereNow is where an Application is listed, as the Owner finds it: "Drafts",
// "Pipeline › Applied", "Leads › Dismissed". A screen's own view is the screen alone.
func (m model) whereNow(folder string) string {
	a, ok := m.application(folder)
	if !ok {
		return ""
	}
	screen, table := appLocation(a)
	if table == screen || table == tableLeads {
		return screen
	}
	return screen + " › " + table
}

// toastKind says how the feedback line draws a success toast, so the drawing does not
// depend on the toast's wording.
type toastKind int

const (
	toastPlain toastKind = iota // a ✓ in the ok colour
	toastUndo                   // an undo: ✓ like any success (↩ is Withdrawn)
	toastOffer                  // a move to Offer: the gold ★ celebration
	toastNote                   // nothing happened (e.g. nothing to undo): no ✓, muted
)

// undoHint is the keys shown with the toast of every reversible action.
const undoHint = "u undo · esc hide"

// keptSentNote follows a move to Applied that found a sent copy already saved: it is not
// copied again. It comes before the name, so a short footer cuts the name first.
const keptSentNote = " (earlier sent copy kept)"

// hiddenNote follows where a toast says the Application went when a filter hides it there.
const hiddenNote = " (hidden by filter)"

// moveName is the Application as a toast names it, "Platform Engineer (Fern Systems)":
// the title says which one, as several can share a Company.
func moveName(a store.Application) string {
	name := appName(a.Title)
	if c := strings.TrimSpace(a.Company); c != "" {
		name += " (" + c + ")"
	}
	return name
}

// shown reports whether the active view lists folder's row.
func (m model) shown(folder string) bool {
	return slices.ContainsFunc(m.rows(), func(r store.Application) bool { return r.Folder == folder })
}

// undoLast is u: it takes back the last move, follow-up or bulk move (app.Session.Undo).
func (m *model) undoLast() tea.Cmd {
	res, err := m.session.Undo()
	if errors.Is(err, app.ErrNothingToUndo) {
		m.toast, m.toastKind = "Nothing to undo", toastNote
		return nil
	}
	if res.Bulk > 0 {
		return m.undoneBulk(res, err)
	}
	u := res.Items[0]
	a := m.undoneApp(u.Folder) // named before the reload, which drops a row whose folder is gone
	if u.FilterRestored {
		// The row goes back by way of Dismissed, so the cursor follows it only there and
		// stays put on the Filtered view it ends on.
		m.showUnfiltered(u.Folder)
		m.reload(m.cursorFolder(), u.Folder)
	} else {
		m.reload(u.Folder, u.Folder)
	}
	if now, ok := m.application(u.Folder); ok {
		a = now
	}
	switch {
	case u.Gone:
		m.toast, m.toastHint, m.toastKind = "Not undone · "+folderGone+" · "+moveName(a), "", toastNote
		return nil
	case u.FollowUp:
		return m.undoneFollowUp(a, u, err)
	case u.Changed:
		m.toast, m.toastHint, m.toastKind = "Not undone · "+moveName(a)+" changed since the move", "", toastNote
		return nil
	case err != nil && !u.Wrote:
		m.err = err // nothing written, and u can try again
		return nil
	}
	var cmd tea.Cmd
	m.toastKind = toastNote
	if u.Wrote {
		m.toastKind = toastUndo
		cmd = m.startFlash(a.Folder)
	}
	if err != nil {
		m.err = err // the Status is back but not all the rest, which u can try again
		return cmd
	}
	m.toast, m.toastHint = m.undoToast(a, u), ""
	m.offerFollow(a.Folder)
	return cmd
}

// undoneApp is the Application an undo names: its row, or only its folder name when it has
// none.
func (m model) undoneApp(folder string) store.Application {
	if a, ok := m.application(folder); ok {
		return a
	}
	return store.Application{Folder: folder, Title: store.DisplayText(filepath.Base(folder))}
}

// showUnfiltered puts the cursor on folder's row as a plain Dismissed one, when the view on
// screen would list it.
func (m *model) showUnfiltered(folder string) {
	m.apps = rescanPaths(m.apps, []string{folder}, func(folder string, _ *store.Application) *store.Application {
		a := m.store.ScanFolder(folder)
		if a != nil {
			a.FilterReason, a.FilterNote, a.FilterOverruled = "", "", true
		}
		return a
	})
	m.dropBodies()
	m.keepCursor(folder)
}

// undoToast says what an undo did in the Owner's words, where the Application went first
// so a short footer cuts the name: "Undone · back to Draft · on Drafts · Backend
// Engineer (Numbat Health)". A set-aside sent copy is named as such, never by its folder.
func (m model) undoToast(a store.Application, u app.Undone) string {
	toast := "Undone · back to " + u.Status
	if where := m.whereNow(a.Folder); where != "" {
		toast += " · on " + where
	}
	if m.hiddenByFilter(a.Folder) {
		toast += hiddenNote
	}
	toast += " · " + moveName(a)
	if u.SentSetAside {
		toast += " · its sent copy set aside"
	}
	return toast
}

// hiddenByFilter reports that a track or text filter is in force and the row is not among
// the rows now shown, so the toast can say where it went. Off the lists (an undo from
// Stats or Profile) no rows are shown, so none is hidden.
func (m model) hiddenByFilter(folder string) bool {
	if !m.filtered() || !m.hasTables() {
		return false
	}
	return !slices.ContainsFunc(m.rows(), func(r store.Application) bool { return r.Folder == folder })
}

// followAfterMove puts the selection on folder's row in whichever screen and view now
// hold it, so a move that empties the current view lands on the Application's new home
// instead of an empty list. Filters are left alone: the moved Application was just on
// screen, so they cannot be hiding it.
func (m *model) followAfterMove(folder string) {
	for _, a := range m.apps {
		if a.Folder != folder {
			continue
		}
		screen, table := appLocation(a)
		for i, d := range screenDefs {
			if d.name == screen {
				m.screen = i
			}
		}
		for i, t := range m.views() {
			if t == table {
				m.table = i
			}
		}
		m.detail = nil
		for i, r := range m.rows() {
			if r.Folder == folder {
				m.cursor = i
			}
		}
		return
	}
}

// flashFor is how long a moved row stays lit, so the eye can follow it.
const flashFor = 600 * time.Millisecond

// flashDone ends the flash it was started for; a later flash has a higher id and outlives it.
type flashDone struct{ id int }

// startFlash lights folder's row and returns the tick that puts it out.
func (m *model) startFlash(folder string) tea.Cmd {
	m.flashID++
	m.flash = folder
	id := m.flashID
	tick := m.tick
	if tick == nil {
		tick = tea.Tick
	}
	return tick(flashFor, func(time.Time) tea.Msg { return flashDone{id} })
}

// Ticker schedules a message after a delay: tea.Tick, or a fake in tests.
type Ticker func(time.Duration, func(time.Time) tea.Msg) tea.Cmd

// WithTicker replaces tea.Tick for the row flash, so tests fire it by hand.
func WithTicker(t Ticker) Option { return func(m *model) { m.tick = t } }
