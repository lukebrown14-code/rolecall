package store

import (
	"crypto/sha256"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

func TestBackupDigestPortableOrder(t *testing.T) {
	t.Parallel()
	files := map[string][sha256.Size]byte{
		filepath.Join("profile", "a.txt"):                          {},
		filepath.Join("profile", "a") + string(filepath.Separator): {},
	}
	const want = "Rolecall backup v1 08c281532039eec04fd672280af100cf7db1c83d10958f80db546e889388dfdc\n"
	if got := backupDigest(files); got != want {
		t.Fatalf("backup digest = %q, want %q", got, want)
	}
}

func TestBackupsNameAnUnrecoveredNonemptyJournal(t *testing.T) {
	s, _ := sqliteFern(t)
	name := databaseName + "-journal"
	path := filepath.Join(s.root, name)
	// An interrupted transaction can leave an invalidated header and journal data.
	if err := os.WriteFile(path, make([]byte, 4616), privateFileMode); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "manual")
	note, err := s.BackupReport(dest)
	if err != nil || !strings.Contains(note.String(), archivedJournalName) {
		t.Fatalf("manual backup note = %q, error = %v", note, err)
	}
	update, err := s.BackupForUpdate(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{dest, update.path} {
		data, err := os.ReadFile(filepath.Join(folder, archivedJournalName))
		if err != nil || len(data) != 4616 {
			t.Fatalf("archived journal in %s = %d bytes, error = %v", folder, len(data), err)
		}
	}
}

// leftJournal writes what an interrupted transaction can leave: an invalidated header and data.
func leftJournal(t *testing.T, root string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(root, databaseName+"-journal"), make([]byte, 4616), privateFileMode); err != nil {
		t.Fatal(err)
	}
}

// Every kind of backup keeps the journal beside an Owner's file of the same name, and a restore
// refuses one that was changed.
func TestEveryBackupHoldsAndChecksALeftJournal(t *testing.T) {
	const owners, freed = "Unapplied-SQLite-Journal.bin", "unapplied-sqlite-journal-2.bin"
	for _, tc := range []struct {
		name, kept string
		save       func(*testing.T, string) string
	}{
		{"manual", freed, func(t *testing.T, root string) string {
			s, err := OpenWorkspace(root)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = s.Close() }()
			leftJournal(t, root)
			dest := filepath.Join(t.TempDir(), "manual")
			if err := s.Backup(dest); err != nil {
				t.Fatal(err)
			}
			return dest
		}},
		{"update", freed, func(t *testing.T, root string) string {
			s, err := OpenWorkspace(root)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = s.Close() }()
			leftJournal(t, root)
			saved, err := s.BackupForUpdate(t.Context())
			if err != nil {
				t.Fatal(err)
			}
			if !isUpdateBackup(saved.identity, saved.path, saved.path, false) {
				t.Error("Rolecall does not know its own update backup")
			}
			return saved.path
		}},
		{"first open", freed, func(t *testing.T, root string) string {
			execAll(t, root, append(slices.Clone(newColumns), oldSkipShape, "PRAGMA user_version=3")...)
			if err := Unopen(root, 3); err != nil {
				t.Fatal(err)
			}
			leftJournal(t, root)
			s, err := OpenWorkspace(root)
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = s.Close() }()
			return s.FirstOpenBackup().Backup
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := currentDatabase(t)
			if err := os.WriteFile(filepath.Join(root, owners), []byte("mine"), privateFileMode); err != nil {
				t.Fatal(err)
			}
			backup := tc.save(t, root)
			kept := filepath.Join(backup, tc.kept)
			if data, err := os.ReadFile(kept); err != nil || len(data) != 4616 {
				t.Fatalf("kept journal = %d bytes, %v", len(data), err)
			}
			restored := filepath.Join(t.TempDir(), "restored")
			if err := RestoreBackup(backup, restored); err != nil {
				t.Fatal(err)
			}
			if _, err := os.Lstat(filepath.Join(restored, databaseName+"-journal")); !errors.Is(err, os.ErrNotExist) {
				t.Errorf("the restored Workspace has a journal SQLite reads: %v", err)
			}
			if tc.kept == freed {
				if data, err := os.ReadFile(filepath.Join(restored, owners)); err != nil || string(data) != "mine" {
					t.Errorf("the Owner's file = %q, %v", data, err)
				}
			}
			if err := os.WriteFile(kept, make([]byte, 4617), privateFileMode); err != nil {
				t.Fatal(err)
			}
			if err := RestoreBackup(backup, filepath.Join(t.TempDir(), "changed")); err == nil {
				t.Error("restored a backup whose kept journal was changed")
			}
		})
	}
}

func TestASnapshotLeavesNoJournal(t *testing.T) {
	s, _ := sqliteFern(t)
	stage := t.TempDir()
	if sum, err := copyDatabase(s.db, stage, true); err != nil || sum == "" {
		t.Fatalf("copy = %q, %v", sum, err)
	}
	if entries, err := os.ReadDir(stage); err != nil || len(entries) != 1 {
		t.Errorf("the stage holds %v, %v, want only the database", entries, err)
	}
}

// The online copy takes a damaged page as it is, so the copy itself is checked.
func TestACopyOfADamagedDatabaseIsNotUsed(t *testing.T) {
	root := currentDatabase(t)
	execAll(t, root, "VACUUM", "CREATE TABLE damaged(name TEXT)", "INSERT INTO damaged VALUES('one')")
	path := filepath.Join(root, databaseName)
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// With no page free, the new table's one page is the file's last.
	for i := len(data) - (int(data[16])<<8 | int(data[17])); i < len(data); i++ {
		data[i] = 0xFF
	}
	if err := os.WriteFile(path, data, privateFileMode); err != nil {
		t.Fatal(err)
	}
	db, err := workspaceDB(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	if sum, err := copyDatabase(db, t.TempDir(), true); err != nil || sum != "" {
		t.Errorf("copy = %q, %v, want none", sum, err)
	}
}
