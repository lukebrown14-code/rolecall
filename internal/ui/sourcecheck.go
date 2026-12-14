package ui

import (
	"context"
	"strconv"

	tea "charm.land/bubbletea/v2"
	"github.com/lukebrown14-code/rolecall/internal/app"
)

// sourceChecked is a Source check's outcome, delivered to the model. The check is c on a
// Settings › Sources row: the Sweep's own check of that one Source, in Go.
type sourceChecked struct {
	check app.SourceCheck
	err   error
}

// runSourceCheck checks one Source in the background. It waits on the network, so it runs
// off the UI loop and reports back through sourceChecked.
func (m model) runSourceCheck(name string) tea.Cmd {
	s := m.store
	return func() tea.Msg {
		check, err := app.CheckSource(context.Background(), s, name)
		return sourceChecked{check: check, err: err}
	}
}

// finishSourceCheck reports a Source check as a toast: "greenhouse: works · 41 jobs", or
// the access problem and the check's note.
func (m model) finishSourceCheck(done sourceChecked) model {
	if done.err != nil {
		m.err = done.err
		return m
	}
	r := done.check
	msg := r.Name + ": " + r.Access
	if r.OK {
		msg += " · " + strconv.Itoa(r.Count) + " jobs"
	}
	if r.Note != "" {
		msg += " · " + r.Note
	}
	m.toast, m.toastHint, m.toastKind = msg, "", toastPlain
	return m
}
