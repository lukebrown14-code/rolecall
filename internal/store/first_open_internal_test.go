package store

import (
	"crypto/sha256"
	"errors"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

// Rolecall dies partway through the backup before V1 first opens a Workspace (ADR-0025). The
// Workspace is as it was, no part-made copy passes for a backup, and the next open still saves
// a whole one. The rest of the first open is tested from outside, through
// testenv.FirstOpen; only this needs to stop the program at a chosen moment.
func TestACrashDuringTheFirstOpenBackupLeavesTheWorkspaceAsItWas(t *testing.T) {
	t.Skip("#521 saves the backup before V1 first opens a Workspace")
	const (
		crashIn   = "ROLECALL_TEST_CRASH_IN"
		crashCode = 86
	)
	// This test runs itself as the program that dies: no deferred cleanup runs there.
	if root := os.Getenv(crashIn); root != "" {
		backupCopying = func() { os.Exit(crashCode) }
		_, err := OpenWorkspace(root)
		t.Fatalf("OpenWorkspace returned without starting a backup; err = %v", err)
	}

	root := filepath.Join(t.TempDir(), "workspace")
	if err := os.CopyFS(root, os.DirFS("../../fixtures/v0.11-workspace")); err != nil {
		t.Fatal(err)
	}
	// ownerFiles leaves the database out.
	state := func() map[string][sha256.Size]byte {
		files := ownerFiles(t, root)
		data, err := os.ReadFile(filepath.Join(root, databaseName))
		if err != nil {
			t.Fatal(err)
		}
		files[databaseName] = sha256.Sum256(data)
		return files
	}
	before := state()

	program := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
	program.Env = append(os.Environ(), crashIn+"="+root)
	out, err := program.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != crashCode {
		t.Fatalf("did not reach the crash during the backup: %v\n%s", err, out)
	}
	if !maps.Equal(before, state()) {
		t.Error("the crash changed the Workspace")
	}
	if backups := backupsOf(t, root); len(backups) != 0 {
		t.Errorf("a part-made copy is named as a backup: %v", backups)
	}

	s, err := OpenWorkspace(root)
	if err != nil {
		t.Fatalf("Workspace did not open after the crash: %v", err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	backups := backupsOf(t, root)
	if len(backups) != 1 {
		t.Fatalf("backups after reopening = %v, want 1", backups)
	}
	if err = RestoreBackup(backups[0], filepath.Join(t.TempDir(), "restored")); err != nil {
		t.Errorf("backup does not restore: %v", err)
	}
}
