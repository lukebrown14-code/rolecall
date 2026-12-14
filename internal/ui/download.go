package ui

import (
	"fmt"
	"os"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/lukebrown14-code/rolecall/internal/app"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// WithDownloads sets the folder that `d` copies upload-ready PDFs into.
func WithDownloads(dir string) Option { return func(m *model) { m.downloads = dir } }

// downloadState is a download paused on a name clash, awaiting the Owner's y/n.
type downloadState = app.Download

// download copies every out/*.pdf of the Application into the downloads folder, asking
// before overwriting a file of the same name, then reveals the folder and reports the count.
func (m *model) download(a store.Application) tea.Cmd {
	return m.startDownload(app.ApplicationDownload(m.store, a, m.downloads))
}

// downloadCV copies a CV's built PDF into the downloads folder, as download does for an
// Application's.
func (m *model) downloadCV(cv store.CV) tea.Cmd {
	return m.startDownload(app.CVDownload(m.store, cv, m.downloads))
}

func (m *model) startDownload(d downloadState) tea.Cmd {
	next, cmd := m.continueDownload(d)
	m.overlay = next
	return cmd
}

// continueDownload copies the rest of the PDFs, returning the mode that pauses on the next
// clash, or nil when the copy is done.
func (m *model) continueDownload(d downloadState) (mode, tea.Cmd) {
	clash, err := d.Copy()
	if clash {
		return &downloadMode{state: d}, nil
	}
	if err != nil {
		m.err = err
		return nil, nil
	}
	noun := "PDFs"
	if d.Copied() == 1 {
		noun = "PDF"
	}
	m.toast = fmt.Sprintf("Saved %d %s → %s", d.Copied(), noun, displayPath(m.downloads))
	return nil, m.openPath(d.Folder(), m.downloads, true)
}

// answerDownload applies y/a/n/esc to the pending clash; other keys leave the prompt open.
func (m *model) answerDownload(d downloadState, key string) (mode, tea.Cmd) {
	var err error
	switch key {
	case "y":
		err = d.Overwrite()
	case "a":
		err = d.OverwriteRest()
	case "n":
		d.Skip()
	case "esc":
		return nil, nil
	default:
		return &downloadMode{state: d}, nil
	}
	if err != nil {
		m.err = err
		return nil, nil
	}
	return m.continueDownload(d)
}

// displayPath abbreviates the home folder to ~.
func displayPath(path string) string {
	if home, err := os.UserHomeDir(); err == nil && home != "" && strings.HasPrefix(path, home+string(os.PathSeparator)) {
		return "~" + path[len(home):]
	}
	return path
}
