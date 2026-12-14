package ui

import (
	"context"
	"strings"

	tea "charm.land/bubbletea/v2"
	"github.com/lukebrown14-code/rolecall/internal/app"
)

// fetchFinished is a URL fetch's outcome, delivered to the open form.
type fetchFinished = app.FetchResult

// fetching reports whether a URL fetch is in flight in the open form.
func (m model) fetching() bool {
	fm, _ := m.overlay.(*formMode)
	return fm != nil && fm.form.Fetching
}

// wantsFetch reports whether Enter on the URL would fetch, ignoring whether a captured
// run is already in flight.
func (fm *formMode) wantsFetch(m *model) bool {
	f := fm.form
	return fm.editOf == nil &&
		f.Focused().Label == fieldURL && strings.TrimSpace(f.Value(fieldURL)) != ""
}

// startFetch checks the URL for a duplicate first: a known URL shows the existing
// warning and never fetches. A new URL starts a fetch with a spinner.
func (fm *formMode) startFetch(m *model) (mode, tea.Cmd) {
	url := strings.TrimSpace(fm.form.Value(fieldURL))
	matches, err := m.store.FindByURL(url)
	if err != nil {
		m.err = err
		return fm, nil
	}
	if len(matches) > 0 {
		return &duplicateMode{existing: matches[0], fields: createFields(readAddValues(fm.form, m.now()))}, nil
	}
	fm.form.Fetching, fm.form.FetchErr = true, ""
	m.capturedRun = true
	return fm, tea.Batch(m.fetch(url), m.spinner.Tick)
}

// fetch reads the ad off the UI's loop, so the form stays responsive; the URL field shows
// the spinner until fetchFinished arrives.
func (m model) fetch(url string) tea.Cmd {
	s := m.store
	return func() tea.Msg { return app.FetchAd(context.Background(), s, url) }
}

// finishFetch records a fetch's result on the form. A success fills Title, Company and
// Closes only where they are still empty and shows the signals; the URL is never
// overwritten. A failure shows one line and lets the form go on by hand.
func (fm *formMode) finishFetch(m *model, done fetchFinished) {
	f := fm.form
	f.Fetching = false
	if strings.TrimSpace(f.Value(fieldURL)) != done.URL {
		return // the URL changed while the fetch was in flight
	}
	if done.Failed != "" {
		f.FetchErr, f.Signals, f.Fetched, f.Jd = done.Failed, nil, false, ""
		return
	}
	f.FetchErr, f.Signals = "", done.Signals
	f.Fetched, f.Jd = true, done.JD
	if strings.TrimSpace(f.Value("Title")) == "" && done.Meta.Role != "" {
		f.SetValue("Title", done.Meta.Role)
	}
	if strings.TrimSpace(f.Value("Company")) == "" && done.Meta.Company != "" {
		f.SetValue("Company", done.Meta.Company)
	}
	if strings.TrimSpace(f.Value("Closes")) == "" && done.Meta.Closes != "" {
		f.SetValue("Closes", done.Meta.Closes)
	}
}
