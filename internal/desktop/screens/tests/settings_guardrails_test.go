package screens_test

import (
	"database/sql"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

const (
	guardrailsPage    = "/settings?page=ai-guardrails"
	guardrailsAllPath = "/settings/guardrails/all"
)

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

// warning is a request's answer as the dialog shows it: the HX headers that open it, and the
// form inside.
type warning struct {
	retarget, reswap, body string
}

func (s *settings) ask(target string, values url.Values) warning {
	s.t.Helper()
	w := s.answer(s.request(target, values))
	return warning{w.Header().Get("HX-Retarget"), w.Header().Get("HX-Reswap"), w.Body.String()}
}

// accept is what pressing Accept the risk posts: the form the warning drew, as it drew it.
func (w warning) accept(s *settings, target string) string {
	s.t.Helper()
	return s.post(target, formOf(s.t, w.body))
}

// formOf is the hidden fields of the first form in html.
func formOf(t *testing.T, html string) url.Values {
	t.Helper()
	values := url.Values{}
	for _, m := range regexp.MustCompile(`<input type="hidden" name="([^"]*)" value="([^"]*)"`).FindAllStringSubmatch(html, -1) {
		values.Add(m[1], m[2])
	}
	if len(values) == 0 {
		t.Fatalf("the form carries nothing:\n%s", html)
	}
	return values
}

// loosen sets a Guardrail to a looser mode through its warning.
func (s *settings) loosen(first, guardrail, mode string) string {
	s.t.Helper()
	if !strings.Contains(first, "Accept the risk") {
		return first
	}
	return s.post("/settings/guardrail", formOf(s.t, first))
}

func TestGuardrailsPageShowsEachOneAndItsMode(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	page := s.get(guardrailsPage)
	says(t, page, "<h2>What it may change</h2>", ">What it may change<small>All ask each time</small>", "Block", "Ask each time", "Allow", "Saving Leads and writing documents always goes ahead",
		"answer an Ask each time prompt automatically, so it is weaker than Block")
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
		says(t, row, `<h4 class="setting-label">`+g.name+`</h4>`, g.covers, `role="group" aria-label="`+g.name+`"`,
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
	if pressed(row) != "Block" || s.mode(store.GuardrailFormAnswers) != store.GuardrailBlock || s.mode(store.GuardrailProfile) != store.GuardrailAsk {
		t.Errorf("after Block, the row shows %q and the Workspace holds %q", pressed(row), s.mode(store.GuardrailFormAnswers))
	}
	says(t, s.get(guardrailsPage), ">What it may change<small>1 of 6 blocked</small>")

	answer = s.loosen(s.setGuardrail("form_answers", "ask"), "form_answers", "ask")
	says(t, answer, "Form answers: Ask each time")
	if row := settingRow(t, answer, "guardrail-form_answers"); pressed(row) != "Ask each time" || s.mode(store.GuardrailFormAnswers) != store.GuardrailAsk {
		t.Errorf("after Ask each time, the row shows %q and the Workspace holds %q", pressed(row), s.mode(store.GuardrailFormAnswers))
	}

	says(t, s.loosen(s.setGuardrail("form_answers", "allow"), "form_answers", "allow"), "Form answers: Allow")
	says(t, s.get(guardrailsPage), ">What it may change<small>5 of 6 ask each time</small>")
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

// A looser mode is not saved until the Owner accepts a warning that names what it lets the AI
// change. Looking at the warning, and cancelling it, change nothing.
func TestLooseningAGuardrailNeedsTheWarningAccepted(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	s.setGuardrail("form_answers", "block")

	w := s.ask("/settings/guardrail", url.Values{"guardrail": {"form_answers"}, "mode": {"allow"}})
	says(t, w.body, "Accept the risk", "Form answers", "It could change or remove the answers you reuse on application forms, without asking you.", "Block", "Allow")
	if w.retarget != "#dialog-body" || w.reswap != "innerHTML" {
		t.Errorf("the warning is sent to %q by %q, so it cannot open the dialog", w.retarget, w.reswap)
	}
	if got := s.mode(store.GuardrailFormAnswers); got != store.GuardrailBlock {
		t.Errorf("a warning not yet accepted saved %q", got)
	}
	row := settingRow(t, s.get(guardrailsPage), "guardrail-form_answers")
	if pressed(row) != "Block" {
		t.Errorf("after the warning is dismissed the page shows %q", pressed(row))
	}

	says(t, w.accept(s, "/settings/guardrail"), "Form answers: Allow")
	if got := s.mode(store.GuardrailFormAnswers); got != store.GuardrailAllow {
		t.Errorf("after Accept the risk the Workspace holds %q", got)
	}
}

// Going from Block to Ask each time loosens, and its warning does not say the Owner is no
// longer asked.
func TestTheWarningSaysWhetherTheOwnerIsStillAsked(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	s.post(guardrailsAllPath, url.Values{"mode": {"block"}})
	asks := s.ask(guardrailsAllPath, url.Values{"mode": {"ask"}}).body
	says(t, asks, "Accept the risk", "<b>Profile</b>: Block to Ask each time", "once you approve each change",
		"It could change your Profile and the facts in it, once you approve.")
	silent(t, asks, "without you being asked", "without asking you", "goes ahead")
	allows := s.ask(guardrailsAllPath, url.Values{"mode": {"allow"}}).body
	says(t, allows, "without you being asked", "It could change your Profile and the facts in it, without asking you.")
	silent(t, allows, "once you approve", "goes ahead")
	if n := strings.Count(allows, "It could "); n != len(store.Guardrails) {
		t.Errorf("the warning says what the AI could do for %d Guardrails, want each of the six:\n%s", n, allows)
	}
}

// Making a Guardrail stricter takes effect at once, with nothing to accept.
func TestTighteningAGuardrailSavesAtOnce(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	w := s.ask("/settings/guardrail", url.Values{"guardrail": {"tracks"}, "mode": {"block"}})
	silent(t, w.body, "Accept the risk")
	says(t, w.body, "Tracks: Block")
	if w.retarget != "" || s.mode(store.GuardrailTracks) != store.GuardrailBlock {
		t.Errorf("tightening was redirected to %q and holds %q", w.retarget, s.mode(store.GuardrailTracks))
	}
}

// The Owner accepted a warning about the modes it described. If any of them is no longer in
// force the acceptance does not carry over, and the warning is drawn again for the new ones.
func TestAcceptanceCoversOnlyTheModesTheWarningDescribed(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	s.setGuardrail("profile", "block")
	w := s.ask("/settings/guardrail", url.Values{"guardrail": {"profile"}, "mode": {"allow"}})
	says(t, w.body, "Block to Allow")

	// Another window moves Profile to Ask each time before Accept the risk is pressed.
	if err := another(t, s.root).SetGuardrailModes(map[store.Guardrail]store.GuardrailMode{store.GuardrailProfile: store.GuardrailAsk}); err != nil {
		t.Fatal(err)
	}
	again := w.accept(s, "/settings/guardrail")
	says(t, again, "Accept the risk", "Ask each time to Allow")
	silent(t, again, "Block to Allow", "Saved")
	if got := s.mode(store.GuardrailProfile); got != store.GuardrailAsk {
		t.Errorf("a stale acceptance saved %q", got)
	}

	// The new warning is the one that can be accepted.
	says(t, s.post("/settings/guardrail", formOf(t, again)), "Profile: Allow")
	if got := s.mode(store.GuardrailProfile); got != store.GuardrailAllow {
		t.Errorf("after the new warning is accepted the Workspace holds %q", got)
	}
}

// Acceptance posted without the warning's own form, or for a mode that was not described, is
// not an acceptance.
func TestAnAcceptanceTheWarningDidNotDrawSavesNothing(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	s.setGuardrail("profile", "block")
	for name, values := range map[string]url.Values{
		"no modes described": {"guardrail": {"profile"}, "mode": {"allow"}, "accept": {"1"}},
		"a different mode":   {"guardrail": {"profile"}, "mode": {"allow"}, "accept": {"1"}, "held": {"profile:ask"}},
		"another Guardrail":  {"guardrail": {"profile"}, "mode": {"allow"}, "accept": {"1"}, "held": {"tracks:block"}},
		"no accept":          {"guardrail": {"profile"}, "mode": {"allow"}, "held": {"profile:block"}},
	} {
		says(t, s.post("/settings/guardrail", values), "Accept the risk")
		if got := s.mode(store.GuardrailProfile); got != store.GuardrailBlock {
			t.Errorf("%s: Profile = %q", name, got)
		}
	}
}

// A stored value Rolecall cannot read is in force as Block, so Allow over it loosens.
func TestReplacingADamagedModeWithAllowIsLoosening(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	s.setGuardrail("tracks", "block") // the preference now exists
	db, err := sql.Open("sqlite", filepath.Join(s.root, "rolecall.sqlite")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.Exec(`UPDATE preferences SET value = json_set(value, '$.documents', 'wide open') WHERE name = 'ai_guardrails'`)
	if closeErr := db.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if err != nil {
		t.Fatal(err)
	}
	w := s.ask("/settings/guardrail", url.Values{"guardrail": {"documents"}, "mode": {"allow"}})
	says(t, w.body, "Accept the risk", "Block to Allow")
	if got := s.mode(store.GuardrailDocuments); got != store.GuardrailBlock {
		t.Errorf("Documents and files = %q before the warning was accepted", got)
	}
}

// Set all asks once, however many Guardrails it loosens, and writes all six together.
func TestSetAllAsksOnceAndWritesAllSix(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	all := func(mode string) url.Values { return url.Values{"mode": {mode}} }
	says(t, s.ask(guardrailsAllPath, all("block")).body, "Set all: Block")
	for _, g := range store.Guardrails {
		if got := s.mode(g); got != store.GuardrailBlock {
			t.Errorf("after Set all to Block, %s holds %q", g, got)
		}
	}
	w := s.ask(guardrailsAllPath, all("allow"))
	if n := strings.Count(w.body, `<form`); n != 1 {
		t.Errorf("Set all drew %d forms, want one warning", n)
	}
	for _, name := range []string{"Profile", "Form answers", "Applications", "Documents and files", "Tracks", "Search and settings"} {
		says(t, w.body, "<b>"+name+"</b>: Block to Allow")
	}
	if got := s.mode(store.GuardrailProfile); got != store.GuardrailBlock {
		t.Errorf("a warning not yet accepted saved %q", got)
	}
	says(t, w.accept(s, guardrailsAllPath), "Saved")
	for _, g := range store.Guardrails {
		if got := s.mode(g); got != store.GuardrailAllow {
			t.Errorf("after Set all to Allow, %s holds %q", g, got)
		}
	}
}

// Set all names only what it loosens, and one Guardrail still changes alone afterwards.
func TestSetAllShowsMixedAndOneGuardrailCanStillChange(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	testenv.AllowGuardrails(t, another(t, s.root))
	says(t, s.get(guardrailsPage), ">All six at once<")
	if row := settingRow(t, s.get(guardrailsPage), "guardrail-all"); pressed(row) != "Allow" || strings.Contains(row, "Mixed") {
		t.Errorf("with all six at Allow, Set all shows %q:\n%s", pressed(row), row)
	}
	// One at Ask makes them differ. Set all to Allow then loosens only that one.
	if err := another(t, s.root).SetGuardrailModes(map[store.Guardrail]store.GuardrailMode{store.GuardrailTracks: store.GuardrailAsk}); err != nil {
		t.Fatal(err)
	}
	s.setGuardrail("profile", "block")
	row := settingRow(t, s.get(guardrailsPage), "guardrail-all")
	says(t, row, "Mixed")
	if pressed(row) != "" {
		t.Errorf("Set all shows %q pressed while the six differ", pressed(row))
	}
	w := s.ask(guardrailsAllPath, url.Values{"mode": {"allow"}})
	says(t, w.body, "<b>Profile</b>: Block to Allow", "<b>Tracks</b>: Ask each time to Allow")
	silent(t, w.body, "<b>Applications</b>")
	says(t, w.accept(s, guardrailsAllPath), "Saved")

	// After Set all, a single Guardrail is tightened on its own and Set all shows Mixed.
	says(t, s.setGuardrail("applications", "block"), "Applications: Block")
	says(t, s.get(guardrailsPage), "Mixed")
	if s.mode(store.GuardrailApplications) != store.GuardrailBlock || s.mode(store.GuardrailProfile) != store.GuardrailAllow {
		t.Error("changing one Guardrail after Set all changed another")
	}
}

// No Undo exists that could put a Guardrail back to a looser mode: neither a change nor Set
// all offers one, and an Undo left from an earlier setting writes that setting only.
func TestNoUndoCanLoosenAGuardrail(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	s.setGuardrail("profile", "block")
	n := undoSeq(t, s.post("/settings/search/preferred", url.Values{"preferred_place": {"Australia"}}))
	for _, answer := range map[string]string{
		"tighten":  s.setGuardrail("tracks", "block"),
		"set all":  s.post(guardrailsAllPath, url.Values{"mode": {"block"}}),
		"loosen":   s.loosen(s.setGuardrail("tracks", "allow"), "tracks", "allow"),
		"loosened": s.loosen(s.post(guardrailsAllPath, url.Values{"mode": {"allow"}}), "", ""),
	} {
		silent(t, answer, "/undo?")
	}
	s.setGuardrail("documents", "block")
	s.post("/undo?n="+n, nil)
	if got := s.mode(store.GuardrailDocuments); got != store.GuardrailBlock {
		t.Errorf("Undo left Documents and files at %q", got)
	}
}

// The page says what is always protected, and the limits of Guardrails, so that Allow is not
// read as more or less than it is.
func TestGuardrailsPageSaysWhatIsAlwaysProtectedAndTheLimits(t *testing.T) {
	t.Parallel()
	page := settingsStart(t).get(guardrailsPage)
	protected := settingRow(t, page, "guardrail-protected")
	says(t, page, "Always protected", "What this cannot stop")
	says(t, protected, "Only you can trust a link", "Status history", "can never delete one", "Backups and Workspaces",
		"cannot save over", "keeps the copies", "has to confirm that you asked", "your approval before")
	silent(t, protected, "confirmed: true", "Revision")
	limits := settingRow(t, page, "guardrail-limits")
	says(t, limits, "do not stop an AI client that has direct access to the Workspace files", "answer", "automatically")
}

// The warning is a dialog the keyboard and a screen reader can use: its first control is the
// safe choice, and it names its commit exactly.
func TestTheWarningStartsOnCancel(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	s.setGuardrail("profile", "block")
	body := s.ask("/settings/guardrail", url.Values{"guardrail": {"profile"}, "mode": {"allow"}}).body
	says(t, body, `<h2 id="dialog-title">`, `autofocus aria-describedby="guardrail-risk">Cancel</button>`, `class="button-primary">Accept the risk</button>`, `id="guardrail-risk"`)
	if strings.Count(body, "autofocus") != 1 || strings.Index(body, "Cancel</button>") > strings.Index(body, "Accept the risk") {
		t.Errorf("focus must start on Cancel, which comes before the commit:\n%s", body)
	}
}

// Accepting is judged on the Guardrails alone: an unrelated setting changed meanwhile does
// not refuse it, and does not make the Owner accept again.
func TestAcceptanceSurvivesAnUnrelatedSettingChange(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	s.setGuardrail("profile", "block")
	w := s.ask("/settings/guardrail", url.Values{"guardrail": {"profile"}, "mode": {"allow"}})
	s.post("/settings/search/preferred", url.Values{"preferred_place": {"Australia"}})
	says(t, w.accept(s, "/settings/guardrail"), "Profile: Allow")
	if got := s.mode(store.GuardrailProfile); got != store.GuardrailAllow {
		t.Errorf("Profile = %q", got)
	}
}
