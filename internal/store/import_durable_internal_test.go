package store

import (
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"testing"
)

// AUD-012: the import writes its staging folder without an fsync per file, then makes the
// whole batch durable before the folder is published. These hold the batch to every file
// and folder the import writes, and the open to reporting each step.

func TestImportBatchHoldsEveryFileAndFolderTheImportWrites(t *testing.T) {
	t.Parallel()
	stage := t.TempDir()
	if err := os.CopyFS(stage, os.DirFS("../../examples/workspace")); err != nil {
		t.Fatal(err)
	}
	if err := MigrateSettingsSQLite(stage); err != nil {
		t.Fatal(err)
	}
	batch := &durableBatch{}
	if err := migrateApplications(stage, deferredFiles{batch: batch}, nil); err != nil {
		t.Fatal(err)
	}
	versions := filepath.Join(stage, ".versions")
	found := 0
	err := filepath.WalkDir(versions, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		found++
		held := batch.files
		if d.IsDir() {
			held = batch.dirs
		}
		if !slices.Contains(held, path) {
			t.Errorf("%s is not in the batch made durable", path)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if found < 10 || !slices.Contains(batch.dirs, stage) {
		t.Fatalf("the import wrote %d Document versions; the stage folder in the batch: %v", found, slices.Contains(batch.dirs, stage))
	}
	if err := batch.sync(); err != nil {
		t.Fatal(err)
	}
	if len(batch.files) != 0 || len(batch.dirs) != 0 {
		t.Fatal("a synced batch still holds paths")
	}
}

func TestDurableBatchReportsAFileItCannotSync(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	batch := &durableBatch{}
	for _, name := range []string{"a", "b", "c"} {
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, []byte(name), 0o600); err != nil {
			t.Fatal(err)
		}
		batch.file(path)
	}
	batch.file(filepath.Join(dir, "gone"))
	batch.dir(dir)
	if err := batch.sync(); err == nil {
		t.Fatal("a batch with a missing file synced without error")
	}
}

func TestOpenWorkspaceReportsTheOneTimeImport(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS("../../examples/workspace")); err != nil {
		t.Fatal(err)
	}
	var steps []ImportProgress
	s, err := OpenWorkspaceReporting(root, func(p ImportProgress) { steps = append(steps, p) }, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Close(); err != nil {
		t.Fatal(err)
	}
	if len(steps) < 5 || steps[0].Step != ImportCopying || steps[len(steps)-2].Step != ImportChecking || steps[len(steps)-1].Step != ImportDone {
		t.Fatalf("steps = %+v", steps)
	}
	last := ImportProgress{}
	for _, p := range steps {
		if p.Step == ImportApplications {
			if p.Done < last.Done || p.Done > p.Total {
				t.Fatalf("counts go %+v then %+v", last, p)
			}
			last = p
		}
	}
	if last.Total < 10 || last.Done != last.Total {
		t.Fatalf("last count %+v", last)
	}
	steps = nil
	s, err = OpenWorkspaceReporting(root, func(p ImportProgress) { steps = append(steps, p) }, nil)
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
	if len(steps) != 0 {
		t.Fatalf("an imported Workspace reported %+v", steps)
	}
}

// An import makes rolecall.sqlite itself, private, and picks up the one a stopped import left
// without touching what it holds.
func TestCreateDatabaseFileIsPrivateAndKeepsWhatIsThere(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	path := filepath.Join(root, databaseName)
	if err := createDatabaseFile(root); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS != "windows" && info.Mode().Perm() != privateFileMode {
		t.Errorf("mode = %v, want %v", info.Mode().Perm(), privateFileMode)
	}
	if err := os.WriteFile(path, []byte("kept"), privateFileMode); err != nil {
		t.Fatal(err)
	}
	if err := createDatabaseFile(root); err != nil {
		t.Fatalf("a database file already there: %v", err)
	}
	if got, _ := os.ReadFile(path); string(got) != "kept" {
		t.Errorf("contents = %q, want them kept", got)
	}
	if err := createDatabaseFile(filepath.Join(root, "missing")); err == nil {
		t.Error("a folder that is not there: no error")
	}
}
