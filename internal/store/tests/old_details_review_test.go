package store_test

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// Cases found in review of the import of old details (#636).

func refusedOpen(t *testing.T, root string) string {
	t.Helper()
	s, err := store.OpenWorkspace(root)
	if err == nil {
		_ = s.Close()
		t.Fatal("the Workspace opened")
	}
	return err.Error()
}

// editOldDetail replaces old with new in the meta.yml of the Application folder.
func editOldDetail(t *testing.T, root, folder, old, replacement string) {
	t.Helper()
	meta := filepath.Join(root, filepath.FromSlash(folder), "meta.yml")
	text := fileText(t, meta)
	if !strings.Contains(text, old) {
		t.Fatalf("%s has no %q", folder, old)
	}
	putText(t, meta, strings.Replace(text, old, replacement, 1))
}

func TestAnImportStopsAtAFolderWithEarlierOrUnfinishedSentFilesAndNoRecord(t *testing.T) {
	for _, sent := range []string{"sent.earlier-2026-01-01", "sent.unfinished-2026-01-01", ".submission-example"} {
		t.Run(sent, func(t *testing.T) {
			root := testenv.OldDetailsWorkspace(t, firstOpenFixtures, testenv.NoRecord)
			putText(t, filepath.Join(root, filepath.FromSlash(testenv.NoRecordFolder), sent, "resume.md"), "# Alex Quinn\n")
			if got := refusedOpen(t, root); !strings.Contains(got, "this Application's record is missing") {
				t.Errorf("message = %v", got)
			}
		})
	}
}

func roleOf(track string) string {
	return `{"version":1,"roles":[{"id":"a","track":"` + track + `","titles":["x"]}]}`
}

func TestAnImportAddsATrackThatARoleNamesToo(t *testing.T) {
	root := testenv.OldDetailsWorkspace(t, firstOpenFixtures, testenv.UnlistedOnly)
	putText(t, filepath.Join(root, "jobs", "roles.json"), roleOf(testenv.UnlistedTrack))
	s := openAndClose(t, root)
	tracks, err := s.Tracks()
	if want := []string{"Platform", testenv.UnlistedTrack}; err != nil || !slices.Equal(tracks, want) {
		t.Errorf("Tracks = %q, %v", tracks, err)
	}
	if got := s.FirstOpenBackup().TracksAdded; !slices.Equal(got, []string{testenv.UnlistedTrack}) {
		t.Errorf("told of %q", got)
	}
	if data, _, err := s.RoleCatalogue(); err != nil || !strings.Contains(string(data), `"Data"`) {
		t.Errorf("catalogue = %s, %v", data, err)
	}
}

func TestATrackNamedOnlyByTheRoleCatalogueStopsTheImport(t *testing.T) {
	root := testenv.OldDetailsWorkspace(t, firstOpenFixtures, testenv.UnlistedOnly)
	putText(t, filepath.Join(root, "jobs", "roles.json"), roleOf("Nope"))
	if got := refusedOpen(t, root); !strings.Contains(got, "Track is not in workspace.json") {
		t.Errorf("message = %v", got)
	}
}

func TestTheOwnerIsToldOfEveryRecordWithLinesThatAreNotUsed(t *testing.T) {
	root := testenv.OldDetailsWorkspace(t, firstOpenFixtures, testenv.UnknownKeys, testenv.OddFollowUp)
	record := openAndClose(t, root).FirstOpenBackup()
	want := []string{testenv.UnknownKeysFolder + "/meta.yml", testenv.OddFollowUpFolder + "/meta.yml"}
	slices.Sort(want)
	if !slices.Equal(record.OldFiles, want) || len(record.MoreOldFiles) != 0 {
		t.Errorf("told of %q and %q, want %q", record.OldFiles, record.MoreOldFiles, want)
	}
}

func TestAMistypedKeyIsNamedToTheOwner(t *testing.T) {
	root := testenv.OldDetailsWorkspace(t, firstOpenFixtures, testenv.UnlistedOnly)
	editOldDetail(t, root, testenv.UnlistedFolder, "status_log:\n  - {status: Lead, at: 2026-12-30}\n", "staus: Applied\n")
	record := openAndClose(t, root).FirstOpenBackup()
	if want := []string{testenv.UnlistedFolder + "/meta.yml"}; !slices.Equal(record.OldFiles, want) {
		t.Errorf("told of %q, want %q", record.OldFiles, want)
	}
}

func TestManyRecordsWithLinesThatAreNotUsedAreAllListed(t *testing.T) {
	root := testenv.OldDetailsWorkspace(t, firstOpenFixtures)
	for i := range 23 {
		putText(t, filepath.Join(root, "jobs", "Platform", fmt.Sprintf("old-%02d", i), "meta.yml"),
			"schema: 1\ntitle: \"Engineer\"\ncompany: \"Saltbush Works\"\ntrack: \"Platform\"\nsalary: 1\n")
	}
	record := openAndClose(t, root).FirstOpenBackup()
	if len(record.OldFiles) != 20 || len(record.MoreOldFiles) != 3 || record.MoreOldFiles[2] != "jobs/Platform/old-22/meta.yml" {
		t.Errorf("told of %d and %q", len(record.OldFiles), record.MoreOldFiles)
	}
}

// v0.7.4 refused lines under a key it did not know. One letter from a key that holds them,
// they are most likely that list, so reading the record without them would lose it.
func TestAnImportStopsAtAListUnderAMistypedKey(t *testing.T) {
	for _, key := range []string{"status_lg", "satus_log", "status_logs", "stauts_log", "contacs"} {
		t.Run(key, func(t *testing.T) {
			root := testenv.OldDetailsWorkspace(t, firstOpenFixtures, testenv.UnlistedOnly)
			editOldDetail(t, root, testenv.UnlistedFolder, "status_log:\n", key+":\n")
			if got := refusedOpen(t, root); !strings.Contains(got, "one typing mistake from") {
				t.Errorf("message = %v", got)
			}
		})
	}
}

func TestABrokenValueOfAKeyRolecallDoesNotUseStopsTheImport(t *testing.T) {
	const lead = "status_log:\n  - {status: Lead, at: 2026-12-30}\n"
	for name, lines := range map[string]string{
		"an unclosed quote":               "salary: \"about\n  " + lead,
		"an unclosed quote alone":         "salary: \"about\n",
		"an unclosed single quote":        "salary: 'about\n",
		"an unclosed list":                "salary: [about,\n",
		"an unclosed map":                 "salary: {about: 1\n",
		"lines under a value":             "salary: 100\n  status_log:\n    - {status: Applied, at: 2026-12-30}\n",
		"lines under a value in quotes":   "salary: \"100\"\n  more\n",
		"text after a quoted value's end": "salary: \"100\" or so\n",
		"text after a list in one line":   "salary: [1] or so\n",
	} {
		t.Run(name, func(t *testing.T) {
			root := testenv.OldDetailsWorkspace(t, firstOpenFixtures, testenv.UnlistedOnly)
			editOldDetail(t, root, testenv.UnlistedFolder, lead, lines)
			if got := refusedOpen(t, root); !strings.Contains(got, filepath.Join("saltbush-works-data-engineer", "meta.yml")) {
				t.Errorf("message = %v", got)
			}
		})
	}
}

func TestValuesRolecallDoesNotUseThatAreWholeStillImport(t *testing.T) {
	root := testenv.OldDetailsWorkspace(t, firstOpenFixtures, testenv.UnlistedOnly)
	editOldDetail(t, root, testenv.UnlistedFolder, "status_log:\n",
		"salary: 'it''s # not a comment' # one\nasked: [\"a # b\"] # two\nremarks: |- # three\n  text\ntags: # four\n  - a\nstatus_log:\n")
	openAndClose(t, root)
}

func TestAnOwnersSettingNamedAsTheImportNotesIsKept(t *testing.T) {
	const setting = `"rolecall_import_notes":{"tracks":["Phantom"]}`
	for name, cases := range map[string][]string{"with nothing to tell": nil, "with a folder left out": {testenv.NoRecord}} {
		t.Run(name, func(t *testing.T) {
			root := testenv.OldDetailsWorkspace(t, firstOpenFixtures, cases...)
			putText(t, filepath.Join(root, "workspace.json"), `{"tracks":["Platform"],`+setting+"}\n")
			s := openAndClose(t, root)
			record := s.FirstOpenBackup()
			if len(record.TracksAdded) != 0 || len(record.Skipped) != len(cases) {
				t.Errorf("told of %q and %q", record.TracksAdded, record.Skipped)
			}
			values, _, err := s.SettingValues()
			if got := string(values["rolecall_import_notes"]); err != nil || got != `{"tracks":["Phantom"]}` || len(values) != 2 {
				t.Errorf("settings = %q, %v", values, err)
			}
		})
	}
}

func TestAnImportDoesNotNameHiddenOrReservedFolders(t *testing.T) {
	root := testenv.OldDetailsWorkspace(t, firstOpenFixtures)
	hidden := []string{"jobs/_archive/retired/notes.md", "jobs/Platform/.ignored/notes.md", "jobs/.trash/one/notes.md"}
	for _, name := range hidden {
		putText(t, filepath.Join(root, filepath.FromSlash(name)), "n\n")
	}
	if err := os.MkdirAll(filepath.Join(root, "jobs", "manual-sweeps", "x"), 0o700); err != nil {
		t.Fatal(err)
	}
	s := openAndClose(t, root)
	if got := s.FirstOpenBackup().Skipped; len(got) != 0 {
		t.Errorf("told of %q", got)
	}
	files := exported(t, s)
	for _, name := range hidden {
		if _, ok := files["documents/"+name]; ok {
			t.Errorf("the export holds %s", name)
		}
		if got := fileText(t, filepath.Join(s.Root(), filepath.FromSlash(name))); got != "n\n" {
			t.Errorf("%s = %q", name, got)
		}
	}
}
