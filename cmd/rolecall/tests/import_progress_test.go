package main_test

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"testing"
)

// AUD-012: `rolecall mcp` on a legacy Workspace reports the one-time import on stderr,
// keeping stdout for the protocol, and says nothing once the Workspace is imported.
func TestMCPReportsTheOneTimeImportOnStderr(t *testing.T) {
	binary := buildRolecall(t)
	workspace := legacyWorkspace(t)
	start := func() (string, string) {
		t.Helper()
		var stdout, stderr bytes.Buffer
		cmd := exec.Command(binary, "mcp", "--dir", workspace)
		cmd.Env = append(os.Environ(), "HOME="+t.TempDir())
		cmd.Stdin = strings.NewReader("")
		cmd.Stdout, cmd.Stderr = &stdout, &stderr
		if err := cmd.Run(); err != nil {
			t.Fatalf("rolecall mcp: %v\n%s", err, stderr.String())
		}
		return stdout.String(), stderr.String()
	}
	stdout, stderr := start()
	for _, want := range []string{"Importing this Workspace into rolecall.sqlite", "Imported 1 of 1 Applications", "Checking the import"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("stderr does not say %q:\n%s", want, stderr)
		}
	}
	if strings.Contains(stdout, "Import") {
		t.Errorf("progress reached stdout, which belongs to the protocol:\n%s", stdout)
	}
	if _, stderr = start(); strings.Contains(stderr, "Import") {
		t.Errorf("an imported Workspace reported an import:\n%s", stderr)
	}
}
