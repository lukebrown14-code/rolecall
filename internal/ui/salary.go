package ui

import (
	"strconv"
	"strings"

	xansi "github.com/charmbracelet/x/ansi"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// salaryLabel heads the card's row for the salary the Owner told this employer, apart
// from PAY, which is what the ad says.
const salaryLabel = "YOU ASKED"

// salaryBasisWords are how a salary_basis reads on screen.
var salaryBasisWords = map[string]string{
	store.SalaryBase:      "base",
	store.SalaryInclSuper: "incl. super",
}

// salaryParts are the expected salary as the Owner gave it: the figure and its basis
// ("$160,000 incl. super"), then the words typed or picked when they say more than the
// figure does (`said "$150k – $160k"`). Empty when nothing was recorded.
func salaryParts(s store.SalaryExpectation) []string {
	var figure []string
	if s.SalaryExpected != nil {
		figure = append(figure, "$"+money(*s.SalaryExpected))
	}
	if words := salaryBasisWords[s.SalaryBasis]; words != "" {
		figure = append(figure, words)
	}
	var parts []string
	if len(figure) > 0 {
		parts = append(parts, strings.Join(figure, " "))
	}
	if said := strings.TrimSpace(s.SalaryStatedAs); said != "" && !restates(said, s.SalaryExpected) {
		parts = append(parts, `said "`+said+`"`)
	}
	return parts
}

// restates reports that said is only the figure again: "160000", "$160,000".
func restates(said string, figure *float64) bool {
	if figure == nil {
		return false
	}
	n, err := strconv.ParseFloat(strings.NewReplacer("$", "", ",", "", " ", "").Replace(said), 64)
	return err == nil && n == *figure
}

// salaryRows are the card's YOU ASKED row: on one line where it fits, else each part on
// its own, wrapped under itself. It is the Owner's own record, wanted at interview and
// offer, so a short card keeps it while the ad's rows fold.
func (m model) salaryRows(p pal, a store.Application, w int) []string {
	parts := salaryParts(a.SalaryExpectation)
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
