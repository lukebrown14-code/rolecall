package screens

import (
	"errors"
	"html/template"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/sweep"
)

// Each job board shows when it was last searched and how far to trust what came back. The
// Owner confirms a board searched by hand here and nowhere else: they compare the last
// recorded search with the site and say whether it matched (store.ConfirmSource).

const (
	sourceComparePath = "/settings/source/compare"
	sourceConfirmPath = "/settings/source/confirm"
	fieldSearch       = "search"
	fieldAnswer       = "answer"
	answerMatches     = "matches"
	answerMissing     = "missing"
)

func findBoard(boards []sweep.ListedSource, name string) (sweep.ListedSource, bool) {
	i := slices.IndexFunc(boards, func(b sweep.ListedSource) bool {
		return store.SourceNameKey(b.Name) == store.SourceNameKey(name)
	})
	if i < 0 {
		return sweep.ListedSource{}, false
	}
	return boards[i], true
}

// addTrust puts a board's label and searches at the top of its row, and the check at the end.
func (a *app) addTrust(row *setting, board sweep.ListedSource) {
	trust := board.Trust
	controls := []control{{Note: trustLabel(trust)}}
	if board.Type == store.SourceAPI {
		var lines []string
		var problems []string
		for _, b := range trust.Boards {
			lines = append(lines, b.Target+": "+lastSearch(b.SearchedOn, b.SucceededOn, b.Found))
			if b.Problem != "" {
				problems = append(problems, b.Target+": "+b.Problem)
			}
		}
		controls = append(controls, control{Items: lines})
		if len(problems) > 0 {
			row.Warning = "Problem at the last search. " + strings.Join(problems, "; ")
		}
		row.Controls = append(controls, row.Controls...)
		return
	}
	line := lastSearch(trust.SearchedOn, trust.SucceededOn, trust.Found)
	if s := trust.Search; s != nil && s.Date == trust.SucceededOn {
		line += " " + siteTotal(s)
	}
	controls = append(controls, control{Note: strings.TrimSpace(line)})
	if trust.Problem != "" {
		row.Warning = "Problem at the last search: " + trust.Problem
	}
	row.Controls = append(append(controls, row.Controls...), control{Actions: []rowAction{{Label: "Check this source", AccessibleName: "Check this source: " + board.Name,
		Href: a.path(sourceComparePath) + "?name=" + url.QueryEscape(board.Name)}}})
}

func trustLabel(t sweep.Trust) string {
	switch t.Label {
	case sweep.LabelConfirmed:
		return t.Label + ", " + dayText(t.ConfirmedOn)
	case sweep.LabelCheckAgain:
		return t.Label + " (you confirmed it on " + dayText(t.ConfirmedOn) + ")"
	}
	return t.Label
}

// dayText is a YYYY-MM-DD day as the Owner reads it.
func dayText(day string) string {
	t, err := time.Parse(time.DateOnly, day)
	if err != nil {
		return day
	}
	return t.Format(fullDate)
}

// lastSearch says when a board was searched and what it found. A board never searched is
// never said to have found 0 jobs.
func lastSearch(searched, succeeded string, found *int) string {
	switch {
	case searched == "":
		return "Never searched."
	case succeeded == "":
		return "Last searched " + dayText(searched) + ". No search has worked yet."
	}
	count := "Jobs found not recorded."
	if found != nil {
		count = plural(*found, "job", "jobs") + " found."
	}
	if searched == succeeded {
		return "Last searched " + dayText(searched) + ". " + count
	}
	return "Last searched " + dayText(searched) + ". Last successful search " + dayText(succeeded) + ". " + count
}

func siteTotal(s *sweep.HandSearch) string {
	if s.SiteTotal == nil {
		return ""
	}
	return "The site showed " + plural(*s.SiteTotal, "result", "results") + " in total."
}

// sourceCompare is the dialog that shows a board's last recorded search beside a link to the
// same results, and asks whether they match.
type sourceCompare struct {
	Title, Action, Name string
	Label, Problem      string
	// Needs says what is missing before the Owner can confirm, or "".
	Needs string
	Error string
	// Search is the search to compare, or nil when none is recorded.
	Search *sweep.HandSearch
	// These say Search in words.
	Date, Reported, SiteTotal string
	More                      string
}

func (a *app) sourceCompareOf(board sweep.ListedSource, errMsg string) sourceCompare {
	out := sourceCompare{Title: "Check " + board.Name, Action: a.path(sourceConfirmPath), Name: board.Name, Label: trustLabel(board.Trust),
		Problem: board.Trust.Problem, Needs: board.NotConfirmable(), Error: errMsg, Search: board.Trust.Search}
	if s := out.Search; s != nil {
		out.Date, out.SiteTotal = dayText(s.Date), siteTotal(s)
		out.Reported = plural(s.Count, "job", "jobs") + " reported."
		if !s.JobsRecorded {
			out.Reported += " Your AI client did not record which."
		} else if more := s.Count - len(s.Jobs); more > 0 {
			out.More = plural(more, "more job was", "more jobs were") + " reported but not listed."
		}
	}
	return out
}

// board is the job board named, as it is now.
func (a *app) board(name string) (sweep.ListedSource, error) {
	listed, err := sweep.JobBoards(a.workspace)
	if err != nil {
		return sweep.ListedSource{}, err
	}
	board, ok := findBoard(listed.Sources, name)
	if !ok {
		return board, errors.New(noSuchSource)
	}
	return board, nil
}

// sourceCompareHandler serves GET /settings/source/compare?name=….
func (a *app) sourceCompareHandler(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		board, err := a.board(r.URL.Query().Get(fieldName))
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		draw(w, t, "source-compare", a.sourceCompareOf(board, ""))
	}
}

// confirmSource is POST /settings/source/confirm: the Owner's answer about the search the
// dialog showed. A yes is taken only while that is still the last search and the board has not
// changed; a no always takes a confirmation back.
func (a *app) confirmSource(t *template.Template) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Read first, so a change to the settings after this refuses the write.
		_, expected, err := a.currentSettings()
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		board, err := a.board(r.FormValue(fieldName))
		if err != nil {
			a.formError(w, t, err, nil)
			return
		}
		again := func(reason string) { draw(w, t, "source-compare", a.sourceCompareOf(board, reason)) }
		message := "Confirmed " + board.Name
		switch r.FormValue(fieldAnswer) {
		case answerMatches:
			if needs := board.NotConfirmable(); needs != "" {
				again("Nothing was confirmed. " + needs)
				return
			}
			if board.Trust.Search.ID != r.FormValue(fieldSearch) {
				again("A newer search was recorded while this was open, so nothing was confirmed. Compare the one shown now.")
				return
			}
			err = expected.ConfirmSource(board.RegistrySource, time.Now())
		case answerMissing:
			message = board.Name + " is Unconfirmed"
			err = a.workspace.UnconfirmSource(board.Name)
		default:
			again("Choose It matches or Jobs are missing.")
			return
		}
		if err != nil {
			again(sentence(settingsError(err)))
			return
		}
		a.answerSettings(w, r, t, settingsView{Page: pageJobBoards}, feedback{Message: message})
	}
}
