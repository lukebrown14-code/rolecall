package store_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// A second account can read nothing of an old Workspace in a shared folder while its database is
// upgraded, after an upgrade that was killed, or after the next one.
func TestWindowsAnotherAccountCanReadNothingOfAnUpgrade(t *testing.T) {
	const (
		killIn   = "ROLECALL_TEST_KILL_UPGRADE_IN"
		killCode = 87
	)
	// This test runs itself as the program that is killed: SQLite clears nothing up there.
	if root := os.Getenv(killIn); root != "" {
		store.AfterMigration(func() error { os.Exit(killCode); return nil })
		_, err := store.OpenWorkspace(root)
		t.Fatalf("OpenWorkspace returned without an upgrade; err = %v", err)
	}
	asOther := testenv.AnotherAccount(t)
	base := t.TempDir()
	testenv.SetAccess(t, base, "D:P(A;OICI;FA;;;"+testenv.Me(t)+")(A;OICI;FA;;;SY)(A;OICI;FR;;;BU)(A;OICI;FR;;;WD)")
	root := filepath.Join(base, "workspace")
	if err := os.CopyFS(root, os.DirFS("../../fixtures/old-releases/v0.10.1")); err != nil {
		t.Fatal(err)
	}
	database := filepath.Join(root, "rolecall.sqlite")
	journal := database + "-journal"
	if err := errors.Join(asOther(root), asOther(database)); err != nil {
		t.Fatalf("the test proves nothing: the second account cannot read it to begin with: %v", err)
	}
	refused := func(when string, paths ...string) {
		t.Helper()
		for _, path := range paths {
			if _, err := os.Stat(path); err != nil {
				t.Errorf("%s: %v", when, err)
			}
			if err := asOther(path); !errors.Is(err, os.ErrPermission) {
				t.Errorf("%s: the second account opens %s: %v", when, filepath.Base(path), err)
			}
		}
	}

	program := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
	program.Env = append(os.Environ(), killIn+"="+root)
	out, err := program.CombinedOutput()
	var exit *exec.ExitError
	if !errors.As(err, &exit) || exit.ExitCode() != killCode {
		t.Fatalf("it was not killed during the upgrade: %v\n%s", err, out)
	}
	refused("killed", root, database, journal)
	backups := testenv.BackupsBeside(t, root)
	if len(backups) != 1 {
		t.Fatalf("backups = %q", backups)
	}
	refused("killed", backups[0])

	during := 0
	t.Cleanup(store.AfterMigration(func() error {
		during++
		refused("during", root, database, journal)
		return nil
	}))
	if _, err := openOnce(root); err != nil {
		t.Fatal(err)
	}
	if during == 0 {
		t.Error("the second open upgraded nothing")
	}
	refused("after", root, database)
}
