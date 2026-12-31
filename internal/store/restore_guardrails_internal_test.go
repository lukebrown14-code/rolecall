package store

import (
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// restoreWithGuardrails backs up a Workspace holding stored as its ai_guardrails
// preference (none when empty) and restores it, returning the restore's report and the
// preference the restored Workspace holds.
func restoreWithGuardrails(t *testing.T, stored string) (RestoreReport, string, bool) {
	t.Helper()
	s, _ := sqliteFern(t)
	if stored != "" {
		storeGuardrails(t, s, stored)
	}
	backup := filepath.Join(t.TempDir(), "backup")
	if err := s.Backup(backup); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "restored")
	report, err := RestoreBackupReport(backup, dest)
	if err != nil {
		t.Fatal(err)
	}
	restored, err := OpenWorkspace(dest)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = restored.Close() })
	w, err := restored.readWorkspace()
	if err != nil {
		t.Fatal(err)
	}
	raw, set := w.Values[guardrailsKey]
	return report, string(raw), set
}

// A Guardrail at Allow comes back at Ask, so an old choice cannot return quietly. Every
// other value stays as it was: Block and Ask, a mode never set, and one that does not read.
func TestRestoreSetsAllowToAsk(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		stored, want string
		loosened     []Guardrail
	}{
		"allow becomes ask":   {`{"profile":"allow","tracks":"block","settings":"ask"}`, `{"profile":"ask","tracks":"block","settings":"ask"}`, []Guardrail{GuardrailProfile}},
		"all six at allow":    {`{"profile":"allow","form_answers":"allow","applications":"allow","documents":"allow","tracks":"allow","settings":"allow"}`, `{"profile":"ask","form_answers":"ask","applications":"ask","documents":"ask","tracks":"ask","settings":"ask"}`, Guardrails},
		"block and ask":       {`{"profile":"block","tracks":"ask"}`, `{"profile":"block","tracks":"ask"}`, nil},
		"mode never set":      {`{"tracks":"allow"}`, `{"tracks":"ask"}`, []Guardrail{GuardrailTracks}},
		"unknown mode":        {`{"profile":"Allow","tracks":"open","settings":null}`, `{"profile":"Allow","tracks":"open","settings":null}`, nil},
		"unknown key":         {`{"later":"allow","profile":"allow"}`, `{"later":"allow","profile":"ask"}`, []Guardrail{GuardrailProfile}},
		"not an object":       {`["allow"]`, `["allow"]`, nil},
		"a bare allow":        {`"allow"`, `"allow"`, nil},
		"null":                {`null`, `null`, nil},
		"spelled another way": {`{"profile":"\u0061llow"}`, `{"profile":"ask"}`, []Guardrail{GuardrailProfile}},
	} {
		t.Run(name, func(t *testing.T) {
			report, got, set := restoreWithGuardrails(t, tc.stored)
			if !set || got != tc.want {
				t.Errorf("restored preference = %s (set %v), want %s", got, set, tc.want)
			}
			if !slices.Equal(report.GuardrailsSetToAsk, tc.loosened) {
				t.Errorf("GuardrailsSetToAsk = %v, want %v", report.GuardrailsSetToAsk, tc.loosened)
			}
		})
	}
}

// A backup from before Guardrails holds no preference, and restores without one: a mode
// never set is still Ask.
func TestRestoreOfABackupWithoutGuardrailsLeavesThemUnset(t *testing.T) {
	t.Parallel()
	report, got, set := restoreWithGuardrails(t, "")
	if set || len(report.GuardrailsSetToAsk) != 0 {
		t.Errorf("restored preference = %s (set %v), report %v; want neither", got, set, report)
	}
}

func treeBytes(t *testing.T, root string) map[string]string {
	t.Helper()
	tree := map[string]string{}
	err := filepath.WalkDir(root, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		data, err := os.ReadFile(path)
		tree[path[len(root):]] = string(data)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return tree
}

// The backup and the open Workspace are unchanged, and the restored folder holds no journal
// or WAL file from the change.
func TestRestoreChangesOnlyTheNewFolder(t *testing.T) {
	t.Parallel()
	s, _ := sqliteFern(t)
	storeGuardrails(t, s, `{"profile":"allow"}`)
	backup := filepath.Join(t.TempDir(), "backup")
	if err := s.Backup(backup); err != nil {
		t.Fatal(err)
	}
	backupBefore, openBefore := treeBytes(t, backup), treeBytes(t, s.Root())
	dest := filepath.Join(t.TempDir(), "restored")
	if _, err := RestoreBackupReport(backup, dest, s.Root()); err != nil {
		t.Fatal(err)
	}
	if !maps.Equal(treeBytes(t, backup), backupBefore) {
		t.Error("the backup changed")
	}
	if !maps.Equal(treeBytes(t, s.Root()), openBefore) {
		t.Error("the open Workspace changed")
	}
	for name := range treeBytes(t, dest) {
		for _, suffix := range []string{"-journal", "-wal", "-shm"} {
			if strings.HasSuffix(name, suffix) {
				t.Errorf("restored folder holds %s", name)
			}
		}
	}
	// The backup still restores, and still holds Allow.
	again := filepath.Join(t.TempDir(), "again")
	if report, err := RestoreBackupReport(backup, again); err != nil || !slices.Equal(report.GuardrailsSetToAsk, []Guardrail{GuardrailProfile}) {
		t.Errorf("second restore = %v, %v", report, err)
	}
}

// A failure after the seal is verified publishes nothing and leaves no staged folder.
func TestRestoreThatCannotChangeGuardrailsPublishesNothing(t *testing.T) {
	t.Parallel()
	s, _ := sqliteFern(t)
	storeGuardrails(t, s, `{"profile":"allow"}`)
	if _, err := s.db.Exec("CREATE TRIGGER refuse BEFORE UPDATE ON preferences BEGIN SELECT RAISE(ABORT,'refused'); END"); err != nil {
		t.Fatal(err)
	}
	parent := t.TempDir()
	backup := filepath.Join(parent, "backup")
	if err := s.Backup(backup); err != nil {
		t.Fatal(err)
	}
	report, err := RestoreBackupReport(backup, filepath.Join(parent, "restored"))
	if err == nil || len(report.GuardrailsSetToAsk) != 0 {
		t.Fatalf("restore = %v, %v; want an error and no change reported", report, err)
	}
	entries, err := os.ReadDir(parent)
	if err != nil || len(entries) != 1 || entries[0].Name() != "backup" {
		t.Errorf("folder holds %v, %v; want only the backup", entries, err)
	}
}
