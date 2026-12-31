package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

func TestMCPWarnsAndStartsWhenUpdateLockIsUnavailable(t *testing.T) {
	for _, name := range []string{"read-only folder", "disk cannot lock"} {
		t.Run(name, func(t *testing.T) {
			root := testenv.ImportedFixture(t, "../../fixtures/workspace")
			ws, err := store.OpenWorkspace(root)
			if err != nil {
				t.Fatal(err)
			}
			if err := ws.Close(); err != nil {
				t.Fatal(err)
			}
			if name == "read-only folder" {
				testenv.RefuseNewFiles(t, root)
			} else {
				t.Cleanup(store.SimulateDiskWithoutLocks(filepath.Join(root, ".rolecall-update-use")))
			}
			in, err := os.Open(os.DevNull)
			if err != nil {
				t.Fatal(err)
			}
			saved := os.Stdin
			os.Stdin = in
			t.Cleanup(func() { os.Stdin = saved; _ = in.Close() })
			var stderr bytes.Buffer
			if err := mcpCommand([]string{"--dir", root}, &stderr); err != nil {
				t.Fatalf("MCP could not start: %v", err)
			}
			if !strings.Contains(stderr.String(), "Could not check whether Rolecall is updating") {
				t.Fatalf("expected a warning on stderr, got %q", stderr.String())
			}
		})
	}
}
