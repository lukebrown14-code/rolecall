package screens_test

import (
	"regexp"
	"strings"
	"testing"
)

// The Help page's words come from help.go's table, never from the template.

func TestHelpSaysWhereThingsAreAndWhatWordsMean(t *testing.T) {
	t.Parallel()
	page := settingsStart(t).get("/help")
	for _, heading := range []string{"Where things are", "Words", "Using the keyboard"} {
		if !strings.Contains(page, "<h2>"+heading+"</h2>") {
			t.Errorf("the Help page has no %s heading", heading)
		}
	}
	// Every screen the side bar names, but Help itself, and the words a newcomer meets.
	for _, w := range []string{"Today", "Leads", "Preparing", "Waiting to hear", "Interviews &amp; offers", "All applications", "Search", "How it’s going", "Profile", "Settings",
		"Status", "Lead", "Fit", "Draft", "Track", "Ready", "Filtered", "AI client", "Closed", "Guardrail"} {
		if !strings.Contains(page, "<dt>"+w+"</dt>") {
			t.Errorf("Help does not explain %q", w)
		}
	}
	says(t, page, "<h1>Help</h1>", "How well you match the role: High, Medium or Low.", "A page shows 20 rows", "Tick every row between two.")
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
