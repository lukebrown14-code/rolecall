package screens_test

import (
	"strings"
	"testing"
)

// The part of the directory an AI client needs starts folded until one has connected, and
// opens by itself on one of its own pages.
func TestSettingsFoldsWhatOnlyAnAIUses(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	const fold, open = `<details class="directory-fold" id="directory-fold">`, `<details class="directory-fold" id="directory-fold" open>`
	for _, page := range []string{"/settings", "/profile"} {
		says(t, s.get(page), fold)
	}
	says(t, s.get("/settings?page=job-search"), open)
	says(t, s.get("/profile?view=evidence"), open)
	if err := another(t, s.root).RecordClientConnection(t.Context(), "Claude Code"); err != nil {
		t.Fatal(err)
	}
	for _, page := range []string{"/settings", "/profile"} {
		says(t, s.get(page), open)
	}
	says(t, s.get("/settings"), ">Connect your AI<small>Claude Code</small>")
}

// About your AI lists what a client can read, and each thing leads to where it is changed.
func TestSettingsSaysWhatTheAIReads(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	page := s.get("/settings?page=about-your-ai")
	says(t, page, "<h2>About your AI</h2>", "Nothing is connected, so nothing reads these pages.", "Private notes", ">Experience, projects and education</a>", ">Tracks</a>")
	_, sheet, _ := strings.Cut(page, `<dl class="reads">`)
	for _, link := range addresses(sheet, "href", "?") {
		if target := s.get(strings.TrimPrefix(link, s.base)); strings.Contains(link, "/settings") && strings.Contains(target, "<h2>About your AI</h2>") {
			t.Errorf("%s opens no page of its own", link)
		}
	}
	if err := another(t, s.root).RecordClientConnection(t.Context(), "Claude Code"); err != nil {
		t.Fatal(err)
	}
	silent(t, s.get("/settings?page=about-your-ai"), "Nothing is connected")
}
