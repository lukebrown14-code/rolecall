package store

import (
	"crypto/sha256"
	"path/filepath"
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
