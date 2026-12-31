package store

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"
)

// These tests hold a change that is only partly made, or made and not confirmed, to what it says:
// what is done, what is left, where the older files are and what to do next.

// brokenDisk is the disk with an answer to each step: "rename", "away" and "remove" before they are made,
// "renamed" and "removed" after, and "flush".
type brokenDisk struct {
	osFiles
	says   func(step, path string) error
	noSwap bool // as on Windows
}

func (b brokenDisk) Rename(from, to string) error {
	if inHold(to) { // on its way: "rename" is for the names in use
		if err := b.says("away", from); err != nil {
			return err
		}
		return b.osFiles.Rename(from, to)
	}
	return b.place(to, func() error { return b.osFiles.Rename(from, to) })
}

// inHold reports a path in a folder that a file is replaced or deleted through.
func inHold(path string) bool { return strings.Contains(path, holdPrefix) }

func (b brokenDisk) RenameNew(from, to string) error {
	return b.place(to, func() error { return b.osFiles.RenameNew(from, to) })
}

func (b brokenDisk) Swap(from, to string) error {
	if b.noSwap || !canSwap() {
		return errNoSwap // before it counts as a step
	}
	return b.place(to, func() error { return b.osFiles.Swap(from, to) })
}

// canSwap reports whether two files can swap names in the folder that tests use.
var canSwap = sync.OnceValue(func() bool {
	dir, err := os.MkdirTemp("", "swap")
	if err != nil {
		return false
	}
	defer func() { _ = os.RemoveAll(dir) }()
	a, b := filepath.Join(dir, "a"), filepath.Join(dir, "b")
	return errors.Join(os.WriteFile(a, nil, privateFileMode), os.WriteFile(b, nil, privateFileMode), osFiles{}.Swap(a, b)) == nil
})

func (b brokenDisk) place(to string, rename func() error) error {
	if err := b.says("rename", to); err != nil {
		return err
	}
	if err := rename(); err != nil {
		return err
	}
	return b.says("renamed", to)
}

func (b brokenDisk) Remove(path string) error {
	if err := b.says("remove", path); err != nil {
		return err
	}
	if err := b.osFiles.Remove(path); err != nil {
		return err
	}
	return b.says("removed", path)
}

func (b brokenDisk) SyncDir(path string) error { return b.says("flush", path) }

// failsAt fails one step on files of that name.
func failsAt(step, name string) brokenDisk {
	return brokenDisk{says: func(now, path string) error {
		if now == step && filepath.Base(path) == name {
			return errDiskFailed
		}
		return nil
	}}
}

// failsFrom fails every step once that one is made on a file of that name.
func failsFrom(step, name string) brokenDisk {
	failing := false
	return brokenDisk{says: func(now, path string) error {
		if failing {
			return errDiskFailed
		}
		failing = now == step && filepath.Base(path) == name
		return nil
	}}
}

// says checks that err holds every text.
func says(t *testing.T, err error, texts ...string) {
	t.Helper()
	if err == nil {
		t.Errorf("no error, want one that says %q", texts)
		return
	}
	for _, text := range texts {
		if !strings.Contains(err.Error(), text) {
			t.Errorf("%q does not say %q", err, text)
		}
	}
}

func holdsText(t *testing.T, path, want string) {
	t.Helper()
	if data, err := os.ReadFile(path); err != nil || string(data) != want {
		t.Errorf("%s holds %q, %v; want %q", filepath.Base(path), data, err, want)
	}
}

func deletedCV(t *testing.T) (s *Store, text, pdf string) {
	t.Helper()
	s, _ = sqliteFern(t)
	if err := guardedChanges()["restore a deleted CV"].prepare(t, s, ""); err != nil {
		t.Fatal(err)
	}
	return s, filepath.Join(s.root, cvDir, "general.md"), filepath.Join(s.root, cvDir, outDir, "general", "Old.pdf")
}

// A CV deletion that stops half way says what is gone, what is left and which item has all of it.
// The same deletion again goes on with that item.
func TestAStoppedCVDeletionNamesTheItemWithAllOfIt(t *testing.T) {
	s, _ := sqliteFern(t)
	if err := guardedChanges()["delete a CV"].prepare(t, s, ""); err != nil {
		t.Fatal(err)
	}
	s.files = failsAt("remove", "general.md")
	item, err := s.DeleteCV("general", RevisionOf([]byte("old CV")))
	says(t, err, "general.md could not be deleted", "Deleted already: Old.pdf", "deleted item 1", "delete it again")
	if item != 1 || Made(err) {
		t.Errorf("item %d, made %v; want 1 and not made", item, Made(err))
	}
	s.files = nil
	if item, err = s.DeleteCV("general", RevisionOf([]byte("old CV"))); err != nil || item != 1 {
		t.Fatalf("the deletion again gave item %d, %v; want the first item, which has the PDF", item, err)
	}
	if _, err := s.RestoreDeleted(item, ""); err != nil {
		t.Fatal(err)
	}
	holdsText(t, filepath.Join(s.root, cvDir, "general.md"), "old CV")
	holdsText(t, filepath.Join(s.root, cvDir, outDir, "general", "Old.pdf"), string(testPDF("old build")))
	// Another build is no part of that item.
	if err := buildCV("Old.pdf", "newer build")(t, s, ""); err != nil {
		t.Fatal(err)
	}
	if item, err = s.DeleteCV("general", RevisionOf([]byte("old CV"))); err != nil || item == 1 {
		t.Errorf("a later deletion gave item %d, %v; want one of its own", item, err)
	}
}

// A restored CV says of each file whether it is back, and names the item to go on with.
func TestARestoredCVSaysWhatIsBack(t *testing.T) {
	const theirs = "a newer build"
	for name, c := range map[string]struct {
		disk  FileSystem
		put   func(pdf string) error
		says  []string
		made  bool
		clear bool // what was put in the way has to go first
		pdf   string
	}{
		"the PDF is back and not confirmed": {disk: failsFrom("renamed", "Old.pdf"), made: true,
			says: []string{"Back: general.md", "did not confirm it, so a power cut may undo it: Old.pdf"}, pdf: string(testPDF("old build"))},
		"the text is back and not confirmed": {disk: failsFrom("renamed", "general.md"),
			says: []string{"did not confirm it, so a power cut may undo it: general.md", "did not save it: Old.pdf", "restore item 1 once more"}},
		"a link is in the way": {put: func(pdf string) error { return os.Symlink("nowhere", pdf) }, clear: true,
			says: []string{"Back: general.md", "a link or a folder has its place: Old.pdf", "Move away", "restore item 1 once more"}},
		"a folder is in the way": {put: func(pdf string) error { return os.Mkdir(pdf, privateDirMode) }, clear: true,
			says: []string{"a link or a folder has its place: Old.pdf", "Move away"}},
		"a newer build is there": {put: func(pdf string) error { return os.WriteFile(pdf, []byte(theirs), privateFileMode) }, made: true,
			says: []string{"Back: general.md", "another file is there, such as a newer build: Old.pdf"}, pdf: theirs},
	} {
		t.Run(name, func(t *testing.T) {
			s, text, pdf := deletedCV(t)
			if c.put != nil {
				if err := c.put(pdf); err != nil {
					t.Skip("this system makes none:", err)
				}
			}
			s.files = c.disk
			err := restoreFirst(t, s, "")
			says(t, err, append(c.says, "Deleted item 1 still has all of it")...)
			if Made(err) != c.made {
				t.Errorf("made = %v, want %v: %v", Made(err), c.made, err)
			}
			holdsText(t, text, "old CV")
			if c.made {
				holdsText(t, pdf, c.pdf)
				return
			}
			s.files = nil
			if c.clear {
				if err := os.Remove(pdf); err != nil {
					t.Fatal(err)
				}
			}
			if err := restoreFirst(t, s, ""); err != nil {
				t.Errorf("the restore once more: %v", err)
			}
			holdsText(t, pdf, string(testPDF("old build")))
		})
	}
}

// twoFiles leaves Older.pdf beside New.pdf in the Slot, as a stopped replacement does.
func twoFiles(t *testing.T, s *Store, slot Slot) (dir string) {
	t.Helper()
	if _, _, err := s.Attach(slot, textUpload(t, "New.pdf", "newer file"), ""); err != nil {
		t.Fatal(err)
	}
	dir, err := s.slotDir(slot, nil)
	if err != nil {
		t.Fatal(err)
	}
	older := filepath.Join(dir, "Older.pdf")
	if err := errors.Join(os.WriteFile(older, []byte("older file"), privateFileMode), os.Chtimes(older, time.Unix(1, 0), time.Unix(1, 0))); err != nil {
		t.Fatal(err)
	}
	return dir
}

// A replacement that is undone puts back the file it displaced, not only the one that counts.
func TestAFailedReplacementPutsBackWhatItDisplaced(t *testing.T) {
	for name, in := range map[string]func(*testing.T, string) Slot{"Application": slotForResume, "general CV": slotForCV} {
		t.Run(name, func(t *testing.T) {
			s, folder := sqliteFern(t)
			slot := in(t, folder)
			dir := twoFiles(t, s, slot)
			s.files = failsAt("remove", "New.pdf")
			_, _, err := s.Attach(slot, textUpload(t, "Older.pdf", "newest file"), heldIn(t, s, slot))
			if err == nil || unfinished(err) {
				t.Errorf("Attach = %v, want a plain failure, as nothing changed", err)
			}
			holdsText(t, filepath.Join(dir, "New.pdf"), "newer file")
			holdsText(t, filepath.Join(dir, "Older.pdf"), "older file")
		})
	}
}

// An older file that is put back beside a newer one that will not go is not in use yet.
func TestAFileThatDoesNotCountYetIsNotFinished(t *testing.T) {
	s, folder := sqliteFern(t)
	slot := slotForResume(t, folder)
	if _, _, err := s.Attach(slot, textUpload(t, "Old.pdf", "old file"), ""); err != nil {
		t.Fatal(err)
	}
	before, _, err := s.Attach(slot, textUpload(t, "New.pdf", "new file"), heldIn(t, s, slot))
	if err != nil {
		t.Fatal(err)
	}
	s.files = brokenDisk{says: func(step, _ string) error {
		if step == "remove" {
			return errDiskFailed
		}
		return nil
	}}
	_, _, err = s.Attach(slot, *before, heldIn(t, s, slot))
	says(t, err, "not finished", "In use now: New.pdf", "again")
	if Made(err) {
		t.Error("it counts as made")
	}
	s.files = nil
	if _, now, err := s.Attach(slot, *before, heldIn(t, s, slot)); err != nil || now.Name != "Old.pdf" {
		t.Errorf("the same change again gave %+v, %v", now, err)
	}
}

// A change to a Slot of two files that deleted only the older one says so, and where its copy is.
func TestAStoppedChangeOfTwoFilesSaysWhatIsGone(t *testing.T) {
	for name, c := range map[string]struct {
		change func(t *testing.T, s *Store) error
		kept   string
	}{
		"attach": {func(t *testing.T, s *Store) error {
			_, _, err := s.Attach(CVSlot(), textUpload(t, "Third.pdf", "third file"), heldIn(t, s, CVSlot()))
			return err
		}, keptBeside},
		"remove": {func(t *testing.T, s *Store) error {
			_, err := s.RemoveAttached(CVSlot(), heldIn(t, s, CVSlot()))
			return err
		}, keptBeside},
		"client removes": {func(t *testing.T, s *Store) error {
			_, err := s.RemoveCVFile(heldIn(t, s, CVSlot()))
			return err
		}, keptDeleted},
	} {
		t.Run(name, func(t *testing.T) {
			s, _ := sqliteFern(t)
			dir := twoFiles(t, s, CVSlot())
			s.files = failsAt("remove", "New.pdf")
			err := c.change(t, s)
			says(t, err, "New.pdf could not be deleted", "Deleted already: Older.pdf", c.kept, "again")
			if Made(err) {
				t.Error("it counts as made")
			}
			holdsText(t, filepath.Join(dir, "New.pdf"), "newer file")
			if there, _ := lexists(filepath.Join(dir, "Third.pdf")); there {
				t.Error("the new file was left")
			}
			s.files = nil
			if err := c.change(t, s); err != nil {
				t.Errorf("the same change again: %v", err)
			}
		})
	}
}

// Undo of an added ad deletes it, and says so however often it is asked while the disk fails.
func TestARepeatedUndoOfAnAdSaysItIsDeleted(t *testing.T) {
	s, folder := sqliteFern(t)
	before, err := s.ReadEditFiles(folder, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.WriteDocument(folder, jdFile, []byte("an ad")); err != nil {
		t.Fatal(err)
	}
	after, err := s.ReadEditFiles(folder, true)
	if err != nil {
		t.Fatal(err)
	}
	s.files = failsFrom("removed", jdFile)
	for range 2 {
		err := s.PutEditBack(folder, before, after)
		left, ok := errors.AsType[*UnfinishedError](err)
		if !ok || left.Deleted != jdFile || left.InUse != "" || !Made(err) {
			t.Errorf("the Undo gave %+v, want that jd.md is deleted", err)
		}
	}
}

// A name that is taken is refused with that name and another that is free.
func TestATakenNameIsRefusedWithAnother(t *testing.T) {
	for kind, put := range map[string]func(path string) error{
		"a link":   func(path string) error { return os.Symlink("nowhere", path) },
		"a folder": func(path string) error { return os.Mkdir(path, privateDirMode) },
		"a file":   func(path string) error { return os.WriteFile(path, nil, privateFileMode) },
	} {
		t.Run(kind, func(t *testing.T) {
			s, _ := sqliteFern(t)
			dir := filepath.Join(s.root, cvDir, attachedDir)
			if err := os.MkdirAll(dir, privateDirMode); err != nil {
				t.Fatal(err)
			}
			for _, name := range []string{"Taken.pdf", "Taken (2).pdf"} {
				if err := put(filepath.Join(dir, name)); err != nil {
					t.Skip("this system makes none:", err)
				}
			}
			err := attachTo(slotForCV, "Taken.pdf", "a file")(t, s, "")
			says(t, err, kind+" that", "called Taken.pdf", "such as Taken (3).pdf")
			if err := attachTo(slotForCV, "Taken (3).pdf", "a file")(t, s, ""); err != nil {
				t.Error(err)
			}
		})
	}
}

// refuseFit makes the database refuse to record that Fit.
func refuseFit(t *testing.T, s *Store, fit string) {
	t.Helper()
	if _, err := s.db.Exec("CREATE TRIGGER no_fit BEFORE UPDATE ON applications WHEN NEW.fit='" + fit + "' BEGIN SELECT RAISE(ABORT,'injected'); END"); err != nil {
		t.Fatal(err)
	}
}

// A file and the key that describes it: one without the other is no finished change, and a change
// that was taken back is none at all.
func TestAFileWhoseKeyIsNotRecordedIsNotFinished(t *testing.T) {
	setup := func(t *testing.T) (*Store, string, string) {
		s, folder := sqliteFern(t)
		if err := s.ReplaceFit(folder, []byte("old reasons"), "Good"); err != nil {
			t.Fatal(err)
		}
		return s, folder, filepath.Join(folder, fitFile)
	}
	t.Run("the text is not confirmed", func(t *testing.T) {
		s, folder, path := setup(t)
		s.files = failsFrom("renamed", fitFile)
		err := s.ReplaceFit(folder, []byte("new reasons"), "Poor")
		says(t, err, "In use now: fit.md", "Its fit was not recorded", "Save it again")
		if Made(err) {
			t.Error("it counts as made")
		}
		holdsText(t, path, "new reasons")
		s.files = nil
		if err := s.ReplaceFit(folder, []byte("new reasons"), "Poor"); err != nil {
			t.Fatal(err)
		}
		if a, err := s.Rescan(folder); err != nil || a.Fit != "Poor" {
			t.Errorf("fit = %q, %v", a.Fit, err)
		}
	})
	for name, noSwap := range map[string]bool{"the text cannot go back": false, "the text cannot go back, without a swap": true} {
		t.Run(name, func(t *testing.T) {
			s, folder, path := setup(t)
			refuseFit(t, s, "Poor")
			renames := 0
			s.files = brokenDisk{noSwap: noSwap, says: func(step, at string) error {
				if step == "rename" && at == path {
					if renames++; renames > 1 {
						return errDiskFailed
					}
				}
				return nil
			}}
			err := s.ReplaceFit(folder, []byte("new reasons"), "Poor")
			says(t, err, "In use now: fit.md", keptInHistory, "Its fit was not recorded")
			if Made(err) {
				t.Error("it counts as made")
			}
			holdsText(t, path, "new reasons")
		})
	}
	t.Run("neither text can have the name", func(t *testing.T) {
		if runtime.GOOS == windowsOS || os.Geteuid() == 0 {
			t.Skip("a folder that takes no file is made with its mode")
		}
		s, folder, path := setup(t)
		refuseFit(t, s, "Poor")
		renames := 0
		const readOnly = 0o500
		s.files = brokenDisk{noSwap: true, says: func(step, at string) error {
			if step == "rename" && at == path {
				if renames++; renames > 1 {
					return errors.Join(errDiskFailed, os.Chmod(folder, readOnly))
				}
			}
			return nil
		}}
		err := s.ReplaceFit(folder, []byte("new reasons"), "Poor")
		if err := os.Chmod(folder, privateDirMode); err != nil {
			t.Fatal(err)
		}
		says(t, err, "fit.md was moved, so it is now in "+fernFolder+"/"+holdPrefix, keptInHistory, "open the Workspace again, which puts it back", "Its fit was not recorded")
		if Made(err) || strings.Contains(err.Error(), "In use now") {
			t.Errorf("%v; but nothing is in use", err)
		}
		s.files = nil
		s.settleAllHolds()
		holdsText(t, path, "new reasons")
	})
	t.Run("the text is back and not confirmed", func(t *testing.T) {
		s, folder, path := setup(t)
		refuseFit(t, s, "Poor")
		renames, failing := 0, false
		s.files = brokenDisk{says: func(step, at string) error {
			if failing {
				return errDiskFailed
			}
			if step == "renamed" && at == path {
				renames++
				failing = renames > 1
			}
			return nil
		}}
		err := s.ReplaceFit(folder, []byte("new reasons"), "Poor")
		if err == nil || unfinished(err) || !errors.Is(err, ErrNotDurable) {
			t.Errorf("ReplaceFit = %v, want that nothing changed", err)
		}
		holdsText(t, path, "old reasons")
	})
}

// A submission whose packet is there but not confirmed is not recorded, says so, and goes on.
func TestAnUnconfirmedPacketIsNotCalledUntouched(t *testing.T) {
	s, folder := submissionBench(t)
	packet, err := s.BrowserSubmission(folder, SubmissionRequest{Action: "prepare"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.BrowserSubmission(folder, SubmissionRequest{Action: "approve", Attempt: packet.Attempt, Approved: true, FormRevision: reviewedForm(t, s, folder)}); err != nil {
		t.Fatal(err)
	}
	confirm := SubmissionRequest{Action: submissionConfirm, Attempt: packet.Attempt, Confirmed: true}
	s.files = failsFrom("renamed", sentDir)
	_, err = s.BrowserSubmission(folder, confirm)
	says(t, err, "is in sent", "not Applied yet", "confirm the submission again")
	if there, _ := lexists(filepath.Join(folder, sentDir)); !there || Made(err) {
		t.Errorf("sent/ there %v, made %v", there, Made(err))
	}
	s.files = nil
	if _, err = s.BrowserSubmission(folder, confirm); err != nil {
		t.Error(err)
	}
}

// A build that is saved gives its path, whatever its warning.
func TestASavedBuildGivesItsPath(t *testing.T) {
	s, folder := sqliteFern(t)
	for name, build := range map[string]func() (string, error){
		"Document": func() (string, error) { return s.PublishPDF(folder, "Resume.pdf", testPDF("a build")) },
		"CV":       func() (string, error) { return s.PublishCVPDF("general", "Resume.pdf", testPDF("a build")) },
	} {
		s.files = failsFrom("renamed", "Resume.pdf")
		path, err := build()
		if !Made(err) || filepath.Base(path) != "Resume.pdf" {
			t.Errorf("%s: %q, %v", name, path, err)
		}
		s.files = nil
	}
}

// The cache of fetched ads drops what it wrote itself, and nothing else that is in its folder.
func TestTheFetchedAdCacheDeletesOnlyItsOwn(t *testing.T) {
	s, _ := sqliteFern(t)
	save := func() string {
		t.Helper()
		ref, err := s.SaveFetchedAd([]byte("an ad"))
		if err != nil {
			t.Fatal(err)
		}
		return filepath.Join(s.root, FetchedAdsDir, ref)
	}
	own, edited := save(), save()
	dir := filepath.Dir(own)
	theirs := map[string]string{
		filepath.Join(dir, "my notes.txt"):          "mine",
		filepath.Join(dir, strings.Repeat("A", 32)): "mine",
		filepath.Join(dir, strings.Repeat("a", 32)): "mine",
		edited: "an ad, and what I think of it",
	}
	for path, text := range theirs {
		if err := errors.Join(os.WriteFile(path, []byte(text), privateFileMode), os.Chtimes(path, time.Unix(1, 0), time.Unix(1, 0))); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Chtimes(own, time.Unix(1, 0), time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	save()
	for path, text := range theirs {
		holdsText(t, path, text)
	}
	if there, _ := lexists(own); there {
		t.Error("the expired ad was kept")
	}
}

// A .gitignore in that folder with other text is somebody's, so it stays.
func TestTheFetchedAdCacheKeepsAnotherIgnoreFile(t *testing.T) {
	s, _ := sqliteFern(t)
	path := filepath.Join(s.root, FetchedAdsDir, gitignoreFile)
	for _, text := range []string{"*\n", "*\n!keep.txt\n"} {
		if text != "*\n" {
			if err := os.WriteFile(path, []byte(text), privateFileMode); err != nil {
				t.Fatal(err)
			}
		}
		if _, err := s.SaveFetchedAd([]byte("an ad")); err != nil {
			t.Fatal(err)
		}
		holdsText(t, path, text)
	}
}

// When neither PDF will go and the folder cannot be listed, nobody knows which file is in use.
func TestAnUnknownActiveFileIsNotFinished(t *testing.T) {
	if runtime.GOOS == windowsOS || os.Geteuid() == 0 {
		t.Skip("needs a folder that cannot be listed")
	}
	s, folder := sqliteFern(t)
	slot := slotForResume(t, folder)
	if _, _, err := s.Attach(slot, textUpload(t, "Old.pdf", "old file"), ""); err != nil {
		t.Fatal(err)
	}
	before, _, err := s.Attach(slot, textUpload(t, "New.pdf", "new file"), heldIn(t, s, slot))
	if err != nil {
		t.Fatal(err)
	}
	was := heldIn(t, s, slot)
	dir, err := s.slotDir(slot, nil)
	if err != nil {
		t.Fatal(err)
	}
	const enterOnly = 0o300
	t.Cleanup(func() { _ = os.Chmod(dir, privateDirMode) })
	s.files = brokenDisk{says: func(step, path string) error {
		if step == "remove" && filepath.Ext(path) == ".pdf" {
			return errors.Join(errDiskFailed, os.Chmod(dir, enterOnly))
		}
		return nil
	}}
	_, _, err = s.Attach(slot, *before, was)
	says(t, err, "cannot read which one is in use", "Make the same change again")
	if Made(err) {
		t.Error("it counts as made, so the Undo is used up")
	}
	s.files = nil
	if err := os.Chmod(dir, privateDirMode); err != nil {
		t.Fatal(err)
	}
	if _, now, err := s.Attach(slot, *before, was); err != nil || now.Name != "Old.pdf" {
		t.Errorf("the same change again gave %+v, %v", now, err)
	}
}

// A built PDF that cannot be read is not called another file, and the restore can be finished.
func TestARestoreSaysWhichPDFCannotBeRead(t *testing.T) {
	if runtime.GOOS == windowsOS || os.Geteuid() == 0 {
		t.Skip("needs a file that cannot be read")
	}
	s, _, pdf := deletedCV(t)
	if err := os.WriteFile(pdf, testPDF("old build"), 0); err != nil {
		t.Fatal(err)
	}
	err := restoreFirst(t, s, "")
	says(t, err, "could not be read: Old.pdf", "Make Old.pdf readable", "restore item 1 once more")
	if Made(err) || strings.Contains(err.Error(), "another file") {
		t.Errorf("the restore gave %v", err)
	}
	if err := os.Chmod(pdf, privateFileMode); err != nil {
		t.Fatal(err)
	}
	if err := restoreFirst(t, s, ""); err != nil {
		t.Error(err)
	}
}
