package ui

import (
	"errors"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/lukebrown14-code/rolecall/internal/app"
	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/ui/forms"
)

// fieldURL, fieldTitle and fieldTrack are the Add/Edit form's URL, Title and Track field labels.
const (
	fieldURL   = app.LabelURL
	fieldTitle = app.LabelTitle
	fieldTrack = app.LabelTrack
)

// openAdd starts the Add form, or reports why it cannot. With no Tracks yet, as in a
// fresh Workspace, the Track is typed in and saving adds it to workspace.json, so the
// first Lead needs no trip to Settings. A tracks list the app refused is not written
// over: the Owner fixes it in Settings first.
func (m *model) openAdd() tea.Cmd {
	if len(m.tracks) == 0 {
		if _, err := m.store.Tracks(); err != nil {
			m.err = errors.New("Add needs a Track, and workspace.json's tracks can't be read · 6 Settings › Tracking shows why")
			return nil
		}
	}
	f := forms.Render("Add a Lead", app.AddFields(m.tracks, m.now))
	for i := range f.Fields {
		switch {
		case m.plugin != "" && f.Fields[i].Label == fieldURL:
			// With the Plugin, enter on a URL fetches the ad and fills the fields below
			// it, so the form opens there.
			f.Fields[i].Note = "optional · enter fetches the ad"
		case m.plugin == "" && f.Fields[i].Label == fieldTitle:
			// Without it the URL is only an optional link, so the form opens on the
			// first field it needs: a title typed straight away lands in Title.
			f.Focus = i
		}
	}
	m.overlay = &formMode{form: f}
	return nil
}

// readAddValues reads the form's answers.
func readAddValues(f *form, now time.Time) app.FormAnswers { return app.ReadAnswers(f.Answer, now) }

// createFields turns the form's answers into the store's create fields.
func createFields(v app.FormAnswers) store.CreateFields { return v.CreateFields() }

// afterCreate shows the new Lead. Without fetched text it opens jd.md for pasting the
// description, when an Editor is chosen; with it, the fetched ad is written straight to jd.md and no editor is
// opened. The folder exists by now, so a failure here goes to the feedback line.
func (m *model) afterCreate(folder string, fields store.CreateFields, jd string) tea.Cmd {
	if !m.reload("") {
		return nil
	}
	m.toast = "Added Lead · " + titleLabel(fields.Title)
	if jd != "" {
		if err := m.store.WriteDocument(folder, "jd.md", []byte(jd)); err != nil {
			m.err = err
			return nil
		}
		m.selectFolder(folder)
		return nil
	}
	if !editorChosen(*m) {
		// Without a chosen Editor jd.md would open in vi, which a first-time user cannot
		// leave; say how to paste the description instead.
		m.selectFolder(folder)
		m.toast = noEditorJDHint
		if fields.URL != "" {
			m.toast = strings.TrimSuffix(noEditorJDHint, " or add a URL")
		}
		return nil
	}
	m.selectAfter = folder
	return m.editFile(folder, "jd.md")
}

// noEditorJDHint is the toast that replaces opening jd.md when no Editor is chosen.
const noEditorJDHint = "Paste the JD: pick an Editor (6 › This machine) or add a URL"

// submitAdd creates the Lead from the Add form, or keeps the form open with the error
// under its focused field: nothing typed is lost to a failed save.
func (fm *formMode) submitAdd(m *model, fields store.CreateFields) (mode, tea.Cmd) {
	if len(m.tracks) == 0 {
		// The first Track goes into workspace.json before the folder is made, so the new
		// Lead is never on a Track the list does not know.
		if err := m.store.AddTrack(fields.Track); err != nil {
			for i := range fm.form.Fields {
				if fm.form.Fields[i].Label == fieldTrack {
					fm.form.Focus = i
				}
			}
			fm.form.Focused().Err = m.errorText(err)
			return fm, nil
		}
		if tracks, err := m.store.Tracks(); err == nil {
			m.tracks = tracks
		}
	}
	folder, err := m.store.Create(fields, m.now())
	if err != nil {
		fm.form.Focused().Err = m.errorText(err)
		return fm, nil
	}
	jd := ""
	if fm.form.Fetched {
		jd = fm.form.Jd
	}
	return nil, m.afterCreate(folder, fields, jd)
}

// duplicateOf picks the match the Duplicate URL pop-up names: the first one still open,
// since a closed one is the least likely reason the Owner is adding the ad again.
func duplicateOf(matches []store.Application) store.Application {
	for _, a := range matches {
		if !closedStatus(a.Status) {
			return a
		}
	}
	return matches[0]
}

// selectFolder moves the cursor to an Application's row, widening filters that would hide it.
func (m *model) selectFolder(folder string) {
	for _, a := range m.apps {
		if a.Folder != folder {
			continue
		}
		screen, table := appLocation(a)
		for i, d := range screenDefs {
			if d.name == screen {
				m.screen = i
			}
		}
		for i, t := range m.views() {
			if t == table {
				m.table = i
			}
		}
		if !m.matches(a) {
			m.track, m.text, m.overlay = 0, "", nil
		}
		for i, r := range m.rows() {
			if r.Folder == folder {
				m.cursor = i
			}
		}
		return
	}
}
