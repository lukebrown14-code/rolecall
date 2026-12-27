package screens_test

import (
	"net/url"
	"strings"
	"testing"
)

func TestSettingsDocumentsRowsAndWrites(t *testing.T) {
	s := startMachineSettings(t)
	page := s.get("/settings?group=Documents")
	for _, label := range []string{"Cover letter maximum", "Cover letter minimum", "Key Skills minimum", "Key Skills maximum"} {
		if !strings.Contains(page, label) {
			t.Errorf("Documents has no %q row", label)
		}
	}
	// The fixture sets no gates, so the defaults show, with their unit.
	if !strings.Contains(page, "350 words") || !strings.Contains(page, "8 skills") {
		t.Errorf("Documents does not show the default gates: %s", page)
	}
	if out := s.post("/settings/gate", url.Values{"key": {"keySkillsMax"}, "value": {"15"}}); !strings.Contains(out, "Saved Key Skills maximum: 15 skills") {
		t.Errorf("saving a gate said %q", out)
	}
	if ws := s.file(); !strings.Contains(ws, `"keySkillsMax": 15`) {
		t.Errorf("the gate did not land: %s", ws)
	}
	// A refused value keeps what was typed and says how to fix it.
	before := s.file()
	out := s.post("/settings/gate", url.Values{"key": {"letterWordCap"}, "value": {"10"}})
	if s.file() != before {
		t.Error("a refused gate wrote the file")
	}
	if !strings.Contains(out, "above the minimum") || !strings.Contains(out, `value="10"`) {
		t.Errorf("the refusal does not keep the typed value and the fix: %s", out)
	}
	// Undo puts the old value back through the same writer.
	out = s.post("/settings/gate", url.Values{"key": {"keySkillsMax"}, "value": {"12"}})
	if out = s.post("/undo?n="+undoSeq(t, out), nil); !strings.Contains(out, "Undone ·") {
		t.Errorf("the gate undo said %q", out)
	}
	if ws := s.file(); !strings.Contains(ws, `"keySkillsMax": 15`) {
		t.Errorf("the undo did not put the old value back: %s", ws)
	}
}

// A gate write is refused when the settings changed since the form was drawn.
func TestSettingsGateRefusedWhenFileChanged(t *testing.T) {
	s := startMachineSettings(t)
	form := s.get("/settings/gate?key=letterWordMin")
	rev := hiddenValue(t, form, "rev")
	if err := another(t, s.root).AddTrack("Data"); err != nil {
		t.Fatal(err)
	}
	other := s.file()
	out := s.post("/settings/gate", url.Values{"key": {"letterWordMin"}, "value": {"200"}, "rev": {rev}})
	if !strings.Contains(out, "changed since it was read") {
		t.Errorf("the write was not refused: %s", out)
	}
	if !strings.Contains(out, `value="200"`) {
		t.Error("the refused form did not keep the typed value")
	}
	if s.file() != other {
		t.Error("the refused write changed the file")
	}
}

func TestResumePageTargetInDocumentsSettings(t *testing.T) {
	s := startMachineSettings(t)
	says(t, s.get("/settings?group=Documents"), "Resume page target", "2 pages")
	says(t, s.post("/settings/gate", url.Values{"key": {"resumePageTarget"}, "value": {"3"}}), "Saved Resume page target: 3 pages")
	says(t, s.post("/settings/gate", url.Values{"key": {"resumePageTarget"}, "value": {"0"}}), "enter a page target from 1 to 10")
	says(t, s.get("/settings?group=Documents"), "3 pages")
}
