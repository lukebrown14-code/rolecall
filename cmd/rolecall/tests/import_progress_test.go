package main_test

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// AUD-012: `rolecall mcp` reports a slow one-time import on stderr (see
// import_progress_test.go in package main). A small Workspace imports within the quiet
// time, so stderr stays clean and stdout stays the protocol's.
func TestMCPQuickImportWritesNoProgress(t *testing.T) {
	testenv.SkipOnWindows(t, "a slow Windows runner outlasts the quiet time, so the import reports its progress")
	binary := buildRolecall(t)
	workspace := legacyWorkspace(t)
	var stdout, stderr bytes.Buffer
	cmd := exec.Command(binary, "mcp", "--dir", workspace)
	cmd.Env = append(os.Environ(), "HOME="+t.TempDir(), "USERPROFILE="+t.TempDir())
	cmd.Stdin = strings.NewReader("")
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("rolecall mcp: %v\n%s", err, stderr.String())
	}
	if _, err := os.Stat(workspace + "/rolecall.sqlite"); err != nil {
		t.Fatalf("the Workspace was not imported: %v", err)
	}
	if stderr.Len() != 0 || strings.Contains(stdout.String(), "Import") {
		t.Fatalf("a quick import reported progress:\nstderr %q\nstdout %q", stderr.String(), stdout.String())
	}
}
