package ui

import (
	"fmt"
	"slices"

	"github.com/lukebrown14-code/rolecall/internal/app"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// searchChip is the text filter while it is on, "/pl ×", shown on every screen so a
// filter never hides rows unnoticed; esc or a click on it clears it.
func (m model) searchChip(p pal) string {
	if m.text == "" {
		return ""
	}
	return p.Text(p.Fg).Bold(true).Render("/"+m.text) + p.Text(p.Dim).Render(" ×")
}

// withChip puts the search chip before a context row's right-hand text.
func (m model) withChip(p pal, right string) string {
	chip := m.searchChip(p)
	switch {
	case chip == "":
		return right
	case right == "":
		return chip
	}
	return chip + "   " + right
}

// searchJump is where enter goes when the search has no match here but has one elsewhere:
// the first screen and view that holds matches, and the words that name it.
type searchJump struct {
	screen, table int
	words         string
	ok            bool
}

// searchElsewhere is where else the text filter has matches when this view has none
// (app.Elsewhere, over the cached rows): "1 in Applied" for another screen, "2 in
// Dismissed" for another view of this one, and the first of them as the place enter jumps
// to. Empty when nothing else matches.
func (m model) searchElsewhere() (where []string, jump searchJump) {
	rows := func(s app.Screen, v app.View) []store.Application { return m.rowsOf(screenIndex(string(s)), string(v)) }
	here := app.Screen(screenDefs[m.screen].name)
	for _, found := range app.Elsewhere(here, app.View(m.views()[m.table]), rows) {
		where = append(where, fmt.Sprintf("%d in %s", found.Count, found.Label))
		if !jump.ok {
			screen := screenIndex(string(found.Screen))
			table := slices.Index(screenDefs[screen].tables, string(found.View))
			jump = searchJump{screen: screen, table: table, words: found.Label, ok: true}
		}
	}
	return where, jump
}

// jumpToSearch goes to where the search has matches: enter on a view the search emptied.
func (m *model) jumpToSearch(j searchJump) {
	m.screen, m.table, m.cursor = j.screen, j.table, 0
	m.detail = nil
	m.back = nil
}

// clearSearch is esc on a screen without rows of its own (Stats, Profile): it clears the
// text filter the tab bar's chip shows, and says so, as nothing else on that screen changes.
func (m *model) clearSearch() {
	if m.text == "" {
		return
	}
	m.toast = "Cleared search \"/" + m.text + "\""
	m.text = ""
}
