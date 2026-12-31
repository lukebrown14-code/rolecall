package store

import (
	"archive/zip"
	"bytes"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// storeGuardrails leaves value as the stored preference, as damage or another build would.
func storeGuardrails(t *testing.T, s *Store, value string) {
	t.Helper()
	if _, err := s.db.Exec("INSERT INTO preferences VALUES(?,?) ON CONFLICT(name) DO UPDATE SET value=excluded.value", guardrailsKey, value); err != nil {
		t.Fatal(err)
	}
}

func modesOf(t *testing.T, s *Store) map[Guardrail]GuardrailMode {
	t.Helper()
	modes, err := s.GuardrailModes()
	if err != nil || len(modes) != len(Guardrails) {
		t.Fatalf("GuardrailModes = %v, %v", modes, err)
	}
	return modes
}

func TestAnUnreadableGuardrailIsBlock(t *testing.T) {
	t.Parallel()
	s, _ := sqliteFern(t)
	if got := modesOf(t, s)[GuardrailProfile]; got != guardrailUnset {
		t.Errorf("a mode never set = %q, want %q", got, guardrailUnset)
	}
	for _, value := range []string{`null`, `[]`, `"allow"`, `7`, `true`} {
		storeGuardrails(t, s, value)
		for g, mode := range modesOf(t, s) {
			if mode != GuardrailBlock {
				t.Errorf("stored %s: %s = %q, want block", value, g, mode)
			}
		}
	}
	for _, value := range []string{`null`, `""`, `"Allow"`, `"allow "`, `"open"`, `1`, `["allow"]`, `{}`} {
		storeGuardrails(t, s, `{"profile":`+value+`,"tracks":"allow"}`)
		if modes := modesOf(t, s); modes[GuardrailProfile] != GuardrailBlock || modes[GuardrailTracks] != GuardrailAllow {
			t.Errorf("stored profile %s = %v, want only Profile at block", value, modes)
		}
	}
	storeGuardrails(t, s, `{"profile":"ask"}`)
	if got := modesOf(t, s)[GuardrailProfile]; got != GuardrailAsk {
		t.Errorf("stored ask = %q", got)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	modes, err := s.GuardrailModes()
	if err == nil || modes[GuardrailProfile] != GuardrailBlock || len(modes) != len(Guardrails) {
		t.Errorf("a database that cannot be read = %v, %v; want an error and every one at block", modes, err)
	}
}

// Changing one Guardrail of a damaged value must not open the others.
func TestSettingOneGuardrailKeepsTheOthersInForce(t *testing.T) {
	t.Parallel()
	s, _ := sqliteFern(t)
	storeGuardrails(t, s, `[]`)
	if err := s.SetGuardrailModes(map[Guardrail]GuardrailMode{GuardrailTracks: GuardrailAllow}); err != nil {
		t.Fatal(err)
	}
	for g, mode := range modesOf(t, s) {
		if want := map[bool]GuardrailMode{true: GuardrailAllow, false: GuardrailBlock}[g == GuardrailTracks]; mode != want {
			t.Errorf("%s = %q, want %q", g, mode, want)
		}
	}

	// One never set stays unset, so it follows the default of the build that reads it.
	storeGuardrails(t, s, `{"later":"block"}`)
	if err := s.SetGuardrailModes(map[Guardrail]GuardrailMode{GuardrailProfile: GuardrailBlock}); err != nil {
		t.Fatal(err)
	}
	w, err := s.readWorkspace()
	if got := string(w.Values[guardrailsKey]); err != nil || got != `{"later":"block","profile":"block"}` {
		t.Errorf("stored = %s, %v", got, err)
	}
}

func TestSetGuardrailModes(t *testing.T) {
	t.Parallel()
	s, _ := sqliteFern(t)
	block := map[Guardrail]GuardrailMode{GuardrailProfile: GuardrailBlock, GuardrailTracks: GuardrailBlock}
	for name, client := range map[string]*Store{"AsHarness": s.AsHarness(), "KeepingPrevious": s.KeepingPrevious(nil)} {
		if err := client.SetGuardrailModes(block); !errors.Is(err, ErrGuardrailNotOwner) {
			t.Errorf("%s SetGuardrailModes = %v, want ErrGuardrailNotOwner", name, err)
		}
	}
	for _, bad := range []map[Guardrail]GuardrailMode{{"other": GuardrailBlock}, {GuardrailProfile: "open"}} {
		if err := s.SetGuardrailModes(bad); err == nil {
			t.Errorf("SetGuardrailModes(%v) was taken", bad)
		}
	}
	if _, err := os.Stat(filepath.Join(s.root, ActivityFile)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("a refused change was recorded: %v", err)
	}
	for range 2 { // the second changes nothing, so it is not recorded
		if err := s.SetGuardrailModes(block); err != nil {
			t.Fatal(err)
		}
	}
	log, err := os.ReadFile(filepath.Join(s.root, ActivityFile))
	if err != nil || strings.Count(string(log), "\n") != 2 || !strings.Contains(string(log), `"event":"guardrail","source":"settings","guardrail":"Tracks","mode":"block"`) {
		t.Errorf("activity log = %s, %v; want one record for each of the two", log, err)
	}

	// No settings read, history or export holds the modes.
	values, _, err := s.SettingValues()
	if _, shown := values[guardrailsKey]; err != nil || shown {
		t.Errorf("SettingValues shows the modes: %v", err)
	}
	history, err := s.SettingHistory()
	if err != nil || slices.ContainsFunc(history, func(v SettingVersion) bool { return v.Key == guardrailsKey }) {
		t.Errorf("history = %+v, %v", history, err)
	}
	for name, text := range exportedFiles(t, s) {
		if strings.Contains(name+text, "guardrail") {
			t.Errorf("the portable export's %s holds the modes", name)
		}
	}

	// A change made since the settings were read is not written over.
	_, revision, err := s.SettingsRevision()
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetGuardrailModes(map[Guardrail]GuardrailMode{GuardrailSettings: GuardrailBlock}); err != nil {
		t.Fatal(err)
	}
	if err := s.Expect(revision).SetGuardrailModes(map[Guardrail]GuardrailMode{GuardrailProfile: GuardrailAllow}); !errors.Is(err, ErrWorkspaceChanged) {
		t.Errorf("a stale change = %v, want ErrWorkspaceChanged", err)
	}
}

func TestStricter(t *testing.T) {
	t.Parallel()
	for _, tc := range [][3]GuardrailMode{
		{GuardrailBlock, GuardrailAllow, GuardrailBlock}, {GuardrailAllow, GuardrailAsk, GuardrailAsk},
		{GuardrailAsk, GuardrailBlock, GuardrailBlock}, {GuardrailAllow, GuardrailAllow, GuardrailAllow}, {GuardrailAllow, "open", GuardrailBlock},
	} {
		if got := tc[0].Stricter(tc[1]); got != tc[2] {
			t.Errorf("%s with %s = %s, want %s", tc[0], tc[1], got, tc[2])
		}
	}
}

// exportedFiles is the portable export of s, by name.
func exportedFiles(t *testing.T, s *Store) map[string]string {
	t.Helper()
	var out bytes.Buffer
	if err := s.WritePortableExport(t.Context(), &out); err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		text, err := io.ReadAll(r)
		_ = r.Close()
		if err != nil {
			t.Fatal(err)
		}
		files[f.Name] = string(text)
	}
	return files
}
