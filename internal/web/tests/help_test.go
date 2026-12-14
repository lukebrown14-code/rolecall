package web_test

import (
	"regexp"
	"strings"
	"testing"

	appearance "github.com/lukebrown14-code/rolecall/internal/ui/theme"
)

// The Desktop app's Help page (W14): the Settings frame's own page, reached from its
// directory. Its words and glyphs come from help.go's tables, never from the template.

func TestHelpPageRendersWordsAndGlyphs(t *testing.T) {
	s := settingsStart(t)
	page := s.get("/settings/help")
	for _, heading := range []string{"Where things are", "Words", "Glyphs"} {
		if !strings.Contains(page, "<h2>"+heading+"</h2>") {
			t.Errorf("the Help page has no %s heading", heading)
		}
	}
	for _, w := range []string{"Application", "Status", "Lead", "Draft", "Track", "Ready", "Filtered", "Harness"} {
		if !strings.Contains(page, "<dt>"+w+"</dt>") {
			t.Errorf("the Words block has no %q", w)
		}
	}
	for _, g := range []string{"✓", "○", "—", "⚠"} {
		if !strings.Contains(page, `<dt class="help-mark">`+g+"</dt>") {
			t.Errorf("the Glyphs block has no %q", g)
		}
	}
}

// Help is reachable from the Settings directory, as the design's "Help and commands" row
// has it.
func TestHelpIsReachableFromTheSettingsDirectory(t *testing.T) {
	s := settingsStart(t)
	page := s.get("/settings")
	nav := between(t, page, `<nav class="directory"`, `</nav>`)
	if !strings.Contains(nav, `href="`+s.base+"/settings/help\"") || !strings.Contains(nav, ">Help</a>") {
		t.Errorf("the Settings directory has no Help link:\n%s", nav)
	}
	// Following it answers the Help page.
	if got := s.get("/settings/help"); !strings.Contains(got, "<h2>Words</h2>") {
		t.Error("the Help link does not answer the Help page")
	}
}

// The page's words and glyphs come from help.go's tables: the template holds none of them.
func TestHelpContentComesFromTheServerTable(t *testing.T) {
	body := read(t, "../templates/help.html")
	for _, literal := range []string{"Application", "Status", "Lead", "Draft", "Track", "Ready", "Filtered",
		"Harness", "✓", "○", "—", "⚠"} {
		if strings.Contains(body, literal) {
			t.Errorf("help.html hardcodes %q; the words and glyphs come from help.go", literal)
		}
	}
}

// Each glyph keeps the one meaning the glyph table gives it (internal/ui/theme/glyphs.go),
// so the page cannot explain a mark differently from the frame that draws it.
func TestHelpGlyphsKeepTheGlyphTablesMeanings(t *testing.T) {
	s := settingsStart(t)
	page := s.get("/settings/help")
	for _, g := range appearance.Legend() {
		if !strings.Contains(page, `<dt class="help-mark">`+g.Mark+"</dt>") {
			continue // a mark the Desktop app does not draw
		}
		if !strings.Contains(page, "<dd>"+g.Meaning+"</dd>") {
			t.Errorf("the page draws %q with a meaning the glyph table does not give it (%q)", g.Mark, g.Meaning)
		}
	}
}

// No colour outside app.css: the page's own stylesheet and template use tokens only.
func TestHelpHasNoColourLiterals(t *testing.T) {
	colour := regexp.MustCompile(`#[0-9A-Fa-f]{3,8}\b|\b(?:rgba?|hsla?|hwb|oklch|oklab|lab|lch|color-mix|light-dark)\(`)
	for _, name := range []string{"../templates/help.html", "../static/screens/help.css", "../help.go"} {
		if found := colour.FindString(read(t, name)); found != "" {
			t.Errorf("%s writes the colour %q; colours live in app.css", name, found)
		}
	}
}
