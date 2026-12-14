package ui

import (
	"strings"

	xansi "github.com/charmbracelet/x/ansi"
	"github.com/lukebrown14-code/rolecall/internal/app"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// salaryLabel heads the card's row for the salary the Owner told this employer, apart
// from PAY, which is what the ad says.
const salaryLabel = "YOU ASKED"

// salaryRows are the card's YOU ASKED row: on one line where it fits, else each part on
// its own, wrapped under itself. It is the Owner's own record, wanted at interview and
// offer, so a short card keeps it while the ad's rows fold.
func (m model) salaryRows(p pal, a store.Application, w int) []string {
	parts := app.SalaryParts(a.SalaryExpectation)
	if len(parts) == 0 {
		return nil
	}
	width := max(1, w-cardLabelW)
	if joined := strings.Join(parts, " · "); xansi.StringWidth(joined) <= width {
		parts = []string{joined}
	}
	var lines []string
	for _, part := range parts {
		lines = append(lines, wrapWords(part, width)...)
	}
	rows := []string{p.cardRow(salaryLabel, p.Text(p.Fg).Render(lines[0]), "", "", w)}
	for _, l := range lines[1:] {
		rows = append(rows, strings.Repeat(" ", cardLabelW)+p.Text(p.Fg).Render(l))
	}
	return rows
}
