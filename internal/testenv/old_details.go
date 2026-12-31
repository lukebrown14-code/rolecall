package testenv

import (
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The four things v0.7.4 opened and an import used to refuse (#636), each of which
// OldDetailsWorkspace can give a Workspace.
const (
	UnknownKeys  = "keys Rolecall does not use"
	OddFollowUp  = "a followed_up that is not a date"
	UnlistedOnly = "a Track that is not listed"
	NoRecord     = "a folder with no record"
)

// OldDetailCases are all of them.
var OldDetailCases = []string{UnknownKeys, OddFollowUp, UnlistedOnly, NoRecord}

const (
	UnknownKeysFolder = "jobs/Platform/brinehollow-water-plant-reliability-analyst-2026-12-30"
	OddFollowUpFolder = "jobs/Platform/marrowdyke-foods-lubrication-engineer-2026-12-30"
	UnlistedTrack     = "Data"
	// UnlistedFolder holds an Application of UnlistedTrack.
	UnlistedFolder = "jobs/Platform/saltbush-works-data-engineer"
	NoRecordFolder = "jobs/Platform/wombat-logistics-developer"
)

// NoRecordFiles are the files of NoRecordFolder.
var NoRecordFiles = map[string]string{
	"notes.md":        "Rang them on Friday.\n",
	"research/ad.txt": "A fictional ad.\n",
}

// The lines added to UnknownKeysFolder's meta.yml, before its status_log and after it.
const (
	keysBefore = "# A comment of the Owner's\n" +
		"applied: 2026-10-01\n" +
		"salary:   \"about  150k   plus super\"\n" +
		"outcome: <b>waiting</b> & **hoping**\n" +
		"tags:\n  - remote\n  - \"nice team\"\n" +
		"remarks: |\n  Spoke to Robin.\n\n    Indented   further.\n"
	keysAfter = "asked: [first, second]\n"
	oddDate   = "followed_up: last   Tuesday"
)

// OldLines are the lines Rolecall does not use of each meta.yml OldDetailsWorkspace gives
// some, by folder.
func OldLines(cases ...string) map[string][]string {
	lines := map[string][]string{}
	if slices.Contains(cases, UnknownKeys) {
		all := strings.TrimPrefix(keysBefore, "# A comment of the Owner's\n") + keysAfter
		lines[UnknownKeysFolder] = strings.Split(strings.TrimSuffix(all, "\n"), "\n")
	}
	if slices.Contains(cases, OddFollowUp) {
		lines[OddFollowUpFolder] = []string{oddDate}
	}
	return lines
}

// OldDetailsWorkspace is a copy of the Workspace v0.7.4 left, with each of cases added.
// fixtures is the path to the repository's fixtures folder.
func OldDetailsWorkspace(t testing.TB, fixtures string, cases ...string) string {
	t.Helper()
	root := besideNothing(t, filepath.Join(fixtures, "old-releases", "v0.7.4"))
	write := func(name, content string) {
		path := filepath.Join(root, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	insert := func(folder, before, after string) {
		name := folder + "/meta.yml"
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil {
			t.Fatal(err)
		}
		head, log, found := strings.Cut(string(data), "status_log:\n")
		if !found {
			t.Fatalf("%s has no status_log", name)
		}
		write(name, head+before+"status_log:\n"+log+after)
	}
	for _, name := range cases {
		switch name {
		case UnknownKeys:
			insert(UnknownKeysFolder, keysBefore, keysAfter)
		case OddFollowUp:
			insert(OddFollowUpFolder, oddDate+"\n", "")
		case UnlistedOnly:
			write(UnlistedFolder+"/meta.yml", "schema: 1\ntitle: \"Data Engineer\"\ncompany: \"Saltbush Works\"\ntrack: \""+
				UnlistedTrack+"\"\nadded_by: \"agent\"\nstatus_log:\n  - {status: Lead, at: 2026-12-30}\n")
			write(UnlistedFolder+"/jd.md", "A fictional ad.\n")
		case NoRecord:
			for file, content := range NoRecordFiles {
				write(NoRecordFolder+"/"+file, content)
			}
		default:
			t.Fatalf("no such case: %s", name)
		}
	}
	return root
}
