package ui

import (
	"strconv"

	tea "charm.land/bubbletea/v2"
	"github.com/lukebrown14-code/rolecall/internal/app"
)

// sourceChecked is a Source check's outcome, delivered to the model. The check is c on a
// Settings › Sources row: the Plugin's sweep.py --test-source against that one Source.
type sourceChecked struct {
	check app.SourceCheck
	err   error
}

// runSourceCheck checks one Source in the background.
func (m model) runSourceCheck(name string) tea.Cmd {
	return m.runCaptured(app.CheckSource(m.plugin, m.store.Root(), name), func(r CapturedResult) tea.Msg {
		check, err := app.ParseSourceCheck(name, r)
		return sourceChecked{check: check, err: err}
	})
}

// finishSourceCheck reports a Source check as a toast: "greenhouse: works · 41 jobs", or
// the access problem and the script's note.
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
