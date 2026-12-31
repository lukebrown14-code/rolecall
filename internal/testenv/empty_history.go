package testenv

import (
	"os"
	"path/filepath"
	"testing"
)

// EmptyHistories are the Applications EmptyHistoryWorkspace adds, each folder with the
// status_log lines its meta.yml has: the three ways a Workspace from before the database
// could keep no Status history. Each was read as a Lead.
var EmptyHistories = map[string]string{
	"jobs/Platform/empty-list": "status_log: []\n",
	"jobs/Platform/no-entries": "status_log:\n",
	"jobs/Platform/no-key":     "",
}

// EmptyHistoryWorkspace is a copy of the Workspace v0.7.4 left, with the Applications of
// EmptyHistories added to it. fixtures is the path to the repository's fixtures folder.
func EmptyHistoryWorkspace(t testing.TB, fixtures string) string {
	t.Helper()
	root := besideNothing(t, filepath.Join(fixtures, "old-releases", "v0.7.4"))
	for folder, log := range EmptyHistories {
		name := filepath.Base(folder)
		files := map[string]string{
			"meta.yml": "schema: 1\ntitle: \"Engineer " + name + "\"\ncompany: \"Saltbush Works\"\ntrack: \"Platform\"\n" +
				"url: \"https://jobs.example.test/" + name + "\"\nfit: Good\nadded_by: \"agent\"\n" +
				"next_step: {at: 2027-01-05, what: \"Read the ad again\"}\n" +
				"contacts:\n  - {name: \"Sam Lee\", email: sam.lee@example.test}\n" + log,
			"jd.md":     "A fictional ad.\n",
			"notes.md":  "Kept by the Owner.\n",
			"resume.md": "# Alex Quinn\n",
		}
		dir := filepath.Join(root, filepath.FromSlash(folder))
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		for file, content := range files {
			if err := os.WriteFile(filepath.Join(dir, file), []byte(content), 0o600); err != nil {
				t.Fatal(err)
			}
		}
	}
	return root
}
