package ui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/ui/forms"
)

// mode is one overlay that owns the keyboard: a pop-up, a prompt or the search input.
// model.Update routes every message to the active mode, so adding a pop-up means writing
// one type — its Update, View and Keys — instead of editing overlayOpen, overlayBox,
// overlayHints and a branch of Update.
type mode interface {
	// Update handles one message and returns the next mode (nil closes it) and a command.
	Update(m *model, msg tea.Msg) (mode, tea.Cmd)
	// View draws the pop-up, or "" for a mode with no box (the search input).
	View(m *model, p pal) string
	// Keys are the mode's keys: the pop-up's bottom border, or the search hints.
	Keys() [][2]string
}

func (m model) searching() bool {
	_, ok := m.overlay.(*searchMode)
	return ok
}

// overlayView is the active mode's box, or "" when none is open.
func (m model) overlayView(p pal) string {
	if m.overlay == nil {
		return ""
	}
	return m.overlay.View(&m, p)
}

// hintClose is the "close" hint shared by the pop-ups a single key dismisses.
const hintClose = "close"

// formMode is the Add/Edit pop-up.
type formMode struct {
	form   *form
	editOf *store.Application
	// dupAck is the title and company a Likely duplicate warning was shown for; a second
	// enter on the same answers saves anyway.
	dupAck string
}

func (fm *formMode) Keys() [][2]string { return fm.form.Keys() }

func (fm *formMode) View(m *model, p pal) string { return m.formBox(p, fm.form, popForm) }

// Update runs the form. Nothing is written until it completes.
func (fm *formMode) Update(m *model, msg tea.Msg) (mode, tea.Cmd) {
	if k, ok := msg.(tea.KeyPressMsg); ok && k.String() == "enter" && !fm.form.Discarding && fm.wantsFetch(m) {
		if m.capturedRun {
			fm.form.FetchErr = "A fetch is already running"
			if m.building != nil {
				fm.form.FetchErr = "A build is already running"
			}
			return fm, nil
		}
		return fm.startFetch(m)
	}
	switch fm.form.Update(msg) {
	case formOpen:
		return fm, nil
	case formCancel:
		return nil, nil
	}
	f := fm.form
	v := readAddValues(f, m.now())
	if fm.editOf != nil {
		if key, problem := v.EditProblem(); problem != "" {
			return fm.refuse(key, problem), nil
		}
		return nil, m.saveEdit(*fm.editOf, v)
	}
	fields := createFields(v)
	if fields.URL != "" {
		if matches, err := m.store.FindByURL(fields.URL); err != nil {
			f.Focused().Err = m.errorText(err)
			return fm, nil
		} else if len(matches) > 0 {
			return &duplicateMode{existing: duplicateOf(matches), others: len(matches) - 1, fields: fields, back: fm}, nil
		}
	}
	if warn := fm.duplicateWarning(m, fields); warn != "" {
		f.Focused().Err = warn
		return fm, nil
	}
	return fm.submitAdd(m, fields)
}

// duplicateWarning names the Likely duplicates of the new Lead the first time enter
// saves these answers; "" lets the save go ahead.
func (fm *formMode) duplicateWarning(m *model, fields store.CreateFields) string {
	key := fields.Title + "\x00" + fields.Company
	if fm.dupAck == key {
		return ""
	}
	jd := ""
	if fm.form.Fetched {
		jd = fm.form.Jd
	}
	matches, err := m.store.LikelyDuplicates(fields.Company, "", fields.Title, jd, fields.URL)
	if err != nil || len(matches) == 0 {
		return ""
	}
	fm.dupAck = key
	names := make([]string, len(matches))
	for i, a := range matches {
		names[i] = m.rel(a.Folder)
	}
	return "Likely duplicate of " + strings.Join(names, ", ") + " · enter again to save anyway"
}

// moveMode is the Move pop-up: every Status but the current one, likely next steps first.
type moveMode struct {
	app     store.Application
	options []string
	likely  int // how many of options, from the first, are the likely next steps
	sel     int
	// bulk is the marked rows when the pop-up moves several (bulk.go), kept true by
	// syncMove; app is then the first.
	bulk []store.Application
}

// Keys name the first letters on offer, so the letter keys read as keys: "d/a/x… move".
func (mv *moveMode) Keys() [][2]string {
	const shown = 3
	var letters []string
	for _, s := range mv.options[:min(shown, len(mv.options))] {
		letters = append(letters, statusLetters[s])
	}
	label := strings.Join(letters, "/")
	if len(mv.options) > shown {
		label += "…"
	}
	return [][2]string{{label, "move"}, {"↑↓ enter", "pick"}, {"esc", "cancel"}}
}

func (mv *moveMode) View(m *model, p pal) string { return m.moveBox(p, mv) }

// pinned keeps the subject, title then "Company · now Status", in view when the pop-up
// scrolls on a short terminal: which Application moves matters more than the options.
func (mv *moveMode) pinned() int { return moveSubjectLines }

// moveSubjectLines is the Move pop-up's subject: the title, then Company and Status.
const moveSubjectLines = 2

// pinnedMode is a pop-up whose first body lines stay put while the rest scrolls.
type pinnedMode interface{ pinned() int }

// Update moves the Application the pop-up shows, not whatever row the cursor is on now: a
// live refresh can move the cursor while the pop-up is open.
func (mv *moveMode) Update(m *model, msg tea.Msg) (mode, tea.Cmd) {
	k, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return mv, nil
	}
	switch key := k.String(); key {
	case "esc":
		return nil, nil
	case "down", "j":
		mv.sel = min(mv.sel+1, len(mv.options)-1)
	case "up", "k":
		mv.sel = max(mv.sel-1, 0)
	case "enter":
		return mv.pick(m, mv.options[mv.sel])
	default:
		for _, status := range mv.options {
			if statusLetters[status] == key {
				return mv.pick(m, status)
			}
		}
	}
	return mv, nil
}

// pick moves the pop-up's Application to status, or the marked rows (bulkMove).
func (mv *moveMode) pick(m *model, status string) (mode, tea.Cmd) {
	if mv.bulk != nil {
		return m.bulkMove(mv.bulk, status)
	}
	if m.isMarked(mv.app.Folder) {
		m.marks = nil // the one marked row: a plain move, and the mark is spent
	}
	return m.requestMove(mv.app, status)
}

// confirmMode asks before moving a not-Ready Application to Applied.
type confirmMode struct {
	app    store.Application
	status string
	// askedY is set by enter, which does not confirm: the pop-up then says to press y.
	askedY bool
}

// confirmKeys is a yes-or-no question's keys. enter is left out on purpose: a question
// that changes Applications takes y, so a stray enter cannot answer it (pressY says so).
var confirmKeys = [][2]string{{"y", "yes"}, {keyNoEsc, "no"}}

// pressY is what a yes-or-no pop-up says once enter has been pressed.
const pressY = "Press y to confirm, or n to cancel."

func (cm *confirmMode) Keys() [][2]string { return confirmKeys }

func (cm *confirmMode) View(m *model, p pal) string { return m.confirmBox(p, cm) }

func (cm *confirmMode) Update(m *model, msg tea.Msg) (mode, tea.Cmd) {
	k, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return cm, nil
	}
	switch k.String() {
	case "y":
		cmd, _ := m.move(cm.app, cm.status)
		return nil, cmd
	case "n", "esc":
		return nil, nil
	case "enter":
		cm.askedY = true
	}
	return cm, nil
}

// downloadMode is a download paused on a name clash.
type downloadMode struct{ state downloadState }

func (dm *downloadMode) Keys() [][2]string {
	return [][2]string{{"y", "overwrite"}, {"a", "all"}, {"n", "skip"}, {"esc", "stop"}}
}

func (dm *downloadMode) View(m *model, p pal) string { return m.overwriteBox(p, dm) }

func (dm *downloadMode) Update(m *model, msg tea.Msg) (mode, tea.Cmd) {
	k, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return dm, nil
	}
	return m.answerDownload(dm.state, k.String())
}

// duplicateMode warns that the URL is already saved. back is the Add form it came from,
// kept whole so esc returns to it.
type duplicateMode struct {
	existing store.Application
	others   int // more saved Applications with the same URL
	fields   store.CreateFields
	back     *formMode
}

func (dm *duplicateMode) Keys() [][2]string {
	return [][2]string{{"o", "discard this, open that one"}, {"s", "save anyway"}, {"esc", "back to form"}}
}

func (dm *duplicateMode) View(m *model, p pal) string { return m.duplicateBox(p, dm) }

func (dm *duplicateMode) Update(m *model, msg tea.Msg) (mode, tea.Cmd) {
	k, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return dm, nil
	}
	switch k.String() {
	case "o", "enter":
		m.selectFolder(dm.existing.Folder)
		m.openDetail(dm.existing.Folder)
		return nil, nil
	case "s":
		return dm.back.submitAdd(m, dm.fields)
	case "esc":
		// Back to the form with every value kept, on the URL, the field to change.
		f := dm.back.form
		for i := range f.Fields {
			if f.Fields[i].Role == forms.RoleURL {
				f.Focus = i
			}
		}
		return dm.back, nil
	}
	return dm, nil
}

// buildFailMode shows a failed build's own output, until esc.
type buildFailMode struct{ failure *buildFailure }

func (bf *buildFailMode) Keys() [][2]string { return [][2]string{{"esc", hintClose}} }

func (bf *buildFailMode) View(m *model, p pal) string { return m.buildFailBox(p, bf) }

func (bf *buildFailMode) Update(m *model, msg tea.Msg) (mode, tea.Cmd) {
	k, ok := msg.(tea.KeyPressMsg)
	if !ok {
		return bf, nil
	}
	if k.String() == "esc" {
		return nil, nil
	}
	return bf, nil
}

// helpMode pages the help; other keys close it. pages is set as it is drawn.
type helpMode struct{ page, pages int }

func (hm *helpMode) Keys() [][2]string { return helpModeKeys(hm.pages) }

func (hm *helpMode) View(m *model, p pal) string { return m.helpView(p) }

// Update pages with ↑↓; any other key closes the help. esc, ? and q only close it; every
// other key also runs on the screen beneath, so "? m" opens Move as the help just said.
func (hm *helpMode) Update(m *model, msg tea.Msg) (mode, tea.Cmd) {
	if k, ok := msg.(tea.KeyPressMsg); ok {
		switch k.String() {
		case "down", "j", "pgdown":
			hm.page = min(hm.page+1, max(0, hm.pages-1))
		case "up", "k", "pgup":
			hm.page = max(0, hm.page-1)
		case "esc", "?", "q":
			return nil, nil
		default:
			return nil, func() tea.Msg { return k }
		}
	}
	return hm, nil
}

// searchMode is the `/` filter input. It has no box: the input shows on the status row.
// Reopened over a search, it starts with the old query selected, as a browser's find box
// does: typing or pasting replaces it, backspace clears it, and enter or an arrow keeps it.
type searchMode struct {
	selected bool
}

// openSearch is / : the input, with any search already on selected.
func (m *model) openSearch() {
	m.overlay = &searchMode{selected: m.text != ""}
}

func (sm *searchMode) Keys() [][2]string {
	if sm.selected {
		// Says it in words too, for a terminal without the selection fill.
		return [][2]string{{"type", "replace"}, {"enter", "keep"}, {"esc", "clear"}}
	}
	return [][2]string{{"enter", "apply"}, {"esc", "clear"}}
}

func (sm *searchMode) View(m *model, p pal) string { return "" }

func (sm *searchMode) Update(m *model, msg tea.Msg) (mode, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.PasteMsg:
		if sm.selected {
			m.text = ""
		}
		m.text += pasted(msg.Content)
	case tea.KeyPressMsg:
		switch msg.String() {
		case "esc":
			m.text = ""
			m.cursor = 0
			return nil, nil
		case "enter":
			m.cursor = 0
			return nil, nil
		case keyBackspace:
			if sm.selected {
				m.text = ""
			}
			m.text = dropLastGrapheme(m.text)
		case "left", "right", "up", "down":
			// The query stays, now to be added to rather than replaced.
			sm.selected = false
			return sm, nil
		default:
			if msg.Text != "" {
				if sm.selected {
					m.text = ""
				}
				m.text += msg.Text
			}
		}
	default:
		return sm, nil
	}
	sm.selected = false
	m.cursor = 0
	return sm, nil
}
