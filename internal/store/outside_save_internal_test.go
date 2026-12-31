package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// These tests put another program's save into the gap between Rolecall's last look at a file and the
// moment the file is replaced or deleted. Whatever happens next, a stop included, that text and the
// one Rolecall knew are both still there, and the Owner is told.

const outsideText = "saved by another program"

var errStopped = errors.New("injected stop of the program")

// gapDisk saves outsideText over a file of the Owner's just before the gap-th time that one is to be
// replaced or deleted. Of the steps that change the disk, stopAt is where the program stops, and
// failFlush makes every folder flush fail once the save was made.
type gapDisk struct {
	osFiles
	t         *testing.T
	gap       int
	inPlace   bool // the other program writes in the file, and does not put a new one in its place
	noSwap    bool
	failFlush bool
	stopAt    int
	// taken is run after a file went into the hold, when its name has no file.
	taken func(path string)

	gaps, step int
	saved      string // the file that was saved
	savedAt    int    // and the step before
	stopped    bool
}

func (d *gapDisk) change(op func() error) error {
	if d.stopped {
		return errStopped // the clean-up that a stopped program does not do
	}
	if d.step++; d.step == d.stopAt {
		d.stopped = true
		panic(errStopped)
	}
	return op()
}

// about is told of each file that is about to lose its name.
func (d *gapDisk) about(path string) {
	if d.stopped || inHold(path) || strings.Contains(path, previousDir) || strings.Contains(path, versionsDir) || strings.HasPrefix(filepath.Base(path), ".meta-") {
		return
	}
	if _, err := os.Lstat(path); err != nil {
		return
	}
	if d.gaps++; d.gaps != d.gap {
		return
	}
	d.saved, d.savedAt = path, d.step
	saveOutside(d.t, path, outsideText, d.inPlace)
}

func saveOutside(t *testing.T, path, text string, inPlace bool) {
	t.Helper()
	to := path
	if !inPlace {
		to = filepath.Join(t.TempDir(), "saved")
	}
	if err := os.WriteFile(to, []byte(text), privateFileMode); err != nil {
		t.Fatal(err)
	}
	if !inPlace {
		if err := os.Rename(to, path); err != nil {
			t.Fatal(err)
		}
	}
}

func (d *gapDisk) CreateTemp(dir, pattern string) (f AtomicFile, err error) {
	err = d.change(func() error { f, err = d.osFiles.CreateTemp(dir, pattern); return err })
	return f, err
}

func (d *gapDisk) Rename(from, to string) error {
	d.about(from)
	d.about(to)
	err := d.change(func() error { return d.osFiles.Rename(from, to) })
	if err == nil && d.taken != nil && !inHold(from) && inHold(to) {
		d.taken(from)
	}
	return err
}

func (d *gapDisk) RenameNew(from, to string) error {
	return d.change(func() error { return d.osFiles.RenameNew(from, to) })
}

func (d *gapDisk) Swap(a, b string) error {
	if d.noSwap {
		return errNoSwap
	}
	d.about(b)
	return d.change(func() error { return d.osFiles.Swap(a, b) })
}

func (d *gapDisk) Remove(path string) error {
	d.about(path)
	return d.change(func() error { return d.osFiles.Remove(path) })
}

func (d *gapDisk) Mkdir(path string, mode os.FileMode) error {
	return d.change(func() error { return d.osFiles.Mkdir(path, mode) })
}

func (d *gapDisk) SyncDir(path string) error {
	if d.failFlush && d.saved != "" {
		return errDiskFailed
	}
	return d.change(func() error { return d.osFiles.SyncDir(path) })
}

// filesHolding are the files that hold text, wherever they are, without the temporary ones.
func filesHolding(t *testing.T, root, text string) []string {
	t.Helper()
	var found []string
	for path, data := range filesUnder(t, root) {
		if string(data) == text && !strings.HasPrefix(filepath.Base(path), ".meta-") {
			found = append(found, path)
		}
	}
	return found
}

func holdsLeft(t *testing.T, root string) []string {
	t.Helper()
	var found []string
	err := filepath.WalkDir(root, func(path string, _ fs.DirEntry, err error) error {
		if err == nil && strings.HasPrefix(filepath.Base(path), holdPrefix) {
			found = append(found, path)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

// gapChanges are the guarded changes, and those that only a save in the gap makes interesting.
func gapChanges() map[string]guardedChange {
	changes := guardedChanges()
	delete(changes, "restore a deleted CV") // it only makes files
	changes["replace a job ad"] = guardedChange{
		prepare: func(_ *testing.T, s *Store, folder string) error {
			return s.ReplaceJD(folder, "old ad", "blurb")
		},
		change: func(_ *testing.T, s *Store, folder string) error {
			return s.ReplaceJD(folder, "new ad", "full")
		},
		loses: []string{"old ad\n"},
		now:   "new ad\n",
	}
	changes["undo a first job ad"] = guardedChange{
		prepare: func(_ *testing.T, s *Store, folder string) error {
			return s.WriteDocument(folder, jdFile, []byte("first ad"))
		},
		change: func(_ *testing.T, s *Store, folder string) error {
			after, err := s.ReadEditFiles(folder, true)
			if err != nil {
				return err
			}
			before := after
			before.JD = FileBytes{}
			return s.PutEditBack(folder, before, after)
		},
		loses: []string{"first ad"},
	}
	return changes
}

func prepareGap(t *testing.T, c guardedChange) string {
	t.Helper()
	root := copyRestartImported(t)
	s, err := OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(c.prepare(t, s, filepath.Join(s.root, fernFolder)), s.Close()); err != nil {
		t.Fatal(err)
	}
	return root
}

func copyPrepared(t *testing.T, prepared string) (string, *Store) {
	t.Helper()
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS(prepared)); err != nil {
		t.Fatal(err)
	}
	s, err := OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	return root, s
}

// keepsAll checks that outsideText and every text the change was to replace can still be found.
func (c guardedChange) keepsAll(t *testing.T, s *Store, when string) {
	t.Helper()
	if len(filesHolding(t, s.root, outsideText)) == 0 {
		t.Errorf("%s: what the other program saved is gone", when)
	}
	records := recordsOf(t, s.db)
	for _, text := range c.loses {
		if len(filesHolding(t, s.root, text)) == 0 && !inRecords(records, []byte(text)) {
			t.Errorf("%s: %q is gone", when, text)
		}
	}
}

var gapDisks = map[string]gapDisk{
	"swap":                        {},
	"swap, saved in place":        {inPlace: true},
	"two renames":                 {noSwap: true},
	"two renames, saved in place": {noSwap: true, inPlace: true},
}

// Both versions are there after each change, and the Owner is told which one is in use and where the
// other one is.
func TestASaveInTheGapIsKeptAndTold(t *testing.T) {
	t.Parallel()
	for name, c := range gapChanges() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			prepared := prepareGap(t, c)
			for kind, disk := range gapDisks {
				if !disk.noSwap && runtime.GOOS == windowsOS {
					continue // it has no swap, so this is the same as without
				}
				for gap := 1; ; gap++ {
					root, s := copyPrepared(t, prepared)
					disk.t, disk.gap = t, gap
					d := disk
					s.files = &d
					err := c.change(t, s, filepath.Join(s.root, fernFolder))
					if d.saved == "" {
						if gap == 1 {
							t.Errorf("%s: the change replaces and deletes nothing", kind)
						}
						if err != nil {
							t.Errorf("%s: %v", kind, err)
						}
						if left := holdsLeft(t, root); len(left) > 0 {
							t.Errorf("%s: left %v", kind, left)
						}
						_ = s.Close()
						break
					}
					rel, _ := filepath.Rel(root, d.saved)
					when := kind + ", a save of " + filepath.ToSlash(rel)
					c.keepsAll(t, s, when)
					inUse, _ := os.ReadFile(d.saved)
					other := slices.ContainsFunc(filesHolding(t, root, outsideText), func(path string) bool {
						at, _ := filepath.Rel(s.root, path)
						return err != nil && strings.Contains(err.Error(), filepath.ToSlash(at))
					})
					switch {
					case err == nil:
						t.Errorf("%s: nobody was told", when)
					case string(inUse) != outsideText && !other:
						t.Errorf("%s: %v; that does not say where the other version is", when, err)
					case string(inUse) != outsideText && !Made(err):
						t.Errorf("%s: %v; but the change was made", when, err)
					case Made(err) && c.now != "" && len(filesHolding(t, root, c.now)) == 0:
						t.Errorf("%s: %v; but the change was not made", when, err)
					}
					if left := holdsLeft(t, root); len(left) > 0 {
						t.Errorf("%s: left %v", when, left)
					}
					_ = s.Close()
				}
			}
		})
	}
}

// A program that stops at any step leaves both versions where they can be found. The next opening
// puts a file back under a name that Rolecall had taken from it.
func TestAStopInTheGapLosesNeitherVersion(t *testing.T) {
	t.Parallel()
	for name, c := range gapChanges() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			prepared := prepareGap(t, c)
			for kind, disk := range gapDisks {
				if !disk.noSwap && runtime.GOOS == windowsOS {
					continue // it has no swap, so this is the same as without
				}
				if disk.inPlace {
					continue // the same steps
				}
				// A stop before the save is another test's: find the step it comes after.
				_, whole := copyPrepared(t, prepared)
				disk.t, disk.gap = t, 1
				sound := disk
				whole.files = &sound
				_ = c.change(t, whole, filepath.Join(whole.root, fernFolder))
				_ = whole.Close()
				for step := sound.savedAt + 1; ; step++ {
					root, s := copyPrepared(t, prepared)
					disk.stopAt = step
					d := disk
					s.files = &d
					func() {
						defer func() {
							if got := recover(); got != nil && got != any(errStopped) {
								panic(got)
							}
						}()
						_ = c.change(t, s, filepath.Join(s.root, fernFolder))
					}()
					c.keepsAll(t, s, kind)
					_ = s.Close()
					if !d.stopped {
						break
					}
					again, err := OpenWorkspace(root)
					if err != nil {
						t.Fatalf("%s, step %d: open again: %v", kind, step, err)
					}
					c.keepsAll(t, again, kind+", opened again")
					if left := holdsLeft(t, root); len(left) > 0 {
						t.Errorf("%s, step %d: opening left %v", kind, step, left)
					}
					if _, err := os.Lstat(d.saved); err != nil && c.now != "" && !c.partial && len(filesHolding(t, root, c.now)) == 0 {
						t.Errorf("%s, step %d: no version is in use: %v", kind, step, err)
					}
					_ = again.Close()
				}
			}
		})
	}
}

// When the disk does not confirm the change, what another program saved in the gap is what has the
// name again, as it was there last.
func TestARefusedChangePutsTheOutsideSaveBack(t *testing.T) {
	t.Parallel()
	for name, noSwap := range map[string]bool{"swap": false, "two renames": true} {
		t.Run(name, func(t *testing.T) {
			s, folder := sqliteFern(t)
			if err := writeResume("old resume")(t, s, folder); err != nil {
				t.Fatal(err)
			}
			s.files = &gapDisk{t: t, gap: 1, noSwap: noSwap, failFlush: true}
			err := writeResume("new resume")(t, s, folder)
			if !errors.Is(err, ErrNotDurable) {
				t.Errorf("WriteDocument = %v, want ErrNotDurable", err)
			}
			holdsText(t, filepath.Join(folder, resumeFile), outsideText)
			if left := holdsLeft(t, s.root); len(left) > 0 {
				t.Errorf("left %v", left)
			}
		})
	}
}

// Without a swap the name has no file for a moment. One that another program makes there then stays,
// and so does the one it had saved before.
func TestAFileMadeWhileTheNameIsFreeStays(t *testing.T) {
	t.Parallel()
	const latest = "saved once more"
	for name, c := range map[string]struct {
		change func(*testing.T, *Store, string) error
		gap    int // 1 for a save before that too
	}{
		"replace":                        {writeResume("new resume"), 0},
		"replace, saved before that too": {writeResume("new resume"), 1},
		"delete":                         {guardedChanges()["delete a Document"].change, 0},
		"delete, saved before that too":  {guardedChanges()["delete a Document"].change, 1},
	} {
		t.Run(name, func(t *testing.T) {
			s, folder := sqliteFern(t)
			if err := writeResume("old resume")(t, s, folder); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(folder, resumeFile)
			again := false
			s.files = &gapDisk{t: t, gap: c.gap, noSwap: true, taken: func(from string) {
				if !again {
					again = true
					saveOutside(t, from, latest, true)
				}
			}}
			err := c.change(t, s, folder)
			if err != nil && Made(err) || err == nil && !strings.HasPrefix(name, "delete") {
				t.Errorf("the change gave %v, want it refused", err)
			}
			holdsText(t, path, latest)
			if c.gap == 1 {
				kept := filesHolding(t, s.root, outsideText)
				if len(kept) != 1 || err == nil || !strings.Contains(err.Error(), fernFolder+"/"+previousDir+"/"+keptDir+"/"+filepath.Base(kept[0])) {
					t.Errorf("%v, and the first save is in %v", err, kept)
				}
			}
			if left := holdsLeft(t, s.root); len(left) > 0 {
				t.Errorf("left %v", left)
			}
		})
	}
}

// A new file never takes the place of one that another program has just made.
func TestANewFileReplacesNothing(t *testing.T) {
	t.Parallel()
	s, folder := sqliteFern(t)
	path := filepath.Join(folder, notesFile)
	if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
		t.Fatal(err)
	}
	s.files = &madeMeanwhile{t: t, path: path}
	if _, _, err := s.AddNote(folder, "1 Jan 2027", "a note", ""); !errors.Is(err, ErrNotesChanged) {
		t.Errorf("AddNote = %v, want ErrNotesChanged", err)
	}
	holdsText(t, path, outsideText)
}

// madeMeanwhile makes a file at path just before Rolecall does.
type madeMeanwhile struct {
	osFiles
	t    *testing.T
	path string
}

func (m *madeMeanwhile) RenameNew(from, to string) error {
	if to == m.path {
		saveOutside(m.t, to, outsideText, true)
	}
	return m.osFiles.RenameNew(from, to)
}

// On a disk without locks a hold may be another program's at work, so only an old one is settled.
func TestARecentHoldIsLeftWhereThereAreNoLocks(t *testing.T) {
	t.Parallel()
	s, folder := sqliteFern(t)
	dir := filepath.Join(folder, holdPrefix+"1")
	at := filepath.Join(dir, resumeFile)
	if err := errors.Join(os.Mkdir(dir, privateDirMode), os.WriteFile(at, []byte(outsideText), privateFileMode)); err != nil {
		t.Fatal(err)
	}
	s.lock.noLocks = true
	s.settleHolds(folder)
	holdsText(t, at, outsideText)
	old := time.Now().Add(-2 * strangersHold)
	if err := os.Chtimes(dir, old, old); err != nil {
		t.Fatal(err)
	}
	s.settleHolds(folder)
	holdsText(t, filepath.Join(folder, previousDir, keptDir, besideName(resumeFile, []byte(outsideText), 1)), outsideText)
	if left := holdsLeft(t, folder); len(left) > 0 {
		t.Errorf("left %v", left)
	}
}

// A link that another program puts there stays where it leads to the same file, and nothing is changed.
func TestALinkSavedInTheGapStays(t *testing.T) {
	t.Parallel()
	for name, noSwap := range map[string]bool{"swap": false, "two renames": true} {
		t.Run(name, func(t *testing.T) {
			s, folder := sqliteFern(t)
			if err := writeResume("old resume")(t, s, folder); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(folder, resumeFile)
			if err := os.WriteFile(filepath.Join(folder, "other.txt"), []byte("the target"), privateFileMode); err != nil {
				t.Fatal(err)
			}
			s.files = &linkedMeanwhile{path: path, noSwap: noSwap}
			err := writeResume("new resume")(t, s, folder)
			if errors.Is(err, errNoLinks) {
				t.Skip("this system makes no links")
			}
			if !errors.Is(err, ErrReplacedChanged) || Made(err) || !strings.Contains(err.Error(), "resume.md: is now a link") {
				t.Errorf("WriteDocument = %v, want it refused for the link", err)
			}
			if to, err := os.Readlink(path); err != nil || to != "other.txt" {
				t.Errorf("resume.md leads to %q, %v", to, err)
			}
			holdsText(t, path, "the target")
			if left := holdsLeft(t, s.root); len(left) > 0 {
				t.Errorf("left %v", left)
			}
		})
	}
}

var errNoLinks = errors.New("no links here")

type linkedMeanwhile struct {
	osFiles
	path         string
	done, noSwap bool
}

func (l *linkedMeanwhile) link() error {
	if l.done {
		return nil
	}
	l.done = true
	if err := errors.Join(os.Remove(l.path), os.Symlink("other.txt", l.path)); err != nil {
		return errNoLinks
	}
	return nil
}

func (l *linkedMeanwhile) Rename(from, to string) error {
	if from == l.path {
		if err := l.link(); err != nil {
			return err
		}
	}
	return l.osFiles.Rename(from, to)
}

func (l *linkedMeanwhile) Swap(a, b string) error {
	if l.noSwap {
		return errNoSwap
	}
	if err := l.link(); err != nil {
		return err
	}
	return l.osFiles.Swap(a, b)
}

// What the Owner reads.
func TestWhatTheOwnerReadsOfASaveInTheGap(t *testing.T) {
	t.Parallel()
	s, folder := sqliteFern(t)
	if err := os.WriteFile(filepath.Join(folder, notesFile), []byte("old notes"), privateFileMode); err != nil {
		t.Fatal(err)
	}
	s.files = &gapDisk{t: t, gap: 1}
	before, wrote, err := s.AddNote(folder, "1 Jan 2027", "a note", string(RevisionOf([]byte("old notes"))))
	// The start of what sha256sum gives of outsideText.
	const kept = fernFolder + "/.previous/kept/notes-1aacbe4435b3.md"
	const want = "done, but another program saved notes.md at the same moment, and both versions are kept. Its version is now " + kept +
		". In use now: notes.md, as Rolecall saved it"
	if err == nil || err.Error() != want {
		t.Errorf("AddNote says\n%v, want\n%s", err, want)
	}
	holdsText(t, filepath.Join(s.root, filepath.FromSlash(kept)), outsideText)

	// The note can be undone, and an Undo of what is gone from under it changes nothing.
	s.files = &gapDisk{t: t, gap: 1}
	if err := s.PutNotesBack(folder, Notes{}, wrote); !errors.Is(err, ErrNotesChanged) {
		t.Errorf("PutNotesBack = %v (%v), want ErrNotesChanged", err, before)
	}
	holdsText(t, filepath.Join(folder, notesFile), outsideText)
}

// A file that another program deletes in the gap is not made again.
func TestAFileDeletedInTheGapIsNotReplaced(t *testing.T) {
	t.Parallel()
	for name, noSwap := range map[string]bool{"swap": false, "two renames": true} {
		t.Run(name, func(t *testing.T) {
			s, folder := sqliteFern(t)
			if err := writeResume("old resume")(t, s, folder); err != nil {
				t.Fatal(err)
			}
			path := filepath.Join(folder, resumeFile)
			s.files = &deletedMeanwhile{path: path, noSwap: noSwap}
			if err := writeResume("new resume")(t, s, folder); !errors.Is(err, ErrReplacedChanged) {
				t.Errorf("WriteDocument = %v, want ErrReplacedChanged", err)
			}
			if _, err := os.Lstat(path); !errors.Is(err, fs.ErrNotExist) {
				t.Errorf("resume.md: %v, want none", err)
			}
			if left := holdsLeft(t, s.root); len(left) > 0 {
				t.Errorf("left %v", left)
			}
		})
	}
}

type deletedMeanwhile struct {
	osFiles
	path   string
	noSwap bool
}

func (d *deletedMeanwhile) Swap(a, b string) error {
	_ = os.Remove(d.path)
	if d.noSwap {
		return errNoSwap
	}
	return d.osFiles.Swap(a, b)
}

// A deletion the disk refuses, as Windows does while a viewer has the file open, is told as one that
// failed to delete the file the Owner knows: not as a rename, and not by the name in the hold.
func TestARefusedDeletionNamesTheFile(t *testing.T) {
	for _, step := range []string{"rename", "remove"} {
		t.Run(step, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "Old.pdf")
			if err := os.WriteFile(path, []byte("old"), privateFileMode); err != nil {
				t.Fatal(err)
			}
			s := &Store{root: filepath.Dir(path), files: refusesDeletion{step: step}}
			err := s.takeAway(path, "", holding([]byte("old")), nil)
			at, ok := errors.AsType[*os.PathError](err)
			if _, renamed := errors.AsType[*os.LinkError](err); !ok || renamed || at.Path != path || !errors.Is(err, fs.ErrPermission) {
				t.Fatalf("a refused deletion gave %#v", err)
			}
			if data, err := os.ReadFile(path); err != nil || string(data) != "old" {
				t.Fatalf("the file is now %q, %v", data, err)
			}
		})
	}
}

type refusesDeletion struct {
	osFiles
	step string
}

func (r refusesDeletion) Rename(from, to string) error {
	if r.step == "rename" {
		return &os.LinkError{Op: "rename", Old: from, New: to, Err: fs.ErrPermission}
	}
	return r.osFiles.Rename(from, to)
}

func (r refusesDeletion) Remove(path string) error {
	if r.step == "remove" && filepath.Base(path) == "Old.pdf" {
		return &os.PathError{Op: "remove", Path: path, Err: fs.ErrPermission}
	}
	return r.osFiles.Remove(path)
}

// changedAfter is a disk where another program changes the file at path just after Rolecall gave it
// that name.
type changedAfter struct {
	osFiles
	path      string
	then      func() error
	failFlush bool
	done      bool
}

func (c *changedAfter) after(to string, err error) error {
	if err != nil || to != c.path || c.done {
		return err
	}
	c.done = true
	return c.then()
}

func (c *changedAfter) Swap(a, b string) error      { return c.after(b, c.osFiles.Swap(a, b)) }
func (c *changedAfter) RenameNew(a, b string) error { return c.after(b, c.osFiles.RenameNew(a, b)) }

func (c *changedAfter) SyncDir(path string) error {
	if c.done && c.failFlush {
		return errDiskFailed
	}
	return c.osFiles.SyncDir(path)
}

// Another program can change the file between Rolecall's save and its last look. What Rolecall saved is
// then kept, and the answer does not say that it is in use.
func TestASaveJustAfterRolecallsIsTold(t *testing.T) {
	t.Parallel()
	const note = "## 1 Jan 2027\n\na note\n"
	for name, c := range map[string]struct {
		old             string
		gone, failFlush bool
	}{
		"a new file":                           {},
		"in place of an old one":               {old: "old notes\n"},
		"deleted":                              {old: "old notes\n", gone: true},
		"the disk confirms nothing":            {old: "old notes\n", failFlush: true},
		"a new file, and nothing is confirmed": {failFlush: true},
	} {
		t.Run(name, func(t *testing.T) {
			s, folder := sqliteFern(t)
			path := filepath.Join(folder, notesFile)
			was, want := "", note
			if err := os.Remove(path); err != nil && !errors.Is(err, fs.ErrNotExist) {
				t.Fatal(err)
			}
			if c.old != "" {
				if err := os.WriteFile(path, []byte(c.old), privateFileMode); err != nil {
					t.Fatal(err)
				}
				was, want = string(RevisionOf([]byte(c.old))), c.old+"\n"+note
			}
			s.files = &changedAfter{path: path, failFlush: c.failFlush, then: func() error {
				if c.gone {
					return os.Remove(path)
				}
				return os.WriteFile(path, []byte(outsideText), privateFileMode)
			}}
			_, _, err := s.AddNote(folder, "1 Jan 2027", "a note", was)
			if !c.gone {
				holdsText(t, path, outsideText)
			}
			kept := fernFolder + "/.previous/kept/" + besideName(notesFile, []byte(want), 1)
			holdsText(t, filepath.Join(s.root, filepath.FromSlash(kept)), want)
			told := "another program changed notes.md just after Rolecall saved it, so it is not Rolecall's version. What Rolecall saved is now " + kept
			if err == nil || !Made(err) || !strings.Contains(err.Error(), told) || strings.Contains(err.Error(), "In use now") {
				t.Errorf("AddNote = %v, want it to say %q", err, told)
			}
		})
	}
}

// An attached file that is changed at once is another program's, so it is not given to an Undo.
func TestAnAttachmentChangedAtOnceIsNotRolecalls(t *testing.T) {
	t.Parallel()
	s, folder := sqliteFern(t)
	slot, err := ApplicationSlot(folder, AttachedResume)
	if err != nil {
		t.Fatal(err)
	}
	was, err := s.Attached(slot)
	if err != nil {
		t.Fatal(err)
	}
	u, err := ReadUpload("Mine.pdf", strings.NewReader("my file"))
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(folder, attachedDir, AttachedResume, "Mine.pdf")
	s.files = &changedAfter{path: path, then: func() error { return os.WriteFile(path, []byte(outsideText), privateFileMode) }}
	_, now, err := s.Attach(slot, u, was.Version())
	if now != nil || err == nil || Made(err) || !strings.Contains(err.Error(), "attached/resume/.previous/kept/Mine-") {
		t.Errorf("Attach = %v, %v; want it not made, and where the file is", now, err)
	}
	holdsText(t, path, outsideText)
	if len(filesHolding(t, folder, "my file")) != 1 {
		t.Error("the file to attach is gone")
	}
}

// A rebuild expects the PDF it made a copy of, and not what another program saves after that.
func TestARebuildExpectsThePDFItCopied(t *testing.T) {
	t.Parallel()
	s, _ := sqliteFern(t)
	path, err := s.PublishCVPDF("general", "CV.pdf", []byte("first build"))
	if err != nil {
		t.Fatal(err)
	}
	s.files = &savedAfterCopy{path: path}
	if _, err := s.PublishCVPDF("general", "CV.pdf", []byte("second build")); !errors.Is(err, ErrReplacedChanged) {
		t.Errorf("PublishCVPDF = %v, want ErrReplacedChanged", err)
	}
	holdsText(t, path, outsideText)
}

// savedAfterCopy saves the file at path in place once Rolecall has a copy of it.
type savedAfterCopy struct {
	osFiles
	path string
}

func (d *savedAfterCopy) Rename(from, to string) error {
	err := d.osFiles.Rename(from, to)
	if err == nil && filepath.Base(filepath.Dir(to)) == previousDir {
		err = os.WriteFile(d.path, []byte(outsideText), privateFileMode)
	}
	return err
}

// A new Application takes the place of no file that another program makes in its folder, and one that
// could not be made leaves that file.
func TestANewApplicationReplacesNothing(t *testing.T) {
	t.Parallel()
	for _, name := range []string{jdFile, notesFile} {
		t.Run(name, func(t *testing.T) {
			s, _ := sqliteFern(t)
			disk := &savedBefore{name: name}
			s.files = disk
			fields := CreateFields{Title: "Baker", Company: "Example Bakery", Track: "SWE"}
			folder, err := s.ImportApplication(fields, StatusLead, time.Time{}, "imported notes", time.Date(2027, 1, 2, 0, 0, 0, 0, time.UTC))
			if disk.path == "" {
				t.Fatal("the file was never made")
			}
			holdsText(t, disk.path, outsideText)
			rel := s.shownPath(filepath.Dir(disk.path))
			if folder != "" || !errors.Is(err, fs.ErrExist) || !strings.Contains(err.Error(), rel+" is not empty") {
				t.Errorf("ImportApplication = %q, %v; want it refused, with the folder that is left", folder, err)
			}
			if entries, err := os.ReadDir(filepath.Dir(disk.path)); err != nil || len(entries) != 1 {
				t.Errorf("the folder has %v, %v; want only the other program's file", entries, err)
			}
		})
	}
}

// savedBefore makes a file called name just before Rolecall gives one that name.
type savedBefore struct {
	osFiles
	name, path string
}

func (d *savedBefore) save(to string) error {
	if filepath.Base(to) != d.name || d.path != "" || inHold(to) {
		return nil
	}
	d.path = to
	return os.WriteFile(to, []byte(outsideText), privateFileMode)
}

func (d *savedBefore) Rename(from, to string) error {
	return errors.Join(d.save(to), d.osFiles.Rename(from, to))
}

func (d *savedBefore) RenameNew(from, to string) error {
	if err := d.save(to); err != nil {
		return err
	}
	return d.osFiles.RenameNew(from, to)
}

// A CV can have any name, but none takes the place of a version that was kept in a conflict.
func TestNoCVTakesTheNameOfAKeptVersion(t *testing.T) {
	t.Parallel()
	s, _ := sqliteFern(t)
	write := func(name, text string) error {
		_, err := s.KeepingPrevious(nil).WriteCV(name, []byte(text), true)
		return err
	}
	if err := write("general", "old CV"); err != nil {
		t.Fatal(err)
	}
	s.files = &gapDisk{t: t, gap: 1}
	if err := write("general", "new CV"); err == nil || !Made(err) {
		t.Fatalf("WriteCV = %v, want it made with a warning", err)
	}
	s.files = nil
	kept := filesHolding(t, s.root, outsideText)
	if len(kept) != 1 {
		t.Fatalf("the other version is in %v", kept)
	}
	twin := strings.TrimSuffix(filepath.Base(kept[0]), documentExt)
	// The Owner's own text, as a copy of this program's would not be made.
	path := filepath.Join(s.root, cvDir, twin+documentExt)
	if err := errors.Join(os.WriteFile(path, []byte("another CV"), privateFileMode), write(twin, "another CV, again")); err != nil {
		t.Fatal(err)
	}
	holdsText(t, kept[0], outsideText)
}
