package ui

import (
	"fmt"
	"strconv"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/lukebrown14-code/rolecall/internal/app"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// Bulk actions. `*` marks the row under the cursor (and again unmarks it) and steps down,
// so * * * marks three rows in a row; V marks every row in the view (and, with all of them
// marked, unmarks them). With rows marked, x dismisses and m moves all of them, and one u
// undoes the lot. One marked row is a plain x or m on that row. A bulk dismiss asks once,
// naming the count; a bulk move asks once, in the Move pop-up, unless it sends Applications
// without Ready Documents, which asks as a single move does. Marks belong to the view they
// were made in: another screen, view, Track or search, or an esc, clears them (and says
// so), so a bulk action never reaches a row the Owner cannot see.

// keyMark marks or unmarks the row under the cursor; keyMarkAll every row in the view.
const (
	keyMark    = "*"
	keyMarkAll = "V"
)

// marksCleared is the note when marks are dropped.
const marksCleared = "Marks cleared"

// markSet is the folders marked in one view.
type markSet struct {
	screen, table int
	folders       map[string]bool
}

// markedHere is the marked rows of the view on screen, in display order. Marks made in
// another view are not here.
func (m model) markedHere() []store.Application {
	if m.marks == nil || m.detail != nil || !m.hasTables() || m.marks.screen != m.screen || m.marks.table != m.table {
		return nil
	}
	var out []store.Application
	for _, a := range m.rows() {
		if m.marks.folders[a.Folder] {
			out = append(out, a)
		}
	}
	return out
}

// isMarked reports whether folder's row is marked in the view on screen.
func (m model) isMarked(folder string) bool {
	return m.marks != nil && m.marks.screen == m.screen && m.marks.table == m.table && m.marks.folders[folder]
}

// toggleMark marks or unmarks the row under the cursor, then steps to the next row.
func (m *model) toggleMark() {
	a, ok := m.selected()
	if !ok {
		return
	}
	m.ensureMarks()
	if m.marks.folders[a.Folder] {
		delete(m.marks.folders, a.Folder)
	} else {
		m.marks.folders[a.Folder] = true
	}
	if m.cursor < len(m.rows())-1 {
		m.cursor++
	}
}

// allMarked reports whether every row in the view is marked.
func (m model) allMarked() bool {
	n := len(m.rows())
	return n > 0 && len(m.markedHere()) == n
}

// markAll marks every row in the view, or with all of them marked, clears the marks.
func (m *model) markAll() {
	if m.allMarked() {
		m.marks = nil
		m.toast, m.toastKind = marksCleared, toastNote
		return
	}
	m.ensureMarks()
	for _, a := range m.rows() {
		m.marks.folders[a.Folder] = true
	}
}

// ensureMarks starts a mark set for the view on screen, dropping one from another view.
func (m *model) ensureMarks() {
	if m.marks == nil || m.marks.screen != m.screen || m.marks.table != m.table {
		m.marks = &markSet{screen: m.screen, table: m.table, folders: map[string]bool{}}
	}
}

// markView is what marks belong to: the screen, view, Track filter and search. A change
// to any of them drops the marks.
type markView struct {
	screen, table, track int
	text                 string
}

func (m model) markView() markView {
	return markView{screen: m.screen, table: m.table, track: m.track, text: m.text}
}

// dropStaleMarks clears the marks made in before when next shows another view, and says
// so when there were any. While the search input holds the feedback line the note waits
// for it to close.
func dropStaleMarks(before markView, next *model) {
	if next.marks != nil && (next.markView() != before || next.marks.screen != next.screen || next.marks.table != next.table) {
		next.marksNote = next.marksNote || len(next.marks.folders) > 0
		next.marks = nil
	}
	if next.marksNote && !next.searching() {
		next.marksNote = false
		next.toast, next.toastHint, next.toastKind = marksCleared, "", toastNote
	}
}

// clearMarks drops every mark, and reports whether there were any to drop.
func (m *model) clearMarks() bool {
	had := len(m.markedHere()) > 0
	m.marks = nil
	return had
}

// markCount is the marked rows in view, for the breadcrumb and the keys.
func (m model) markCount() int { return len(m.markedHere()) }

// applications is a count in words: "1 Application", "3 Applications".
func applications(n int) string {
	if n == 1 {
		return "1 Application"
	}
	return strconv.Itoa(n) + " Applications"
}

// bulkMode asks before moving every marked Application to one Status. It names how many
// move, which are skipped and which will be sent without Ready Documents (app.PlanBulk).
type bulkMode struct {
	app.BulkPlan
	marked []store.Application // every row asked about, those left out too
	status string
	// askedY is set by enter, which does not confirm: the pop-up then says to press y.
	askedY bool
}

// newBulk builds the confirmation for moving the marked rows to status.
func newBulk(marked []store.Application, status string) *bulkMode {
	return &bulkMode{BulkPlan: app.PlanBulk(marked, status), marked: marked, status: status}
}

func (bm *bulkMode) Keys() [][2]string { return confirmKeys }

func (bm *bulkMode) View(m *model, p pal) string { return m.bulkBox(p, bm) }

func (bm *bulkMode) Update(m *model, msg tea.Msg) (mode, tea.Cmd) {
	k, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return bm, nil
	}
	switch k.String() {
	case "y":
		return bm.apply(m)
	case "n", "esc":
		return nil, nil
	case "enter":
		bm.askedY = true
	}
	return bm, nil
}

// bulkDismiss is x with rows marked: one marked row is dismissed as a plain x would, with no
// confirmation; several ask first, naming the count.
func (m *model) bulkDismiss() (mode, tea.Cmd) {
	marked := m.markedHere()
	bm := newBulk(marked, store.StatusDismissed)
	if len(bm.Apps) == 0 {
		m.toast, m.toastKind = "x: none of the marked can be dismissed (only Leads and Drafts) · m to move", toastNote
		return nil, nil
	}
	if len(marked) == 1 {
		m.marks = nil
		cmd, _ := m.dismiss(bm.Apps[0])
		return nil, cmd
	}
	return bm, nil
}

// bulkMove is a Status picked in the Move pop-up for several marked rows: the ones it was
// opened for, even one a change elsewhere has since taken out of the view. The pick is the
// confirmation, so the rows move at once; only a move to Applied without Ready Documents
// asks again, as it does for one row.
func (m *model) bulkMove(marked []store.Application, status string) (mode, tea.Cmd) {
	bm := newBulk(m.asNow(marked), status)
	if len(bm.Apps) == 0 {
		m.toast, m.toastKind = fmt.Sprintf("Nothing to move to %s · %d marked already there or can't be", status, bm.Skipped), toastNote
		return nil, nil
	}
	if bm.NotReady > 0 {
		return bm, nil
	}
	return bm.apply(m)
}

// apply moves the confirmed rows and, for Rejected or Withdrawn, asks one reason for all.
// Rows confirmed while all were Ready are asked about again when the session finds that one
// no longer is.
func (bm *bulkMode) apply(m *model) (mode, tea.Cmd) {
	cmd, moved := m.moveMany(bm.Apps, bm.status, bm.NotReady > 0)
	if isNotReady(m.err) && len(moved) == 0 {
		if again := newBulk(m.asNow(bm.marked), bm.status); again.NotReady > 0 {
			m.err = nil
			return again, nil
		}
	}
	m.marks = nil
	if bm.Skipped > 0 && len(moved) > 0 && m.err == nil {
		m.toast += fmt.Sprintf(" · %d left out", bm.Skipped)
	}
	if endedStatus(bm.status) && len(moved) > 0 && m.err == nil {
		// One reason for every Application that ended; skip or esc leaves them as moved.
		return m.closeReasonPopup(moved, bm.status), cmd
	}
	return nil, cmd
}

// changedElsewhere counts, at the end of a toast, the Applications a bulk action left alone
// because another program had changed them.
func changedElsewhere(n int) string { return fmt.Sprintf(" · %d changed elsewhere", n) }

// moveMany moves each Application to status, as one action: the toast counts them and one u
// puts every one back. It returns those that moved. force is the Owner's yes to a move to
// Applied without Ready Documents. It stops at the first failure, which stays on the feedback
// line, and what moved before it stays one undoable group.
func (m *model) moveMany(apps []store.Application, status string, force bool) (tea.Cmd, []store.Application) {
	// Every move is written first, then the written folders reload once: a reload per row
	// makes a Sweep's worth of rows slow in a large Workspace.
	reached, err := m.session.MoveBulk(apps, status, force)
	folders := make([]string, len(reached))
	for i, r := range reached {
		folders[i] = r.App.Folder
	}
	if isNotReady(err) && len(reached) == 0 {
		for _, a := range apps { // any of them can be the one, and the question counts them
			folders = append(folders, a.Folder)
		}
		m.reload(m.cursorFolder(), folders...)
	} else if len(folders) > 0 {
		m.reload(folders[len(folders)-1], folders...)
	}
	if err != nil {
		m.err = err // the first failure stays on the feedback line
	}
	var cmds []tea.Cmd
	kept, changed := 0, 0
	var moved []store.Application
	for _, r := range reached {
		if r.Changed {
			changed++
			continue
		}
		if r.KeptSent {
			kept++
		}
		cmds = append(cmds, m.moved(r.App, status, r.MoveResult))
		if r.Wrote { // moved (not "already there")
			moved = append(moved, r.App)
		}
	}
	verb, not := "Moved to "+status, "Not moved"
	if status == store.StatusDismissed {
		verb, not = "Dismissed", "Not dismissed"
	}
	switch {
	case len(moved) > 0:
		m.toast, m.toastHint, m.movedTo, m.toastKind, m.follow = fmt.Sprintf("%s · %s", verb, applications(len(moved))), undoHint, status, toastPlain, ""
		if kept > 0 {
			m.toast += fmt.Sprintf(" · %d kept an earlier sent copy", kept)
		}
		if changed > 0 {
			m.toast += changedElsewhere(changed)
		}
	case changed > 0:
		m.toast, m.toastHint, m.toastKind = fmt.Sprintf("%s · %s changed elsewhere", not, applications(changed)), "", toastNote
	}
	return tea.Batch(cmds...), moved
}

// undoneBulk says what undoing a bulk move did: how many it put back, and how many it left
// alone because they had changed or their folders were gone. The rows reload once, after
// every undo, rather than once per Application.
func (m *model) undoneBulk(res app.UndoResult, err error) tea.Cmd {
	var cmds []tea.Cmd
	var folders []string
	var last *app.Undone // the last one put back
	back, changed, gone, keep := 0, 0, 0, ""
	for i, u := range res.Items {
		folders = append(folders, u.Folder)
		switch {
		case u.Gone:
			gone++
			continue
		case u.Changed:
			changed++
		case u.Wrote:
			cmds = append(cmds, m.startFlash(u.Folder))
			if err == nil || i < len(res.Items)-1 {
				back, last = back+1, &u
			}
		}
		keep = u.Folder
		if u.FilterRestored || u.CloseReasonRestored || u.SentSetAside {
			keep = m.cursorFolder()
		}
	}
	m.reload(keep, folders...)
	if err != nil {
		m.err = err // u can try again the one that failed, then those before it
		if last != nil {
			a := m.undoneApp(last.Folder)
			m.toast, m.toastHint, m.toastKind = m.undoToast(a, *last), "", toastUndo
			m.offerFollow(a.Folder)
		}
		return tea.Batch(cmds...)
	}
	m.toast, m.toastKind, m.toastHint, m.follow = fmt.Sprintf("Undone · %s moved back", applications(back)), toastUndo, "", ""
	if changed > 0 {
		m.toast += fmt.Sprintf(" · %d changed since", changed)
	}
	if gone > 0 {
		m.toast += fmt.Sprintf(" · %d gone", gone)
	}
	return tea.Batch(cmds...)
}

// bulkSubject is the Move pop-up's subject for several rows: how many, and from which
// Statuses.
func bulkSubject(apps []store.Application) (title, now string) {
	count := map[string]int{}
	var order []string
	for _, a := range apps {
		if count[a.Status] == 0 {
			order = append(order, a.Status)
		}
		count[a.Status]++
	}
	parts := make([]string, len(order))
	for i, s := range order {
		parts[i] = fmt.Sprintf("%s %d", s, count[s])
	}
	return applications(len(apps)) + " marked", strings.Join(parts, " · ")
}
