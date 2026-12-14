package ui

import (
	"path/filepath"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/lukebrown14-code/rolecall/internal/app"
	"github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/schedule"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// followUpFlag marks an Applied or Interviewing row whose last change is follow_up_days old or older.
const followUpFlag = glyphFollowUp

// entryDate is a Status entry's day as the rows show it, "2026-11-04", in loc (the
// Owner's zone), with SCHEMA's ~ when approximate.
func entryDate(e *store.StatusEntry, loc *time.Location) string {
	if e == nil {
		return ""
	}
	d, _, _ := strings.Cut(e.At, "T")
	if t, ok := store.LocalDay(e.At, loc); ok {
		d = t.Format(time.DateOnly)
	}
	if e.Approx {
		d = "~" + d
	}
	return d
}

// ApplicationColumns presents the dates and state markers for an Application.
func ApplicationColumns(a store.Application, table string, now time.Time, followUpDays int) []string {
	if a.Malformed != nil {
		return []string{"⚠ " + filepath.Base(a.Folder)}
	}
	out := []string{a.Title, a.CompanyLabel(), a.Track}
	fit := a.Fit // blank when not assessed: no placeholder mark
	docs := ""
	switch strings.ToLower(a.Documents) {
	case "ready":
		docs = glyphReady
	case "written":
		docs = glyphMissing
	}
	if table == tableFiltered {
		return append(out, entryDate(schedule.LastChange(a), now.Location()), filterReasonLabel(a.FilterReason))
	}
	if table == tableDismissed {
		return append(out, entryDate(schedule.LastChange(a), now.Location()))
	}
	if beforeApplied(table) {
		closes := a.Closes
		if schedule.ClosesPassed(a, now) {
			closes = "past"
		}
		out = append(out, closes, fit)
		if table == tableDraft {
			out = append(out, docs)
		}
		return out
	}
	flag := ""
	if schedule.FollowUpDue(a, now, followUpDays) {
		flag = followUpFlag
	}
	return append(out, entryDate(schedule.AppliedDate(a), now.Location()), fit, docs, flag)
}

// SortApplications orders a view's rows as the list does, with no Search rules and no
// Follow-up period: Leads and Drafts by close date, sent Applications by Applied date.
func SortApplications(rows []store.Application, table string) {
	app.SortRows(rows, app.View(table), app.SortDeadline, app.Env{})
}

// The Leads sort, as the Leads section header names it: by deadline (the default) or
// newest added first (o).
const (
	sortByDeadline = "by deadline"
	sortNewestText = "newest first"
)

// WithCompactRows starts with one-line list rows, as compact_rows in config.toml does.
func WithCompactRows(on bool) Option { return func(m *model) { m.compactRows = on } }

// configCompactRows is the config.toml key z saves.
const configCompactRows = "compact_rows"

// toggleCompactRows switches one-line rows, keeping the cursor on its row, and saves the
// choice to config.toml so the next start opens the same way.
func (m *model) toggleCompactRows() tea.Cmd {
	folder := m.cursorFolder()
	m.compactRows = !m.compactRows
	m.keepCursor(folder)
	m.toast = "Rows on two lines"
	if m.compactRows {
		m.toast = "Compact rows, one line each"
	}
	if m.configHome != "" {
		if err := config.Patch(config.Path(m.configHome), configCompactRows, m.compactRows); err != nil {
			m.err = err
		}
	}
	return nil
}
