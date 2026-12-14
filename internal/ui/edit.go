package ui

import (
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/lukebrown14-code/rolecall/internal/app"
	"github.com/lukebrown14-code/rolecall/internal/schedule"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/ui/forms"
)

// openEdit starts the Edit form prefilled from an Application. A malformed Application has
// no fields to fill, so its meta.yml opens in the Editor at the failing line instead.
func (m *model) openEdit(a store.Application) tea.Cmd {
	if pe, ok := parseError(a.Malformed); ok {
		m.err = nil
		return m.editAt(pe)
	}
	m.err = nil
	f := forms.Render("Edit "+titleLabel(a.Title), app.EditFields(a, m.tracks, m.now))
	f.ShowDirty = true
	if label := editFocus(a); label != "" {
		for i := range f.Fields {
			if f.Fields[i].Label == label {
				f.Focus = i
			}
		}
		// A saved value is selected, so typing a new date replaces it.
		f.SelectValue()
	}
	m.overlay = &formMode{form: f, editOf: &a}
	return nil
}

// editFocus is the field the Edit form opens on: the one whose card row offers e. A
// Rejected or Withdrawn Application's is why it closed (CLOSED); one with a next step, or
// in the Pipeline, where setting the next step is the usual edit, opens on its date (NEXT
// STEP). Anything else opens at the top, "" here.
func editFocus(a store.Application) string {
	switch {
	case endedStatus(a.Status):
		return fieldCloseReason
	case a.Status == store.StatusApplied, a.Status == store.StatusInterviewing, a.Status == store.StatusOffer,
		a.NextStep != nil && schedule.OpenStatus(a.Status):
		return fieldNextStep
	}
	return ""
}

// The Edit form's field labels the TUI moves focus to.
const (
	fieldNextStep = app.LabelNextStep
	fieldContact  = app.LabelContact
)

// refuse keeps the form open with problem under the field drawing key.
func (fm *formMode) refuse(key app.FieldKey, problem string) mode {
	for i := range fm.form.Fields {
		if fm.form.Fields[i].Key == key {
			fm.form.Focus = i
		}
	}
	fm.form.Focused().Err = problem
	return fm
}

// saveEdit patches only the keys the Owner changed.
func (m *model) saveEdit(a store.Application, v app.FormAnswers) tea.Cmd {
	patch := v.Changes(a)
	if patch.Empty() {
		m.toast = "Nothing changed · " + appName(a.Title)
		return nil
	}
	if err := patch.Apply(m.store, a.Folder); err != nil {
		m.err = err
		return nil
	}
	if m.reload(a.Folder, a.Folder) {
		m.toast = "Saved · " + titleLabel(strings.TrimSpace(v.Title))
		return m.startFlash(a.Folder)
	}
	return nil
}
