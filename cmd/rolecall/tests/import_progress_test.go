package main_test

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"
)

// AUD-012: `rolecall mcp` reports a slow one-time import on stderr (see
// import_progress_test.go in package main). A small Workspace imports within the quiet
// time, so stderr stays clean and stdout stays the protocol's.
func TestMCPQuickImportWritesNoProgress(t *testing.T) {
	binary := buildRolecall(t)
	workspace := legacyWorkspace(t)
	var stdout, stderr bytes.Buffer
	cmd := exec.Command(binary, "mcp", "--dir", workspace)
	cmd.Env = append(os.Environ(), "HOME="+t.TempDir(), "USERPROFILE="+t.TempDir())
	cmd.Stdin = strings.NewReader("")
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	started := time.Now()
	if err := cmd.Run(); err != nil {
		t.Fatalf("rolecall mcp: %v\n%s", err, stderr.String())
	}
	if _, err := os.Stat(workspace + "/rolecall.sqlite"); err != nil {
		t.Fatalf("the Workspace was not imported: %v", err)
	}
	if beyondImportProgress(stderr.String(), time.Since(started)) != "" || strings.Contains(stdout.String(), "Import") {
		t.Fatalf("a quick import reported progress:\nstderr %q\nstdout %q", stderr.String(), stdout.String())
	}
}

// importQuiet is the quiet time of package main.
const importQuiet = time.Second

// beyondImportProgress is stderr without the progress of an import, which a run that took
// longer than the quiet time may report: a busy disk can make even a small import slow.
func beyondImportProgress(stderr string, took time.Duration) string {
	if took < importQuiet {
		return stderr
	}
	var rest strings.Builder
	for line := range strings.Lines(stderr) {
		switch {
		case line == "Importing this Workspace into rolecall.sqlite. This happens once.\n",
			line == "Copying its files…\n", line == "Checking the import…\n",
			strings.HasPrefix(line, "Imported ") && strings.HasSuffix(line, " Applications\n"):
		default:
			rest.WriteString(line)
		}
	}
	return rest.String()
}
