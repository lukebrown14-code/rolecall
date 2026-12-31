package store_test

import (
	"strings"
	"testing"
)

func TestDocumentSettingsPreserveContactOmit(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, `{"contactOmit":{"Analyst":["GitHub"]}}`)
	if err := s.SetGate("letterWordCap", "300"); err != nil {
		t.Fatal(err)
	}
	got, err := s.ContactOmit("Analyst")
	if err != nil || len(got) != 1 || got[0] != "GitHub" {
		t.Fatalf("contactOmit = %v, %v", got, err)
	}
}

func TestSetGateWritesOnlyThatKeyAndKeepsTheRest(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, `{"sources":[{"name":"a","type":"manual"}],"letterWordCap":350}`)
	if err := s.SetGate("letterWordCap", "300"); err != nil {
		t.Fatal(err)
	}
	ws, _ := s.Settings()
	if ws.LetterWordCap != 300 || ws.Sources != 1 {
		t.Fatalf("cap = %d, sources = %d; want 300 and the one Source kept", ws.LetterWordCap, ws.Sources)
	}
}

func TestSetGateRefusesBadValuesWithTheReasonAndWritesNothing(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, `{"letterWordCap":350}`)
	for _, c := range []struct{ key, val, reason string }{
		{"letterWordCap", "abc", "number"},
		{"letterWordCap", "-5", "number"},
		{"letterWordCap", "0", "above 0"},
		{"letterWordCap", "100", "above the minimum"},
		{"letterWordMin", "350", "below the maximum"},
		{"keySkillsMin", "13", "at most the maximum"},
		{"keySkillsMax", "7", "at least the minimum"},
		{"bogus", "1", "unknown"},
	} {
		err := s.SetGate(c.key, c.val)
		if err == nil || !strings.Contains(err.Error(), c.reason) {
			t.Fatalf("%s=%s: err = %v, want %q", c.key, c.val, err, c.reason)
		}
	}
	if ws, _ := s.Settings(); ws.LetterWordCap != 350 {
		t.Fatalf("cap = %d after refused writes, want 350", ws.LetterWordCap)
	}
}

// A minimum and its maximum move together, past each other's old value, or not at all.
func TestSetGatesWritesAPairTogether(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, `{"letterWordMin":150,"letterWordCap":350}`)
	if err := s.SetGates(map[string]string{"letterWordMin": "400", "letterWordCap": "600"}); err != nil {
		t.Fatalf("a valid pair above the old maximum was refused: %v", err)
	}
	if ws, _ := s.Settings(); ws.LetterWordMin != 400 || ws.LetterWordCap != 600 {
		t.Fatalf("pair = %d to %d, want 400 to 600", ws.LetterWordMin, ws.LetterWordCap)
	}
	if err := s.SetGates(map[string]string{"letterWordMin": "700", "letterWordCap": "650"}); err == nil {
		t.Fatal("a minimum above its maximum was accepted")
	}
	if ws, _ := s.Settings(); ws.LetterWordMin != 400 || ws.LetterWordCap != 600 {
		t.Fatalf("a refused pair wrote %d to %d", ws.LetterWordMin, ws.LetterWordCap)
	}
}

// Both halves of a pair keep the value they replaced, so either can be put back.
func TestSetGatesRecordsBothReplacedValues(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, `{"letterWordMin":150,"letterWordCap":350}`)
	if err := s.SetGates(map[string]string{"letterWordMin": "400", "letterWordCap": "600"}); err != nil {
		t.Fatal(err)
	}
	history, err := s.SettingHistory()
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, v := range history {
		got[v.Key] += string(v.Value) + " "
	}
	if got["letterWordMin"] != "150 400 " || got["letterWordCap"] != "350 600 " {
		t.Fatalf("history = %v, want each old value then its new one", got)
	}
}
