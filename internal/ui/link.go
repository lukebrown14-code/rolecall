package ui

import (
	"errors"

	tea "charm.land/bubbletea/v2"
	"github.com/lukebrown14-code/rolecall/internal/app"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// An Application's link is its job ad (app.WebLink). w opens it in the browser and c
// copies it.

// ClipboardWriter puts text on the system clipboard.
type ClipboardWriter func(string) error

// WithClipboard injects the clipboard writer; tests use it to see what was copied.
func WithClipboard(w ClipboardWriter) Option { return func(m *model) { m.clipboard = w } }

// linkCopied reports the system clipboard write that follows c.
type linkCopied struct{ err error }

// webLink is the Application's ad URL when it has one w and c can use.
func webLink(a store.Application) (string, bool) { return app.WebLink(a) }

// hasLink reports whether the current row has a link w and c can use.
func hasLink(m model) bool {
	a, ok := m.current()
	if !ok || a.Malformed != nil {
		return false
	}
	_, ok = webLink(a)
	return ok
}

// openLink opens the current Application's ad in the browser.
func (m *model) openLink() tea.Cmd {
	a, ok := m.current()
	if !ok {
		return nil
	}
	link, ok := webLink(a)
	if !ok {
		return nil
	}
	return m.openPath(a.Folder, link, false)
}

// copyLink copies the current Application's ad URL. The terminal is asked too (OSC 52),
// so the copy also works over SSH and where no clipboard program is installed.
func (m *model) copyLink() tea.Cmd {
	a, ok := m.current()
	if !ok {
		return nil
	}
	link, ok := webLink(a)
	if !ok {
		return nil
	}
	write := m.clipboard
	return tea.Batch(tea.SetClipboard(link), func() tea.Msg { return linkCopied{err: app.CopyLink(link, write)} })
}

// linkCopiedToast is what the feedback line says once the copy has run.
func (m model) linkCopied(msg linkCopied) model {
	switch {
	case msg.err == nil:
		m.toast = "Copied link"
	case errors.Is(msg.err, app.ErrNoClipboard):
		// Only the terminal was asked; most terminals honour it, some (Terminal.app) do not.
		m.toast = "Copied link through the terminal"
	default:
		m.err = msg.err
	}
	return m
}
