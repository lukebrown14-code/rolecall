package upgrade_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/testenv"
	"github.com/lukebrown14-code/rolecall/internal/testenv/upgrade"
)

// Old details the comparison must take, beyond testenv.OldDetailsWorkspace's own (#636).
func TestComparisonTakesMoreOldDetails(t *testing.T) {
	t.Parallel()
	put := func(t *testing.T, root, name, content string) {
		t.Helper()
		file := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(file), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	record := func(extra string) string {
		return "schema: 1\ntitle: \"Engineer\"\ncompany: \"Saltbush Works\"\ntrack: \"Platform\"\n" + extra +
			"status_log:\n  - {status: Lead, at: 2026-12-30}\n"
	}
	for name, change := range map[string]struct {
		cases []string
		make  func(t *testing.T, root string)
	}{
		"a followed_up with a comment after it": {nil, func(t *testing.T, root string) {
			put(t, root, "jobs/Platform/a/meta.yml", record("followed_up: 2026-12-01 # rang\n"))
			put(t, root, "jobs/Platform/b/meta.yml", record("followed_up: \"2026-12-01\"   # rang\n"))
			put(t, root, "jobs/Platform/c/meta.yml", record("followed_up: 2026-12-01\t# rang\n"))
		}},
		"more folders and files than a notice names": {nil, func(t *testing.T, root string) {
			for i := range 23 {
				put(t, root, fmt.Sprintf("jobs/Platform/note-%02d/notes.md", i), "n\n")
				put(t, root, fmt.Sprintf("jobs/Platform/old-%02d/meta.yml", i), record("salary: 1\n"))
			}
		}},
		"hidden and reserved folders": {nil, func(t *testing.T, root string) {
			put(t, root, "jobs/_archive/retired/notes.md", "n\n")
			put(t, root, "jobs/Platform/.ignored/notes.md", "n\n")
		}},
		"a Track added where workspace.json set nothing": {[]string{testenv.UnlistedOnly}, func(t *testing.T, root string) {
			put(t, root, "workspace.json", "{}\n")
		}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := testenv.OldDetailsWorkspace(t, fixtures, change.cases...)
			change.make(t, root)
			// Each folder the test adds with a record has the ad a record has.
			found, err := filepath.Glob(filepath.Join(root, "jobs", "Platform", "*", "meta.yml"))
			if err != nil {
				t.Fatal(err)
			}
			for _, meta := range found {
				ad := filepath.Join(filepath.Dir(meta), "jd.md")
				if _, err := os.Stat(ad); errors.Is(err, os.ErrNotExist) {
					if err := os.WriteFile(ad, []byte("A fictional ad.\n"), 0o600); err != nil {
						t.Fatal(err)
					}
				}
			}
			fixTimes(t, root)
			original := upgrade.Read(t, root)
			done, err := opened(t, root)
			if err != nil {
				t.Fatal(err)
			}
			nothing(t, "after the upgrade", upgrade.Differences(original, root, done))
		})
	}
}
