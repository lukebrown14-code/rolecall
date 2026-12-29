package screens_test

import (
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

const guardrailsPage = "/settings?page=ai-guardrails"

func (s *settings) setGuardrail(guardrail, mode string) string {
	s.t.Helper()
	return s.post("/settings/guardrail", url.Values{"guardrail": {guardrail}, "mode": {mode}})
}

// mode is what the Workspace holds for one Guardrail, read by another program's Store.
func (s *settings) mode(g store.Guardrail) store.GuardrailMode {
	s.t.Helper()
	modes, err := another(s.t, s.root).GuardrailModes()
	if err != nil {
		s.t.Fatal(err)
	}
	return modes[g]
}

func TestGuardrailsPageShowsEachOneAndItsMode(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	page := s.get(guardrailsPage)
	says(t, page, "<h2>AI guardrails</h2>", ">AI guardrails<small>All ask each time</small>", "Block", "Ask each time", "Allow", "everyday work",
		"Some clients can answer the prompt for you, so Ask each time is weaker than Block.")
	at := 0
	for _, g := range []struct{ id, name, covers string }{
		{"profile", "Profile", "facts"}, {"form_answers", "Form answers", "answers"}, {"applications", "Applications", "Status"},
		{"documents", "Documents and files", "CV"}, {"tracks", "Tracks", "role families"}, {"settings", "Search and settings", "job boards"},
	} {
		i := strings.Index(page[at:], `data-setting="guardrail-`+g.id+`"`)
		if i < 0 {
			t.Fatalf("%s is missing or out of order", g.name)
		}
		at += i
		row := settingRow(t, page, "guardrail-"+g.id)
		// The buttons are a named group that says which is pressed, for a screen reader, and
		// real submit buttons, for the keyboard.
		says(t, row, `<div class="setting-label">`+g.name+`</div>`, g.covers, "asks you first", `role="group" aria-label="`+g.name+`"`,
			`<button type="submit" class="choice"`, `aria-pressed="false">Block</button>`, `aria-pressed="false">Allow</button>`)
		if pressed(row) != "Ask each time" {
			t.Errorf("%s shows %q pressed:\n%s", g.name, pressed(row), row)
		}
	}
}

func TestAGuardrailIsSetFromItsButtons(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	answer := s.setGuardrail("form_answers", "block")
	says(t, answer, "Form answers: Block")
	row := settingRow(t, answer, "guardrail-form_answers")
	says(t, row, "refuses")
	if pressed(row) != "Block" || s.mode(store.GuardrailFormAnswers) != store.GuardrailBlock || s.mode(store.GuardrailProfile) != store.GuardrailAsk {
		t.Errorf("after Block, the row shows %q and the Workspace holds %q", pressed(row), s.mode(store.GuardrailFormAnswers))
	}
	says(t, s.get(guardrailsPage), ">AI guardrails<small>1 of 6 blocked</small>")

	answer = s.setGuardrail("form_answers", "ask")
	says(t, answer, "Form answers: Ask each time")
	if row := settingRow(t, answer, "guardrail-form_answers"); pressed(row) != "Ask each time" || s.mode(store.GuardrailFormAnswers) != store.GuardrailAsk {
		t.Errorf("after Ask each time, the row shows %q and the Workspace holds %q", pressed(row), s.mode(store.GuardrailFormAnswers))
	}

	says(t, s.setGuardrail("form_answers", "allow"), "Form answers: Allow")
	says(t, s.get(guardrailsPage), ">AI guardrails<small>5 of 6 ask each time</small>")
	if got := s.mode(store.GuardrailFormAnswers); got != store.GuardrailAllow {
		t.Errorf("after Allow the Workspace holds %q", got)
	}
	log, err := os.ReadFile(filepath.Join(s.root, store.ActivityFile))
	if err != nil {
		t.Fatal(err)
	}
	says(t, string(log), `"guardrail":"Form answers","mode":"block"`, `"guardrail":"Form answers","mode":"allow"`)
}

// An Undo would loosen a Guardrail with no chance to warn first, so a mode has none.
func TestAGuardrailChangeOffersNoUndo(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	if answer := s.setGuardrail("profile", "block"); strings.Contains(answer, "/undo?") {
		t.Errorf("a mode change offers Undo:\n%s", answer)
	}
	// The Undo of an earlier change still takes back that change, and only that.
	n := undoSeq(t, s.post("/settings/search/preferred", url.Values{"preferred_place": {"Australia"}}))
	s.setGuardrail("tracks", "block")
	s.post("/undo?n="+n, nil)
	if s.mode(store.GuardrailTracks) != store.GuardrailBlock || strings.Contains(s.file(), "preferred_place") {
		t.Errorf("Undo left Tracks at %q and the settings %s", s.mode(store.GuardrailTracks), s.file())
	}
}

func TestAGuardrailTakesOnlyTheModesOffered(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	s.setGuardrail("profile", "block")
	for _, bad := range [][2]string{{"profile", "Ask"}, {"profile", ""}, {"profile", "open"}, {"other", "allow"}, {"", "allow"}} {
		says(t, s.setGuardrail(bad[0], bad[1]), "There is no such setting.")
	}
	if got := s.mode(store.GuardrailProfile); got != store.GuardrailBlock {
		t.Errorf("Profile = %q, want it still at block", got)
	}
}
