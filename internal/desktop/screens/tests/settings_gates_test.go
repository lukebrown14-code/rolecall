package screens_test

import (
	"net/url"
	"strings"
	"testing"
)

func TestSettingsDocumentsRowsAndWrites(t *testing.T) {
	t.Parallel()
	s := startMachineSettings(t)
	page := s.get("/settings?page=documents")
	// The fixture sets no lengths, so the defaults show, with their unit.
	letter := settingRow(t, page, "letter-length")
	says(t, letter, "Cover letter length", `name="letterWordMin" value="150"`, `name="letterWordCap" value="350"`, "words")
	says(t, settingRow(t, page, "resume-length"), "Resume length", `name="resumePageTarget" value="2"`)
	skills := url.Values{"key": {"key-skills"}, "keySkillsMin": {"6"}, "keySkillsMax": {"15"}}
	says(t, s.post("/settings/gate", skills), "Saved · Number of Key Skills: 6 to 15 skills")
	saved := s.file()
	says(t, saved, `"keySkillsMin": 6`, `"keySkillsMax": 15`)

	// A refused range writes neither end, and is said on the row without redrawing it, so what
	// was typed stays in both boxes.
	for _, tc := range []struct{ low, high, want string }{
		{"400", "300", "The first number must be lower than the second."},
		{"many", "300", "Enter whole numbers in both boxes."},
		{"few", "", "Enter whole numbers in both boxes."},
	} {
		out := s.post("/settings/gate", url.Values{"key": {"letter-length"}, "letterWordMin": {tc.low}, "letterWordCap": {tc.high}})
		says(t, out, `hx-swap-oob="innerHTML:#status-letter-length"`, tc.want)
		if strings.Contains(out, "settings-desk") || s.file() != saved {
			t.Errorf("%s to %s redrew the page or wrote: %s", tc.low, tc.high, out)
		}
	}

	// Both ends can move past the old range at once, and Undo takes both back.
	out := s.post("/settings/gate", url.Values{"key": {"letter-length"}, "letterWordMin": {"400"}, "letterWordCap": {"500"}})
	says(t, out, "Saved · Cover letter length: 400 to 500 words")
	says(t, s.post("/undo?n="+undoSeq(t, out), nil), "Undone ·")
	row := settingRow(t, s.get("/settings?page=documents"), "letter-length")
	says(t, row, `value="150"`, `value="350"`)
}

// A range is refused as a whole when either end changed since the form was drawn.
func TestSettingsGateOvertaken(t *testing.T) {
	t.Parallel()
	s := startMachineSettings(t)
	row := settingRow(t, s.get("/settings?page=documents"), "letter-length")
	if err := another(t, s.root).SetGate("letterWordMin", "200"); err != nil {
		t.Fatal(err)
	}
	other := s.file()
	out := s.post("/settings/gate", url.Values{"key": {"letter-length"}, "letterWordMin": {"150"}, "letterWordCap": {"400"}, "was": {hiddenValue(t, row, "was")}})
	says(t, out, "This changed while you were editing", "200 to 350 words")
	if s.file() != other {
		t.Error("the refused write changed the settings")
	}
}

func TestResumeLengthInDocumentsSettings(t *testing.T) {
	t.Parallel()
	s := startMachineSettings(t)
	says(t, s.post("/settings/gate", url.Values{"key": {"resume-length"}, "resumePageTarget": {"3"}}), "Saved · Resume length: 3 pages at most", "3-page resume")
	says(t, s.post("/settings/gate", url.Values{"key": {"resume-length"}, "resumePageTarget": {"0"}}), "Enter a page target from 1 to 10")
	says(t, s.get("/settings?page=documents"), "3-page resume")
}
