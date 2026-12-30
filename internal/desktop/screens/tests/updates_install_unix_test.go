//go:build linux || darwin

package screens_test

import (
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// A disk that fills partway through the backup stops the update. A limit on file size stands in
// for the full disk: the system refuses the write that would copy the large CV, after smaller
// files were copied. The three update backups there already must stay, since none replaced them.
// Run in a fresh test process without the parent's Go test cache log, which can itself
// exceed the file-size limit even though the scenario passes.
func TestAnUpdateStopsWhenTheDiskFillsDuringTheBackup(t *testing.T) {
	const (
		child    = "ROLECALL_TEST_UPDATE_DISK_LIMIT_CHILD"
		complete = "Completed the update backup full-disk scenario"
	)
	if os.Getenv(child) == "1" {
		checkUpdateBackupWithFullDisk(t)
		if !t.Failed() {
			fmt.Println(complete)
		}
		return
	}

	binary, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), binary, "-test.run=^"+t.Name()+"$")
	cmd.Env = append(os.Environ(), child+"=1")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("full-disk test process: %v\n%s", err, out)
	}
	if !slices.Contains(strings.Split(string(out), "\n"), complete) {
		t.Fatalf("child did not complete the full-disk scenario:\n%s", out)
	}
}

func checkUpdateBackupWithFullDisk(t *testing.T) {
	t.Helper()
	const (
		largest = 4 << 20
		largeCV = 12 << 20
	)
	u := newUpdating(t)
	for range 3 {
		app := u.open()
		app.checkFinds()
		app.updates()
	}
	if err := os.WriteFile(filepath.Join(u.root, "cv", "large.pdf"), make([]byte, largeCV), 0o600); err != nil {
		t.Fatal(err)
	}
	app := u.open()
	app.checkFinds()
	existing, fetches := testenv.BackupsBeside(t, u.root), u.fetches()

	lift := limitFileSize(t, largest)
	for range 2 {
		app.refuses(u.saysBackupFailed)
	}
	if now := testenv.BackupsBeside(t, u.root); !slices.Equal(now, existing) {
		t.Errorf("backups = %v, want %v: an incomplete one was left, or a whole one removed", now, existing)
	}
	if u.fetches() != fetches {
		t.Error("the update was downloaded without a backup")
	}
	lift()
	app.updates()
}

// limitFileSize stops this process writing any file past size, until lift is called or the
// test ends.
func limitFileSize(t *testing.T, size uint64) (lift func()) {
	t.Helper()
	var was syscall.Rlimit
	if err := syscall.Getrlimit(syscall.RLIMIT_FSIZE, &was); err != nil {
		t.Fatal(err)
	}
	signal.Ignore(syscall.SIGXFSZ) // so that the write fails, and the process does not end
	if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &syscall.Rlimit{Cur: size, Max: was.Max}); err != nil {
		t.Fatal(err)
	}
	lift = func() {
		if err := syscall.Setrlimit(syscall.RLIMIT_FSIZE, &was); err != nil {
			t.Error(err)
		}
		signal.Reset(syscall.SIGXFSZ)
	}
	t.Cleanup(lift)
	return lift
}
