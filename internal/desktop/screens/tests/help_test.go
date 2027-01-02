package screens_test

import (
	"regexp"
	"strings"
	"testing"
)

// The Desktop app's Help page (W14). Its words and glyphs come from help.go's tables, never from the template.

func TestHelpPageRendersWordsAndGlyphs(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	page := s.get("/help")
	for _, heading := range []string{"Where things are", "Words", "Glyphs", "Document meters"} {
		if !strings.Contains(page, "<h2>"+heading+"</h2>") {
			t.Errorf("the Help page has no %s heading", heading)
		}
	}
	for _, w := range []string{"Application", "Status", "Lead", "Draft", "Track", "Ready", "Filtered", "Harness", "Waiting to hear", "Closed", "Guardrail"} {
		if !strings.Contains(page, "<dt>"+w+"</dt>") {
			t.Errorf("the Words block has no %q", w)
		}
	}
	for _, g := range []string{"✓", "○", "—", "⚠"} {
		if !strings.Contains(page, `<dt class="help-mark">`+g+"</dt>") {
			t.Errorf("the Glyphs block has no %q", g)
		}
	}
	says(t, page, "Accept the risk", "Mixed", "<h1>Help</h1>", `href="#words"`, "What you have sent and how long it has been silent.", "Hold Shift to tick all the rows between two.", "0 of 2 files available", "1 of 2 files available", "2 of 2 files available",
		"return to the list", "the menu on the left still offers Undo last change")
}

// The page's words and glyphs come from help.go's tables: the template holds none of them.
func TestHelpContentComesFromTheServerTable(t *testing.T) {
	t.Parallel()
	body := read(t, "../templates/help.html")
	for _, literal := range []string{"Application", "Status", "Lead", "Draft", "Track", "Ready", "Filtered",
		"Harness", "✓", "○", "—", "⚠"} {
		if strings.Contains(body, literal) {
			t.Errorf("help.html hardcodes %q; the words and glyphs come from help.go", literal)
		}
	}
}

// No colour outside app.css: the page's own stylesheet and template use tokens only.
func TestHelpHasNoColourLiterals(t *testing.T) {
	t.Parallel()
	colour := regexp.MustCompile(`#[0-9A-Fa-f]{3,8}\b|\b(?:rgba?|hsla?|hwb|oklch|oklab|lab|lch|color-mix|light-dark)\(`)
	for _, name := range []string{"../templates/help.html", "../static/screens/help.css", "../help.go"} {
		if found := colour.FindString(read(t, name)); found != "" {
			t.Errorf("%s writes the colour %q; colours live in app.css", name, found)
		}
	}
}

// Help describes all three modes of an AI guardrail and says which one applies at first.
func TestHelpDescribesEveryGuardrailMode(t *testing.T) {
	t.Parallel()
	says(t, settingsStart(t).get("/help"), "Block refuses", "Ask each time has the client ask you first, and is where each one starts", "Allow lets it go ahead")
}
