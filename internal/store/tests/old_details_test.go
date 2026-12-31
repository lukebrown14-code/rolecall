package store_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// An import keeps what it does not put in the records, and tells the Owner (#636).

func requireOldLines(t *testing.T, s *store.Store, cases ...string) {
	t.Helper()
	for folder, want := range testenv.OldLines(cases...) {
		got, err := s.OldDetails(filepath.Join(s.Root(), filepath.FromSlash(folder)))
		if err != nil || !slices.Equal(got, want) {
			t.Errorf("%s: old details %q, %v, want %q", folder, got, err, want)
		}
	}
}

// exported are the files of the portable export by name.
func exported(t *testing.T, s *store.Store) map[string]string {
	t.Helper()
	var out bytes.Buffer
	if err := s.WritePortableExport(context.Background(), &out); err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(out.Bytes()), int64(out.Len()))
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{}
	for _, f := range z.File {
		r, err := f.Open()
		if err != nil {
			t.Fatal(err)
		}
		b, err := io.ReadAll(r)
		if err != nil {
			t.Fatal(err)
		}
		_ = r.Close()
		files[f.Name] = string(b)
	}
	return files
}

func exportedOldDetails(t *testing.T, files map[string]string) map[string][]string {
	t.Helper()
	var apps []struct {
		Folder string   `json:"folder"`
		Old    []string `json:"old_details"`
	}
	if err := json.Unmarshal([]byte(files["applications.json"]), &apps); err != nil {
		t.Fatal(err)
	}
	found := map[string][]string{}
	for _, a := range apps {
		if a.Old != nil {
			found[a.Folder] = a.Old
		}
	}
	return found
}

func records(t *testing.T, root string) map[string]string {
	t.Helper()
	found := map[string]string{}
	err := fs.WalkDir(os.DirFS(root), "jobs", func(name string, entry fs.DirEntry, err error) error {
		if err == nil && !entry.IsDir() {
			found[name] = fileText(t, filepath.Join(root, name))
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestAnImportKeepsTheLinesRolecallDoesNotUse(t *testing.T) {
	cases := []string{testenv.UnknownKeys, testenv.OddFollowUp}
	root := testenv.OldDetailsWorkspace(t, firstOpenFixtures, cases...)
	before := records(t, root)
	s := openAndClose(t, root)
	requireOldLines(t, s, cases...)
	for name, content := range before {
		if got := fileText(t, filepath.Join(s.Root(), name)); got != content {
			t.Errorf("%s changed: %q", name, got)
		}
	}

	folder := filepath.Join(s.Root(), filepath.FromSlash(testenv.UnknownKeysFolder))
	a, err := s.Rescan(folder)
	if err != nil || a.Company != "Brinehollow Water" || a.Status != store.StatusRejected || len(a.StatusLog) != 4 {
		t.Fatalf("record = %+v, %v", a, err)
	}
	odd, err := s.Rescan(filepath.Join(s.Root(), filepath.FromSlash(testenv.OddFollowUpFolder)))
	if err != nil || odd.FollowedUp != "" || odd.Status == "" {
		t.Fatalf("followed_up = %+v, %v", odd, err)
	}
	// What a Build or an AI client is given is made from the records, without them.
	built, err := s.ReadBuildFile(filepath.Join(folder, "meta.yml"))
	if err != nil || strings.Contains(string(built), "salary:") || strings.Contains(string(built), "Robin") {
		t.Errorf("build file = %q, %v", built, err)
	}
	// An Application with none has no old details.
	if got, err := s.OldDetails(filepath.Join(s.Root(), "jobs", "Platform", "thornwick-rail-maintenance-planner-2026-12-30")); got != nil || err != nil {
		t.Errorf("old details of a plain record = %q, %v", got, err)
	}

	want := testenv.OldLines(cases...)
	got := exportedOldDetails(t, exported(t, s))
	if len(got) != len(want) {
		t.Errorf("export: old details of %d Applications, want %d: %q", len(got), len(want), got)
	}
	for folder, lines := range want {
		if !slices.Equal(got[folder], lines) {
			t.Errorf("export %s: %q, want %q", folder, got[folder], lines)
		}
	}

	backup := filepath.Join(t.TempDir(), "backup")
	if err := s.Backup(backup); err != nil {
		t.Fatal(err)
	}
	restored := filepath.Join(t.TempDir(), "restored")
	if err := store.RestoreBackup(backup, restored); err != nil {
		t.Fatal(err)
	}
	requireOldLines(t, openAndClose(t, restored), cases...)
}

func TestAnImportAddsATrackThatIsNotListed(t *testing.T) {
	for name, settings := range map[string]string{"beside the listed one": "", "with no list": "{}\n"} {
		t.Run(name, func(t *testing.T) {
			root := testenv.OldDetailsWorkspace(t, firstOpenFixtures, testenv.UnlistedOnly)
			want := []string{"Platform", testenv.UnlistedTrack}
			if settings != "" {
				putText(t, filepath.Join(root, "workspace.json"), settings)
			} else {
				settings = fileText(t, filepath.Join(root, "workspace.json"))
			}
			s := openAndClose(t, root)
			tracks, err := s.Tracks()
			if err != nil {
				t.Fatal(err)
			}
			added := []string{testenv.UnlistedTrack}
			if settings == "{}\n" {
				want, added = []string{"Platform", testenv.UnlistedTrack}, []string{"Platform", testenv.UnlistedTrack}
			}
			if !slices.Equal(tracks, want) {
				t.Errorf("Tracks = %q, want %q", tracks, want)
			}
			if got := s.FirstOpenBackup().TracksAdded; !slices.Equal(got, added) {
				t.Errorf("told of %q, want %q", got, added)
			}
			if got := fileText(t, filepath.Join(s.Root(), "workspace.json")); got != settings {
				t.Errorf("workspace.json changed: %q", got)
			}
			if a, err := s.Rescan(filepath.Join(s.Root(), filepath.FromSlash(testenv.UnlistedFolder))); err != nil || a.Track != testenv.UnlistedTrack {
				t.Errorf("record = %+v, %v", a, err)
			}
			// Still told after the next open, and no setting holds the note.
			again := openAndClose(t, s.Root())
			if got := again.FirstOpenBackup().TracksAdded; !slices.Equal(got, added) {
				t.Errorf("told of %q after another open, want %q", got, added)
			}
			if strings.Contains(exported(t, again)["applications.json"], "rolecall_import_notes") {
				t.Error("the export holds the note")
			}
		})
	}
}

func TestAnImportRefusesATrackNameItCannotList(t *testing.T) {
	for name, track := range map[string]string{
		"differs only in capitals": "platform",
		"has a slash":              "Data/Science",
		"is a parent folder":       "..",
		"is hidden":                ".data",
		"is the archive":           "_archive",
		"is the manual Sweeps":     "Manual-Sweeps",
	} {
		t.Run(name, func(t *testing.T) {
			root := testenv.OldDetailsWorkspace(t, firstOpenFixtures, testenv.UnlistedOnly)
			meta := filepath.Join(root, filepath.FromSlash(testenv.UnlistedFolder), "meta.yml")
			putText(t, meta, strings.Replace(fileText(t, meta), `track: "Data"`, `track: "`+track+`"`, 1))
			s, err := store.OpenWorkspace(root)
			if err == nil {
				_ = s.Close()
				t.Fatal("the Workspace opened")
			}
			if !strings.Contains(err.Error(), "its Track is not listed in workspace.json") {
				t.Errorf("message = %v", err)
			}
		})
	}
}

func TestAnImportRefusesTwoNewTracksThatDifferOnlyInCapitals(t *testing.T) {
	root := testenv.OldDetailsWorkspace(t, firstOpenFixtures, testenv.UnlistedOnly)
	meta := fileText(t, filepath.Join(root, filepath.FromSlash(testenv.UnlistedFolder), "meta.yml"))
	putText(t, filepath.Join(root, "jobs", "Platform", "zz", "meta.yml"), strings.Replace(meta, `"Data"`, `"DATA"`, 1))
	if s, err := store.OpenWorkspace(root); err == nil {
		_ = s.Close()
		t.Fatal("the Workspace opened")
	}
}

func TestAnImportLeavesOutAFolderWithNoRecord(t *testing.T) {
	root := testenv.OldDetailsWorkspace(t, firstOpenFixtures, testenv.NoRecord)
	s := openAndClose(t, root)
	apps, err := s.Scan()
	if err != nil || len(apps) != 5 {
		t.Fatalf("Applications = %d, %v", len(apps), err)
	}
	record := s.FirstOpenBackup()
	if want := []string{testenv.NoRecordFolder}; !slices.Equal(record.Skipped, want) || len(record.MoreSkipped) != 0 {
		t.Errorf("told of %q and %q more, want %q", record.Skipped, record.MoreSkipped, want)
	}
	backup := filepath.Join(t.TempDir(), "backup")
	if err := s.Backup(backup); err != nil {
		t.Fatal(err)
	}
	files := exported(t, s)
	for name, content := range testenv.NoRecordFiles {
		rel := testenv.NoRecordFolder + "/" + name
		for _, base := range []string{s.Root(), record.Backup, backup} {
			if got := fileText(t, filepath.Join(base, filepath.FromSlash(rel))); got != content {
				t.Errorf("%s/%s = %q", base, rel, got)
			}
		}
		if files["documents/"+rel] != content {
			t.Errorf("export documents/%s = %q", rel, files["documents/"+rel])
		}
	}
}

func TestAnImportStopsAtAFolderWithSentFilesAndNoRecord(t *testing.T) {
	for name, sent := range map[string]string{"sent files": "sent/resume.md", "an empty sent folder": "sent/", "a file named sent": "sent"} {
		t.Run(name, func(t *testing.T) {
			root := testenv.OldDetailsWorkspace(t, firstOpenFixtures, testenv.NoRecord)
			path := filepath.Join(root, filepath.FromSlash(testenv.NoRecordFolder), filepath.FromSlash(sent))
			if strings.HasSuffix(sent, "/") {
				if err := os.MkdirAll(path, 0o700); err != nil {
					t.Fatal(err)
				}
			} else {
				putText(t, path, "# Alex Quinn\n")
			}
			s, err := store.OpenWorkspace(root)
			if err == nil {
				_ = s.Close()
				t.Fatal("the Workspace opened")
			}
			if !strings.Contains(err.Error(), "this Application's record is missing. Put it back, or move the folder out of jobs/") {
				t.Errorf("message = %v", err)
			}
		})
	}
}

func TestManyFoldersWithNoRecordAreNamedUpToALimit(t *testing.T) {
	root := testenv.OldDetailsWorkspace(t, firstOpenFixtures)
	for i := range 23 {
		putText(t, filepath.Join(root, "jobs", "Platform", "note-"+string(rune('a'+i)), "notes.md"), "n\n")
	}
	record := openAndClose(t, root).FirstOpenBackup()
	if len(record.Skipped) != 20 || len(record.MoreSkipped) != 3 {
		t.Errorf("told of %d and %q", len(record.Skipped), record.MoreSkipped)
	}
}
