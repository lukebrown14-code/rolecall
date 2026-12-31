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
	if err != nil || !strings.Contains(note.String(), "cannot confirm that the backup was saved") {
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
	if note, err = s.BackupReport(saved + "2"); err != nil || strings.Contains(note.String(), "cannot confirm") {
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
	return f.placed(to, f.watchedDisk.Rename(from, to))
}

func (f failsOnce) RenameNew(from, to string) error {
	return f.placed(to, f.watchedDisk.RenameNew(from, to))
}

func (f failsOnce) Swap(from, to string) error {
	return f.placed(to, f.watchedDisk.Swap(from, to))
}

func (f failsOnce) placed(to string, err error) error {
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
func (r replacedAfter) RenameNew(from, to string) error {
	err := osFiles{}.RenameNew(from, to)
	if err == nil && to == r.path {
		err = r.then()
	}
	return err
}
func (r replacedAfter) Swap(from, to string) error {
	err := osFiles{}.Swap(from, to)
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

// One folder that cannot be confirmed makes the whole backup unconfirmed, wherever it is.
func TestOneUnconfirmedFolderMakesTheBackupUnconfirmed(t *testing.T) {
	except := func(folder string) func(string) error {
		return func(path string) error {
			if strings.HasSuffix(filepath.ToSlash(path), folder) && strings.Contains(path, "rolecall-copy-") {
				return errors.ErrUnsupported
			}
			return nil
		}
	}
	withBuild := func(root string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Join(root, cvDir, outDir), privateDirMode); err != nil {
			t.Fatal(err)
		}
	}
	for _, folder := range []string{"cv/out", "cv"} {
		for _, first := range []bool{false, true} {
			root := oldShape(t, first)
			withBuild(root)
			flushes(t, except(folder))
			if s, err := OpenWorkspace(root); err == nil {
				_ = s.Close()
				t.Errorf("%s, first open %v: upgraded with a backup that is not all confirmed", folder, first)
			}
			if v := versionOf(t, root); v != 1 {
				t.Errorf("%s, first open %v: version = %d, want 1", folder, first, v)
			}
		}
		s, _ := sqliteFern(t)
		withBuild(s.root)
		flushes(t, except(folder))
		saved := filepath.Join(t.TempDir(), "saved")
		if note, err := s.BackupReport(saved); err != nil || !strings.Contains(note.String(), "cannot confirm") {
			t.Errorf("%s: the backup said %q, %v", folder, note, err)
		}
		if report, err := RestoreBackupReport(saved, saved+"-restored"); err != nil || !report.Unconfirmed {
			t.Errorf("%s: the restore said %+v, %v", folder, report, err)
		}
		if backup, err := s.BackupForUpdate(t.Context()); err != nil || !backup.unconfirmed {
			t.Errorf("%s: the update backup is unconfirmed = %v, %v", folder, backup.unconfirmed, err)
		}
	}
}

// A first backup that is used again is as unconfirmed as its folders are now.
func TestAReusedBackupIsConfirmedAgain(t *testing.T) {
	root := oldShape(t, true)
	if err := os.MkdirAll(filepath.Join(root, cvDir, outDir), privateDirMode); err != nil {
		t.Fatal(err)
	}
	flushes(t, neverConfirms)
	for _, answer := range []func(string) error{neverConfirms, func(path string) error {
		if strings.HasSuffix(filepath.ToSlash(path), "cv/out") {
			return errors.ErrUnsupported
		}
		return nil
	}} {
		flushes(t, answer)
		if s, err := OpenWorkspace(root); err == nil {
			_ = s.Close()
			t.Fatal("upgraded with a backup that is not confirmed")
		}
		if found := backupsOf(t, root); len(found) != 1 {
			t.Fatalf("backups = %v, want the first used again", found)
		}
	}
	flushes(t, func(string) error { return nil })
	s, err := OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	_ = s.Close()
}

// A copy in .previous/ that was edited is somebody's only one, so the next copy gets another name.
func TestAnEditedCopyIsNotReplaced(t *testing.T) {
	for _, c := range []struct {
		name, dir string
		put       func(*testing.T, *Store, string)
	}{
		{"build", "cv/out/general", func(t *testing.T, s *Store, text string) {
			if err := buildCV("A.pdf", text)(t, s, ""); err != nil {
				t.Fatal(err)
			}
		}},
		{"general CV", "cv/attached", func(t *testing.T, s *Store, text string) {
			if err := attachTo(slotForCV, "A.pdf", text)(t, s, ""); err != nil {
				t.Fatal(err)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, _ := sqliteFern(t)
			c.put(t, s, "one")
			c.put(t, s, "two")
			previous := filepath.Join(s.root, filepath.FromSlash(c.dir), previousDir)
			copies, err := filepath.Glob(filepath.Join(previous, "A-*.pdf"))
			if err != nil || len(copies) != 1 {
				t.Fatalf("copies = %v, %v", copies, err)
			}
			if err := os.WriteFile(copies[0], []byte("edited by hand"), privateFileMode); err != nil {
				t.Fatal(err)
			}
			c.put(t, s, "one")
			c.put(t, s, "three")
			c.put(t, s, "one")
			c.put(t, s, "three")
			if data, err := os.ReadFile(copies[0]); err != nil || string(data) != "edited by hand" {
				t.Errorf("the edited copy holds %q, %v", data, err)
			}
			// one, twice the same, has one more copy, and so have two and three.
			if all, err := filepath.Glob(filepath.Join(previous, "A-*.pdf")); err != nil || len(all) != 4 {
				t.Errorf("copies = %v, %v; want 4", all, err)
			}
		})
	}
}

func TestAPDFWhoseExtensionIsInCapitalsIsKept(t *testing.T) {
	s, _ := sqliteFern(t)
	dir := filepath.Join(s.root, cvDir, outDir, "general")
	if err := os.MkdirAll(dir, privateDirMode); err != nil {
		t.Fatal(err)
	}
	// On a disk that ignores case this is the very file that the build replaces.
	if err := os.WriteFile(filepath.Join(dir, "General.PDF"), []byte("by hand"), privateFileMode); err != nil {
		t.Fatal(err)
	}
	if err := buildCV("General.pdf", "new build")(t, s, ""); err != nil {
		t.Fatal(err)
	}
	copies, err := filepath.Glob(filepath.Join(dir, previousDir, "General-*"))
	if err != nil || len(copies) != 1 {
		t.Fatalf("copies = %v, %v; want one", copies, err)
	}
	if data, err := os.ReadFile(copies[0]); err != nil || string(data) != "by hand" {
		t.Errorf("the copy holds %q, %v", data, err)
	}
}

// Two names can be links to one file. A failed change puts back the one it replaced.
func TestAFailedChangePutsBackTheNameItReplaced(t *testing.T) {
	failed := errors.New("injected I/O error")
	for name, c := range map[string]struct {
		dir string
		put func(text string) func(*testing.T, *Store, string) error
	}{
		"build": {"cv/out/general", func(text string) func(*testing.T, *Store, string) error { return buildCV("A.pdf", text) }},
		"attachment": {fernFolder + "/attached/resume", func(text string) func(*testing.T, *Store, string) error {
			return attachTo(slotForResume, "A.pdf", text)
		}},
	} {
		t.Run(name, func(t *testing.T) {
			s, folder := sqliteFern(t)
			if err := c.put("old")(t, s, folder); err != nil {
				t.Fatal(err)
			}
			a := filepath.Join(s.root, filepath.FromSlash(c.dir), "A.pdf")
			for _, other := range []string{"0.pdf", "B.pdf"} {
				if err := os.Link(a, filepath.Join(filepath.Dir(a), other)); err != nil {
					t.Skip("this disk makes no hard links:", err)
				}
			}
			before, err := os.ReadFile(a)
			if err != nil {
				t.Fatal(err)
			}
			placed := false
			s.files = &hookedFiles{renamed: func(path string) { placed = placed || path == a }, flush: func(string) error {
				if placed {
					placed = false
					return failed
				}
				return nil
			}}
			if err := c.put("new")(t, s, folder); !errors.Is(err, ErrNotDurable) {
				t.Errorf("the change gave %v, want ErrNotDurable", err)
			}
			if now, err := os.ReadFile(a); err != nil || string(now) != string(before) {
				t.Errorf("A.pdf holds %q, %v; the error said that the old file is still in use", now, err)
			}
		})
	}
}

// What was not copied is neither deleted nor replaced, whatever kind of entry it is.
func TestWhatIsNotCopiedStays(t *testing.T) {
	entries := map[string]func(path string) error{
		"link":   func(path string) error { return os.Symlink("nowhere", path) },
		"folder": func(path string) error { return os.Mkdir(path, privateDirMode) },
	}
	for kind, make := range entries {
		t.Run(kind, func(t *testing.T) {
			s, folder := sqliteFern(t)
			out := filepath.Join(s.root, cvDir, outDir, "general")
			slot := filepath.Join(s.root, cvDir, attachedDir)
			for _, dir := range []string{out, slot} {
				if err := os.MkdirAll(dir, privateDirMode); err != nil {
					t.Fatal(err)
				}
			}
			notes := filepath.Join(folder, notesFile)
			if err := os.RemoveAll(notes); err != nil {
				t.Fatal(err)
			}
			at := []string{filepath.Join(out, "Beside.pdf"), filepath.Join(out, "Taken.pdf"), filepath.Join(slot, "Taken.pdf"), notes}
			for _, path := range at {
				if err := make(path); err != nil {
					t.Skip("this system makes none:", err)
				}
			}
			if err := buildCV("Real.pdf", "a build")(t, s, ""); err != nil {
				t.Error(err)
			}
			if err := buildCV("Taken.pdf", "a build")(t, s, ""); err == nil {
				t.Error("a build replaced it")
			}
			if err := attachTo(slotForCV, "Taken.pdf", "a file")(t, s, ""); !errors.Is(err, ErrAttachedName) {
				t.Errorf("attach gave %v, want ErrAttachedName", err)
			}
			_ = s.EnsureNotes(folder)
			for _, path := range at {
				if info, err := os.Lstat(path); err != nil || info.Mode().IsRegular() {
					t.Errorf("%s is gone or replaced: %v", path, err)
				}
			}
		})
	}
	t.Run("empty file", func(t *testing.T) {
		s, _ := sqliteFern(t)
		path := filepath.Join(s.root, cvDir, attachedDir, "X.pdf")
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), privateDirMode), os.WriteFile(path, nil, privateFileMode)); err != nil {
			t.Fatal(err)
		}
		if err := attachTo(slotForCV, "X.pdf", "a file")(t, s, ""); !errors.Is(err, ErrAttachedName) {
			t.Errorf("attach gave %v, want ErrAttachedName", err)
		}
	})
}

// hookedFiles is the disk with something said of each rename, and an answer to each flush.
type hookedFiles struct {
	osFiles
	renamed func(path string)
	removed func(path string)
	flush   func(folder string) error
}

func (h *hookedFiles) Rename(from, to string) error {
	err := h.osFiles.Rename(from, to)
	if err == nil && h.renamed != nil {
		h.renamed(to)
	}
	return err
}

func (h *hookedFiles) RenameNew(from, to string) error {
	err := h.osFiles.RenameNew(from, to)
	if err == nil && h.renamed != nil {
		h.renamed(to)
	}
	return err
}

func (h *hookedFiles) Swap(from, to string) error {
	err := h.osFiles.Swap(from, to)
	if err == nil && h.renamed != nil {
		h.renamed(to)
	}
	return err
}

func (h *hookedFiles) Remove(path string) error {
	err := h.osFiles.Remove(path)
	if err == nil && h.removed != nil {
		h.removed(path)
	}
	return err
}

func (h *hookedFiles) SyncDir(folder string) error { return h.flush(folder) }

// A deletion that the disk did not confirm is done, and says that it may not last. One on a disk
// that cannot confirm is only done.
func TestAnUnconfirmedDeletionIsTold(t *testing.T) {
	for name, c := range map[string]deletion{
		"Document":             guardedDeletion("delete a Document", resumeFile, "", keptInHistory),
		"attached file":        guardedDeletion("remove an attached file", "Old.pdf", "", keptInHistory),
		"general CV":           guardedDeletion("remove the general CV", "Old.pdf", "", keptBeside),
		"client's general CV":  guardedDeletion("client removes the general CV", "Old.pdf", "", keptDeleted),
		"CV":                   guardedDeletion("delete a CV", "general.md", "", "deleted item 1, which an AI client can restore"),
		"first note":           guardedDeletion("undo a first note", notesFile, "", keptInHistory),
		"older build":          guardedDeletion("build a CV under another name", "Old.pdf", "New.pdf", keptBeside),
		"attachment, new name": guardedDeletion("attach over another name", "Old.pdf", "New.pdf", keptInHistory),
		"general CV, new name": guardedDeletion("attach a general CV over another name", "Old.pdf", "New.pdf", keptBeside),
	} {
		for _, answer := range []error{errors.New("injected I/O error"), errors.ErrUnsupported} {
			t.Run(name+"/"+answer.Error(), func(t *testing.T) {
				s, folder := sqliteFern(t)
				if err := c.prepare(t, s, folder); err != nil {
					t.Fatal(err)
				}
				var gone string
				s.files = &hookedFiles{removed: func(path string) {
					if filepath.Base(path) == c.file {
						gone = path
					}
				}, flush: func(string) error {
					if gone != "" {
						return answer
					}
					return nil
				}}
				err := c.change(t, s, folder)
				if there, _ := lexists(gone); gone == "" || there {
					t.Fatalf("%s was not deleted: %v", c.file, err)
				}
				if cannotConfirm(answer) {
					if err != nil {
						t.Error(err)
					}
					return
				}
				left, ok := errors.AsType[*UnfinishedError](err)
				if !ok {
					t.Fatalf("the deletion gave %v, want an UnfinishedError", err)
				}
				if left.Deleted != c.file || left.InUse != c.inUse || left.Kept != c.kept || !strings.Contains(err.Error(), c.kept) || !strings.Contains(err.Error(), "power cut") {
					t.Errorf("%+v: %v", left, err)
				}
			})
		}
	}
}

// deletion is a guardedChange that deletes file, whose copy is then in kept. inUse is what it put in
// its place, if anything.
type deletion struct {
	guardedChange
	file, inUse, kept string
}

func guardedDeletion(name, file, inUse, kept string) deletion {
	return deletion{guardedChanges()[name], file, inUse, kept}
}

// A restore that stops at a built file says which one, and how to go on. Doing so works.
func TestAStoppedRestoreSaysHowToGoOn(t *testing.T) {
	s, _ := sqliteFern(t)
	c := guardedChanges()["restore a deleted CV"]
	if err := c.prepare(t, s, ""); err != nil {
		t.Fatal(err)
	}
	s.files = &replaceFails{name: "Old.pdf"}
	err := c.change(t, s, "")
	if !unfinished(err) || !strings.Contains(err.Error(), "Back: general.md") || !strings.Contains(err.Error(), "did not save it: Old.pdf") || !strings.Contains(err.Error(), "eleted item 1") {
		t.Errorf("the restore gave %v", err)
	}
	s.files = nil
	if err := c.change(t, s, ""); err != nil {
		t.Error(err)
	}
	if data, err := os.ReadFile(filepath.Join(s.root, cvDir, outDir, "general", "Old.pdf")); err != nil || string(data) != string(testPDF("old build")) {
		t.Errorf("the built file holds %q, %v", data, err)
	}
}

type replaceFails struct {
	osFiles
	name string
}

func (r *replaceFails) Rename(from, to string) error {
	if filepath.Base(to) == r.name {
		return errDiskFailed
	}
	return r.osFiles.Rename(from, to)
}

// A Document is not replaced while the copy of it in the history is not what it was.
func TestADamagedCopyStopsTheChange(t *testing.T) {
	s, folder := sqliteFern(t)
	if err := writeResume("old resume")(t, s, folder); err != nil {
		t.Fatal(err)
	}
	for path, data := range filesUnder(t, s.root) {
		if strings.Contains(path, versionsDir) && string(data) == "old resume" {
			if err := os.WriteFile(path, []byte("damaged"), privateFileMode); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := writeResume("new resume")(t, s, folder); !errors.Is(err, errDamagedSnapshot) {
		t.Errorf("the change gave %v", err)
	}
	if data, err := os.ReadFile(filepath.Join(folder, resumeFile)); err != nil || string(data) != "old resume" {
		t.Errorf("resume.md holds %q, %v", data, err)
	}
}
