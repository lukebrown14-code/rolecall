package store_test

import (
	"errors"
	"os"
	"os/exec"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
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
		store.DuringBackup(func() { os.Exit(crashCode) })
		_, err := store.OpenWorkspace(root)
		t.Fatalf("OpenWorkspace returned without starting a backup; err = %v", err)
	}

	root := testenv.BeforeV1Workspace(t, "../../fixtures")
	before := testenv.RecordBefore(t, root)
	program := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
	program.Env = append(os.Environ(), crashIn+"="+root)
	out, err := program.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != crashCode {
		t.Fatalf("did not reach the crash during the backup: %v\n%s", err, out)
	}
	testenv.RequireUnchanged(t, root, before.State)
	if backups := testenv.BackupsBeside(t, root); len(backups) != 0 {
		t.Errorf("a part-made copy is named as a backup: %v", backups)
	}

	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatalf("Workspace did not open after the crash: %v", err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	testenv.RequireOneFullBackup(t, root, before)
}
