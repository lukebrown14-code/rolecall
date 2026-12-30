package store_test

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// writeWorkspaceJSON writes workspace.json of a Workspace that is not imported yet: once it
// is, the settings live in the database and the file is not read again.
func writeWorkspaceJSON(t *testing.T, root, text string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(root, "rolecall.sqlite")); err == nil {
		t.Fatal("workspace.json is written before the Workspace is imported")
	}
	if err := os.WriteFile(filepath.Join(root, "workspace.json"), []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestSettingsReadsFixtureWorkspace(t *testing.T) {
	t.Parallel()
	s := fixtureProfileStore(t)
	got, err := s.Settings()
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got.Tracks, []string{"SWE", "Platform"}) ||
		!reflect.DeepEqual(got.Places, []string{"Australia"}) || got.Remote != "in-places" {
		t.Fatalf("settings = %+v", got)
	}
	if got.Path != filepath.Join(s.Root(), "rolecall.sqlite") || got.Err != nil {
		t.Fatalf("path/err = %q, %v", got.Path, got.Err)
	}
}

func TestSettingsGatesDefaultAndCountRows(t *testing.T) {
	t.Parallel()
	s := fixtureProfileStore(t)
	got, _ := s.Settings()
	if got.LetterWordCap != 350 || got.LetterWordMin != 150 || got.KeySkillsMin != 8 || got.KeySkillsMax != 12 {
		t.Fatalf("defaults = %+v", got)
	}
	s = settingsStore(t, `{"letterWordCap":300,"keySkillsMax":10,"sources":[{"name":"a","type":"manual"},{"name":"b","type":"manual"}],"blockers":["x","y","z"]}`)
	got, _ = s.Settings()
	if got.LetterWordCap != 300 || got.KeySkillsMax != 10 || got.Sources != 2 || got.Blockers != 3 {
		t.Fatalf("settings = %+v", got)
	}
}
