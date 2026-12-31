package main

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// `rolecall restore` says that files were renamed and where each one is listed.
func TestRestoreCommandSaysWhatItRenamed(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("a Windows folder cannot hold the name to be renamed")
	}
	root := testenv.ImportedFixture(t, "../../fixtures/restart-workspace")
	if err := os.MkdirAll(filepath.Join(root, "profile"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "profile", "CON"), []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	backup := filepath.Join(t.TempDir(), "backup")
	if err := s.Backup(backup); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.SimulateWindowsNames())

	read, write, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	was := os.Stdout
	os.Stdout = write
	t.Cleanup(func() { os.Stdout = was })
	dest := filepath.Join(t.TempDir(), "restored")
	err = restoreCommand([]string{backup, dest})
	os.Stdout = was
	if err != nil {
		t.Fatal(err)
	}
	if err := write.Close(); err != nil {
		t.Fatal(err)
	}
	said, err := io.ReadAll(read)
	if err != nil {
		t.Fatal(err)
	}
	list := dest + "-renamed-files.txt"
	if !strings.Contains(string(said), "given another name") || !strings.Contains(string(said), list) {
		t.Errorf("it said %q", said)
	}
	got, err := os.ReadFile(list)
	if err != nil || !strings.Contains(string(got), `"profile/CON" as "profile/CON_"`) {
		t.Errorf("the list: %q, %v", got, err)
	}
}
