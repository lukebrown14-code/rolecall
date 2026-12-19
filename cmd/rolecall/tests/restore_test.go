package main_test

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func exitCode(t *testing.T, err error) int {
	t.Helper()
	if err == nil {
		return 0
	}
	var exit *exec.ExitError
	if !errors.As(err, &exit) {
		t.Fatal(err)
	}
	return exit.ExitCode()
}

// backedUpWorkspace migrates the restart fixture, edits it in SQLite and backs it up
// into dir/backup.
func backedUpWorkspace(t *testing.T, dir string) {
	t.Helper()
	s, err := store.OpenWorkspace(legacyWorkspace(t))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if err := s.Patch(filepath.Join(s.Root(), "jobs", "SWE", "fern"), map[string]string{"title": "Restored title"}); err != nil {
		t.Fatal(err)
	}
	if err := s.Backup(filepath.Join(dir, "backup")); err != nil {
		t.Fatal(err)
	}
}

// `rolecall restore` takes relative paths, publishes a Workspace that opens with the
// backed-up records, and refuses wrong arguments or a destination that exists.
func TestCLIRestore(t *testing.T) {
	binary := buildRolecall(t)
	// Resolve links: on macOS the temp folder is under /var, a link to /private/var, and
	// restore reports the path the working directory really is.
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	backedUpWorkspace(t, dir)
	run := func(args ...string) (string, int) {
		t.Helper()
		cmd := exec.Command(binary, append([]string{"restore"}, args...)...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "HOME="+t.TempDir())
		out, err := cmd.CombinedOutput()
		return string(out), exitCode(t, err)
	}

	out, code := run("backup", "restored")
	restored := filepath.Join(dir, "restored")
	if code != 0 || !strings.Contains(out, "Restored Workspace to "+restored) {
		t.Fatalf("restore exit %d:\n%s", code, out)
	}
	s, err := store.OpenWorkspace(restored)
	if err != nil {
		t.Fatal(err)
	}
	apps, err := s.Scan()
	_ = s.Close()
	if err != nil || len(apps) != 1 || apps[0].Title != "Restored title" {
		t.Fatalf("restored records: %+v %v", apps, err)
	}

	for _, args := range [][]string{{}, {"backup"}, {"backup", "a", "b"}} {
		if out, code := run(args...); code != 1 || !strings.Contains(out, "usage: rolecall restore BACKUP NEW-DIR") {
			t.Errorf("restore %q exit %d:\n%s", args, code, out)
		}
	}
	if out, code := run("backup", "restored"); code != 1 || !strings.Contains(out, "destination already exists") {
		t.Errorf("restore over an existing folder exit %d:\n%s", code, out)
	}
	if out, code := run("restored", "again"); code != 1 || !strings.Contains(out, "expected a Rolecall backup folder") {
		t.Errorf("restore from a Workspace exit %d:\n%s", code, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "again")); !os.IsNotExist(err) {
		t.Errorf("failed restore left a folder: %v", err)
	}
}

// Stray arguments and misplaced flags are usage errors (exit 2), not launches.
func TestCLIUsageErrors(t *testing.T) {
	binary := buildRolecall(t)
	for _, args := range [][]string{{"stray"}, {"--no-open"}, {"doctor", "--bogus"}} {
		cmd := exec.Command(binary, args...)
		cmd.Env = append(os.Environ(), "HOME="+t.TempDir())
		out, err := cmd.CombinedOutput()
		if code := exitCode(t, err); code != 2 {
			t.Errorf("rolecall %q exit %d, want 2:\n%s", args, code, out)
		}
	}
}
