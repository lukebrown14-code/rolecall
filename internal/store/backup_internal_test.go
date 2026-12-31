package store

import (
	"crypto/sha256"
	"os"
	"path/filepath"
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
	if err != nil || !strings.Contains(note, archivedJournalName) {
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
