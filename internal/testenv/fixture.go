package testenv

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// legacyOnly are the fixtures/workspace records a SQLite import refuses: each tests how a
// legacy Workspace reads a broken or incomplete meta.yml, which the import does not accept.
var legacyOnly = []string{
	"jobs/SWE/empty", "jobs/SWE/empty-log", "jobs/SWE/malformed",
	"jobs/SWE/not-an-application", "jobs/_archive/old",
}

// legacyKeys are fixture keys an older Rolecall wrote that the SQLite record has no column
// for. store.Open still reads past them in meta.yml; the import refuses them.
var legacyKeys = []string{"legacy_key:", "salary:"}

// PrepareSQLiteFixture copies the Workspace at src (fixtures/workspace) into root,
// minus the records and keys only a legacy Workspace can hold, so that store.OpenWorkspace
// imports it. A record whose track the Workspace does not name (Unknown) takes its Track
// folder's name, since the import needs a known Track.
func PrepareSQLiteFixture(root, src string) error {
	if err := os.CopyFS(root, os.DirFS(src)); err != nil {
		return err
	}
	for _, folder := range legacyOnly {
		if err := os.RemoveAll(filepath.Join(root, folder)); err != nil {
			return err
		}
	}
	return filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.Name() != "meta.yml" {
			return err
		}
		b, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		var kept []string
		for _, line := range strings.SplitAfter(string(b), "\n") {
			switch {
			case hasAnyPrefix(line, legacyKeys):
			case line == "track: Unknown\n":
				kept = append(kept, "track: "+filepath.Base(filepath.Dir(filepath.Dir(path)))+"\n")
			default:
				kept = append(kept, line)
			}
		}
		return os.WriteFile(path, []byte(strings.Join(kept, "")), 0o600)
	})
}

// SQLiteFixture copies the Workspace at src (fixtures/workspace) to a temporary folder,
// minus the records and keys only a legacy Workspace can hold, so that store.OpenWorkspace
// imports it. It returns the copy's root.
func SQLiteFixture(t testing.TB, src string) string {
	t.Helper()
	root := t.TempDir()
	if err := PrepareSQLiteFixture(root, src); err != nil {
		t.Fatal(err)
	}
	return root
}

func hasAnyPrefix(s string, prefixes []string) bool {
	for _, p := range prefixes {
		if strings.HasPrefix(s, p) {
			return true
		}
	}
	return false
}
