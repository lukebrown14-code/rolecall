package store

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// These tests change flushFolder and identify, which every Store shares, so none is parallel.

// flushes makes flushing a folder answer as with says, and nil elsewhere.
func flushes(t *testing.T, with func(folder string) error) {
	t.Helper()
	real := flushFolder
	t.Cleanup(func() { flushFolder = real })
	flushFolder = with
}

func neverConfirms(string) error { return errors.ErrUnsupported }

// oldShape is a Workspace of an earlier format, which opening upgrades. With first, no release
// that saves a first backup has opened it.
func oldShape(t *testing.T, first bool) string {
	t.Helper()
	root := currentDatabase(t)
	execAll(t, root, shapeF10a597...)
	if first {
		execAll(t, root, "PRAGMA application_id=0")
	}
	return root
}

func TestThreeAnswersOfADisk(t *testing.T) {
	failed := errors.New("injected I/O error")
	for _, c := range []struct {
		name      string
		answer    error
		confirmed bool
		err       error
	}{
		{"confirmed", nil, true, nil},
		{"cannot confirm", &os.PathError{Op: "sync", Path: "x", Err: errors.ErrUnsupported}, false, nil},
		{"failed", failed, false, failed},
	} {
		t.Run(c.name, func(t *testing.T) {
			flushes(t, func(string) error { return c.answer })
			confirmed, err := confirmFolders(nil, t.TempDir())
			if confirmed != c.confirmed || !errors.Is(err, c.err) {
				t.Errorf("confirmFolders = %v, %v; want %v, %v", confirmed, err, c.confirmed, c.err)
			}
		})
	}
}

// An upgrade replaces the records, so it waits for a backup that the disk has confirmed.
func TestAnUnconfirmedBackupStopsTheUpgrade(t *testing.T) {
	for _, first := range []bool{false, true} {
		root := oldShape(t, first)
		flushes(t, neverConfirms)
		s, err := OpenWorkspace(root)
		if err == nil {
			_ = s.Close()
			t.Fatalf("first open %v: upgraded with a backup that is not confirmed", first)
		}
		if !strings.Contains(err.Error(), "cannot confirm") || !strings.Contains(err.Error(), "Copy the Workspace folder") {
			t.Errorf("first open %v: %v does not say what to do", first, err)
		}
		if v := versionOf(t, root); v != 1 {
			t.Errorf("first open %v: version = %d, want 1", first, v)
		}
		// On a disk that can, it goes on.
		flushes(t, func(string) error { return nil })
		if s, err = OpenWorkspace(root); err != nil {
			t.Fatalf("first open %v: %v", first, err)
		}
		if s.FirstOpenBackup().Unconfirmed {
			t.Error("a confirmed backup is recorded as unconfirmed")
		}
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
	}
}

// A folder flush that fails stops an open, however the backup's disk names it.
func TestAFailedFlushOfTheBackupStopsTheUpgrade(t *testing.T) {
	failed := errors.New("injected I/O error")
	for _, first := range []bool{false, true} {
		root := oldShape(t, first)
		parent, err := resolve(filepath.Dir(root))
		if err != nil {
			t.Fatal(err)
		}
		flushes(t, func(folder string) error {
			if folder == parent {
				return failed
			}
			return nil
		})
		if s, err := OpenWorkspace(root); !errors.Is(err, failed) {
			if err == nil {
				_ = s.Close()
			}
			t.Fatalf("first open %v: %v, want the failure", first, err)
		}
		if v := versionOf(t, root); v != 1 {
			t.Errorf("first open %v: version = %d, want 1", first, v)
		}
		if left := backupsOf(t, root); len(left) != 0 {
			t.Errorf("first open %v left %v, which passes for a backup", first, left)
		}
	}
}

// Nothing is replaced by a first open without an upgrade, so the Workspace is the other copy. The
// Owner is told that the backup may not last.
func TestAFirstOpenSaysThatItsBackupIsUnconfirmed(t *testing.T) {
	imported := t.TempDir()
	if err := os.CopyFS(imported, os.DirFS("../../fixtures/restart-workspace")); err != nil {
		t.Fatal(err)
	}
	current := currentDatabase(t)
	execAll(t, current, "PRAGMA application_id=0")
	for name, root := range map[string]string{"import": imported, "current": current} {
		before := ownerFiles(t, root)
		flushes(t, neverConfirms)
		s, err := OpenWorkspace(root)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		first := s.FirstOpenBackup()
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		if first.Backup == "" || !first.Unconfirmed {
			t.Errorf("%s: the notice is %+v, which does not say that the backup is unconfirmed", name, first)
		}
		if name != "import" {
			continue
		}
		now := ownerFiles(t, root)
		var sums [][32]byte
		for _, sum := range now {
			sums = append(sums, sum)
		}
		for file, sum := range before {
			if !slices.Contains(sums, sum) {
				t.Errorf("%s: what %s held is gone", name, file)
			}
		}
	}
}

func TestABackupSaysWhenItsDiskCannotConfirmIt(t *testing.T) {
	s, _ := sqliteFern(t)
	for _, text := range []string{"old build", "new build"} {
		if _, err := s.PublishCVPDF("general", "General.pdf", testPDF(text)); err != nil {
			t.Fatal(err)
		}
	}
	saved, restored := filepath.Join(t.TempDir(), "saved"), filepath.Join(t.TempDir(), "restored")
	flushes(t, neverConfirms)
	note, err := s.BackupReport(saved)
	if err != nil || !strings.Contains(note, "cannot confirm that the backup was saved") {
		t.Errorf("the backup said %q, %v", note, err)
	}
	report, err := RestoreBackupReport(saved, restored)
	if err != nil || !strings.Contains(report.Note(), "cannot confirm that the restored Workspace was saved") {
		t.Errorf("the restore said %q, %v", report.Note(), err)
	}
	if copies, err := filepath.Glob(filepath.Join(restored, cvDir, outDir, "general", previousDir, "General-*.pdf")); err != nil || len(copies) != 1 {
		t.Errorf("the restored Workspace has the replaced PDFs %v, %v; want one", copies, err)
	}
	flushes(t, func(string) error { return nil })
	if note, err = s.BackupReport(saved + "2"); err != nil || strings.Contains(note, "cannot confirm") {
		t.Errorf("a confirmed backup said %q, %v", note, err)
	}
	failed := errors.New("injected I/O error")
	flushes(t, func(string) error { return failed })
	if _, err = s.BackupReport(saved + "3"); !errors.Is(err, failed) {
		t.Errorf("a failed backup gave %v", err)
	}
	if _, err := os.Lstat(saved + "3"); err == nil {
		t.Error("the failed backup is still there, and passes for one that was saved")
	}
}

// An older update backup goes only for one the disk has confirmed.
func TestAnUnconfirmedUpdateBackupRetiresNoOther(t *testing.T) {
	s, _ := sqliteFern(t)
	save := func() UpdateBackup {
		t.Helper()
		backup, err := s.BackupForUpdate(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		return backup
	}
	flushes(t, func(string) error { return nil })
	older := make([]UpdateBackup, 0, keptUpdateBackups)
	for range keptUpdateBackups {
		older = append(older, save())
	}
	there := func(b UpdateBackup) bool {
		_, err := os.Lstat(b.path)
		return err == nil
	}
	flushes(t, neverConfirms)
	save().HandedOver(t.Context())
	for _, b := range older {
		if !there(b) {
			t.Errorf("%s was deleted for a backup that is not confirmed", filepath.Base(b.path))
		}
	}
	flushes(t, func(string) error { return nil })
	save()
	if there(older[0]) {
		t.Error("a confirmed backup retired no older one")
	}
}

// When the old file cannot be put back either, the Owner reads which file is in use and where the
// other one is.
func TestAFailedPutBackSaysWhereBothFilesAre(t *testing.T) {
	const old, latest = "old file", "new file"
	for name, c := range map[string]struct {
		prepare, change func(*testing.T, *Store, string) error
		inUse, kept     string
		file            string
	}{
		"attached file": {attachTo(slotForResume, "Same.pdf", old), attachTo(slotForResume, "Same.pdf", latest), "Same.pdf", keptInHistory, fernFolder + "/attached/resume/Same.pdf"},
		"general CV":    {attachTo(slotForCV, "Same.pdf", old), attachTo(slotForCV, "Same.pdf", latest), "Same.pdf", keptBeside, "cv/attached/Same.pdf"},
		"Document":      {writeResume(old), writeResume(latest), resumeFile, keptInHistory, fernFolder + "/resume.md"},
		"CV":            {writeCVText(old), writeCVText(latest), "general.md", keptDeleted, "cv/general.md"},
	} {
		t.Run(name, func(t *testing.T) {
			s, disk := openWatched(t, copyRestartImported(t))
			defer disk.close(s)
			folder, path := filepath.Join(s.root, fernFolder), filepath.Join(s.root, filepath.FromSlash(c.file))
			if err := c.prepare(t, s, folder); err != nil {
				t.Fatal(err)
			}
			// The disk fails for good as soon as the new file is in place.
			s.files = failsOnce{disk, path}
			err := c.change(t, s, folder)
			left, ok := errors.AsType[*UnfinishedError](err)
			if !ok {
				t.Fatalf("the change gave %v, want an UnfinishedError", err)
			}
			if left.InUse != c.inUse || left.Kept != c.kept {
				t.Errorf("in use %q, kept in %q; want %q and %q", left.InUse, left.Kept, c.inUse, c.kept)
			}
			if !strings.Contains(err.Error(), c.inUse) || !strings.Contains(err.Error(), c.kept) {
				t.Errorf("%q names neither file", err)
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != latest {
				t.Errorf("%s holds %q, %v", c.file, data, err)
			}
			if !disk.keeps(old) {
				t.Error("the old file is gone")
			}
		})
	}
}

// failsOnce fails every step after one that puts a file at path.
type failsOnce struct {
	*watchedDisk
	path string
}

func (f failsOnce) Rename(from, to string) error {
	err := f.watchedDisk.Rename(from, to)
	if err == nil && to == f.path {
		f.failAt, f.lasting = f.step+1, true
	}
	return err
}

// The cleanup after a CV build deletes the PDFs it copied, and no other that has since taken the
// name of one. A PDF that cannot be told apart stays too.
func TestACVBuildDeletesOnlyThePDFsItCopied(t *testing.T) {
	setup := func(t *testing.T) (*Store, string, string) {
		s, _ := sqliteFern(t)
		first, err := s.PublishCVPDF("general", "Old.pdf", testPDF("old build"))
		if err != nil {
			t.Fatal(err)
		}
		return s, first, filepath.Join(filepath.Dir(first), "New.pdf")
	}
	t.Run("another file took the name", func(t *testing.T) {
		s, first, next := setup(t)
		s.files = replacedAfter{next, func() error {
			return errors.Join(os.Rename(first, first+".moved"), os.WriteFile(first, []byte("somebody else's"), privateFileMode))
		}}
		if _, err := s.PublishCVPDF("general", "New.pdf", testPDF("new build")); err != nil {
			t.Fatal(err)
		}
		if data, err := os.ReadFile(first); err != nil || string(data) != "somebody else's" {
			t.Errorf("the file that took the name holds %q, %v", data, err)
		}
	})
	t.Run("not identified", func(t *testing.T) {
		s, first, next := setup(t)
		hideIdentity(t, func(path string) bool {
			_, err := os.Lstat(next)
			return err == nil && filepath.Base(path) == "Old.pdf"
		})
		path, err := s.PublishCVPDF("general", "New.pdf", testPDF("new build"))
		if err == nil || runtime.GOOS == windowsOS && path != next {
			t.Errorf("PublishCVPDF = %q, %v; want what was left behind", path, err)
		}
		for _, file := range []string{first, next} {
			if _, err := os.Stat(file); err != nil {
				t.Error(err)
			}
		}
	})
}

// replacedAfter runs then once a file is in place at path.
type replacedAfter struct {
	path string
	then func() error
}

func (replacedAfter) CreateTemp(dir, pattern string) (AtomicFile, error) {
	return osFiles{}.CreateTemp(dir, pattern)
}

func (r replacedAfter) Rename(from, to string) error {
	err := osFiles{}.Rename(from, to)
	if err == nil && to == r.path {
		err = r.then()
	}
	return err
}
func (replacedAfter) Remove(path string) error                  { return osFiles{}.Remove(path) }
func (replacedAfter) RemoveAll(path string) error               { return osFiles{}.RemoveAll(path) }
func (replacedAfter) Mkdir(path string, mode os.FileMode) error { return osFiles{}.Mkdir(path, mode) }
func (replacedAfter) MkdirAll(path string, mode os.FileMode) error {
	return osFiles{}.MkdirAll(path, mode)
}
func (replacedAfter) SyncDir(string) error { return nil }
