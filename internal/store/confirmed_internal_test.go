package store

import (
	"bytes"
	"cmp"
	"database/sql"
	"encoding/base64"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// These tests hold the store to one rule: before a file of the Owner's is replaced or deleted, a
// confirmed copy of what it holds is where the Owner can get it back. Each change runs again and
// again on a copy of one Workspace, and the disk fails at the next step every time. watchedDisk
// checks the rule itself, at the moment a file goes.

var errDiskFailed = errors.New("injected disk failure")

// watchedDisk is a disk that forgets, as a power cut would make it, every name that no folder
// flush has confirmed. It fails when it is told to.
type watchedDisk struct {
	t    *testing.T
	root string
	db   *sql.DB // a connection of its own, which sees only what was committed
	// failAt is the step that fails, counted from 1. With lasting, so does every later one.
	failAt  int
	lasting bool
	// noFlush is a disk with no way to flush a folder.
	noFlush bool

	step       int
	failed     []string
	changed    map[string]bool // folders with a name that is not confirmed
	unflushed  map[string]bool // files whose contents are not confirmed
	records    string          // what the database held when its folder was last flushed
	placed     map[string]bool // files this change itself put where they are
	violations []string
}

func (w *watchedDisk) next(op, path string) error {
	w.step++
	if w.failAt == 0 || w.step < w.failAt || w.step > w.failAt && !w.lasting {
		return nil
	}
	rel, _ := filepath.Rel(w.root, path)
	w.failed = append(w.failed, op+" "+rel)
	return &os.PathError{Op: op, Path: path, Err: errDiskFailed}
}

type watchedFile struct {
	*os.File
	disk *watchedDisk
}

func (f watchedFile) Write(data []byte) (int, error) {
	if err := f.disk.next("write", f.Name()); err != nil {
		n, _ := f.File.Write(data[:len(data)/2])
		return n, err
	}
	return f.File.Write(data)
}

func (f watchedFile) Sync() error {
	if err := f.disk.next("sync", f.Name()); err != nil {
		return err
	}
	delete(f.disk.unflushed, f.Name())
	return nil
}

func (w *watchedDisk) CreateTemp(dir, pattern string) (AtomicFile, error) {
	if err := w.next("create", dir); err != nil {
		return nil, err
	}
	f, err := os.CreateTemp(dir, pattern)
	if err != nil {
		return nil, err
	}
	w.unflushed[f.Name()] = true
	return watchedFile{f, w}, nil
}

func (w *watchedDisk) Rename(from, to string) error {
	if err := w.next("rename", to); err != nil {
		return err
	}
	w.goes(to, from)
	if w.unflushed[from] {
		w.violations = append(w.violations, "published before its contents were flushed: "+to)
	}
	w.changed[filepath.Dir(to)] = true
	w.placed[to] = true
	return os.Rename(from, to)
}

func (w *watchedDisk) Remove(path string) error {
	if err := w.next("remove", path); err != nil {
		return err
	}
	w.goes(path, "")
	return os.Remove(path)
}

func (w *watchedDisk) Mkdir(path string, mode os.FileMode) error {
	if err := w.next("mkdir", path); err != nil {
		return err
	}
	w.changed[filepath.Dir(path)] = true
	return os.Mkdir(path, mode)
}

func (w *watchedDisk) MkdirAll(path string, mode os.FileMode) error {
	if err := w.next("mkdir", path); err != nil {
		return err
	}
	for dir := path; dir != w.root && dir != filepath.Dir(dir); dir = filepath.Dir(dir) {
		if _, err := os.Lstat(dir); err != nil {
			w.changed[filepath.Dir(dir)] = true
		}
	}
	return os.MkdirAll(path, mode)
}

func (w *watchedDisk) RemoveAll(path string) error {
	if err := w.next("remove", path); err != nil {
		return err
	}
	return os.RemoveAll(path)
}

func (w *watchedDisk) SyncDir(path string) error {
	if err := w.next("flush", path); err != nil {
		return err
	}
	delete(w.changed, path)
	if path == w.root {
		w.records = recordsOf(w.t, w.db)
	}
	if w.noFlush {
		return &os.PathError{Op: "sync", Path: path, Err: errors.ErrUnsupported}
	}
	return nil
}

// recordsOf is what the database keeps of the Owner's files: deleted items and
// the digest of each version of a Document.
func recordsOf(t *testing.T, db *sql.DB) string {
	t.Helper()
	var all strings.Builder
	for _, query := range []string{
		"SELECT CAST(snapshot AS TEXT) FROM deleted_items",
		"SELECT hex(digest) FROM document_versions WHERE digest IS NOT NULL",
	} {
		rows, err := db.Query(query)
		if err != nil {
			t.Fatalf("%s: %v", query, err)
		}
		for rows.Next() {
			var text string
			if err := rows.Scan(&text); err != nil {
				t.Fatal(err)
			}
			all.WriteString(text + "\n")
		}
		if err := errors.Join(rows.Err(), rows.Close()); err != nil {
			t.Fatal(err)
		}
	}
	return all.String()
}

func inRecords(records string, data []byte) bool {
	return strings.Contains(records, `"`+base64.StdEncoding.EncodeToString(data)+`"`) || strings.Contains(records, hexOf(data))
}

func hexOf(data []byte) string {
	const digits = "0123456789ABCDEF"
	out := make([]byte, 0, len(data)*2)
	for _, b := range data {
		out = append(out, digits[b>>4], digits[b&0xf])
	}
	return string(out)
}

// goes checks the rule for the file at path, which is about to be deleted, or replaced by the one
// at next.
func (w *watchedDisk) goes(path, next string) {
	if strings.HasPrefix(filepath.Base(path), ".meta-") {
		return // Rolecall's own temporary file
	}
	if w.placed[path] {
		return // what a change that is refused had put there, not what the Owner had
	}
	data, err := os.ReadFile(path)
	if err != nil || len(data) == 0 {
		return
	}
	if next != "" {
		if now, err := os.ReadFile(next); err == nil && bytes.Contains(now, data) {
			return // nothing of it goes
		}
	}
	if w.confirmedCopy(path, data) {
		return
	}
	rel, _ := filepath.Rel(w.root, path)
	w.violations = append(w.violations, "no confirmed copy of "+rel+" when it went")
}

// confirmedCopy reports whether the disk would still have data after a power cut, without path.
func (w *watchedDisk) confirmedCopy(path string, data []byte) bool {
	if inRecords(w.records, data) {
		return true
	}
	for name, held := range filesUnder(w.t, w.root) {
		if name == path || !bytes.Equal(held, data) || strings.HasPrefix(filepath.Base(name), ".meta-") || w.unflushed[name] {
			continue
		}
		if strings.Contains(name, versionsDir) && !strings.Contains(w.records, hexOf(sumDocument(data))) {
			continue // a snapshot that the history does not list
		}
		if w.confirmed(name) {
			return true
		}
	}
	return false
}

// confirmed reports whether every folder that leads to path was flushed since it changed.
func (w *watchedDisk) confirmed(path string) bool {
	for dir := filepath.Dir(path); ; dir = filepath.Dir(dir) {
		if w.changed[dir] {
			return false
		}
		if dir == w.root || dir == filepath.Dir(dir) {
			return true
		}
	}
}

// filesUnder is every regular file in root but the database, by its path.
func filesUnder(t *testing.T, root string) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() || strings.HasPrefix(d.Name(), databaseName) || d.Name() == lockFile {
			return err
		}
		files[path], err = os.ReadFile(path)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// ownersFiles are the files the Owner sees, without the copies Rolecall keeps.
func ownersFiles(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	for path, data := range filesUnder(t, root) {
		rel, _ := filepath.Rel(root, path)
		if rel = filepath.ToSlash(rel); !strings.HasPrefix(rel, versionsDir) && !strings.Contains(rel, previousDir+"/") {
			files[rel] = string(data)
		}
	}
	return files
}

// A guardedChange is one change that replaces or deletes a file of the Owner's.
type guardedChange struct {
	prepare func(t *testing.T, s *Store, folder string) error
	change  func(t *testing.T, s *Store, folder string) error
	// loses are the texts that go from where they were.
	loses []string
	// partial is a change of several files, of which a failure may leave some done.
	partial bool
}

func testPDF(text string) []byte { return []byte("%PDF-1.4\n" + text + "\n%%EOF\n") }

func heldIn(t *testing.T, s *Store, slot Slot) string {
	t.Helper()
	held, err := s.Attached(slot)
	if err != nil {
		t.Fatal(err)
	}
	return held.Version()
}

func slotForResume(t *testing.T, folder string) Slot {
	t.Helper()
	slot, err := ApplicationSlot(folder, AttachedResume)
	if err != nil {
		t.Fatal(err)
	}
	return slot
}

func textUpload(t *testing.T, name, text string) Upload {
	t.Helper()
	u, err := ReadUpload(name, strings.NewReader(text))
	if err != nil {
		t.Fatal(err)
	}
	return u
}

func attachTo(slot func(*testing.T, string) Slot, name, text string) func(*testing.T, *Store, string) error {
	return func(t *testing.T, s *Store, folder string) error {
		t.Helper()
		in := slot(t, folder)
		_, _, err := s.Attach(in, textUpload(t, name, text), heldIn(t, s, in))
		return err
	}
}

func inOrder(steps ...func(*testing.T, *Store, string) error) func(*testing.T, *Store, string) error {
	return func(t *testing.T, s *Store, folder string) error {
		t.Helper()
		for _, step := range steps {
			if err := step(t, s, folder); err != nil {
				return err
			}
		}
		return nil
	}
}

func writeResume(text string) func(*testing.T, *Store, string) error {
	return func(_ *testing.T, s *Store, folder string) error {
		return s.WriteDocument(folder, resumeFile, []byte(text))
	}
}

func clientWritesResume(text string) func(*testing.T, *Store, string) error {
	return func(_ *testing.T, s *Store, folder string) error {
		return s.KeepingPrevious(func(string) {}).WriteDocument(folder, resumeFile, []byte(text))
	}
}

func writeCVText(text string) func(*testing.T, *Store, string) error {
	return func(_ *testing.T, s *Store, _ string) error {
		_, err := s.WriteCV("general", []byte(text), true)
		return err
	}
}

func clientWritesCV(text string) func(*testing.T, *Store, string) error {
	return func(_ *testing.T, s *Store, _ string) error {
		_, err := s.KeepingPrevious(func(string) {}).WriteCV("general", []byte(text), true)
		return err
	}
}

func buildCV(name, text string) func(*testing.T, *Store, string) error {
	return func(_ *testing.T, s *Store, _ string) error {
		_, err := s.PublishCVPDF("general", name, testPDF(text))
		return err
	}
}

func deleteCV(text string) func(*testing.T, *Store, string) error {
	return func(_ *testing.T, s *Store, _ string) error {
		_, err := s.DeleteCV("general", RevisionOf([]byte(text)))
		return err
	}
}

// restoreNewest restores the item deleted last, over what is there now.
func restoreNewest(was string) func(*testing.T, *Store, string) error {
	return func(t *testing.T, s *Store, _ string) error {
		t.Helper()
		items, err := s.DeletedItems()
		if err != nil {
			return err
		}
		if len(items) == 0 {
			t.Fatal("no deleted item")
		}
		newest := slices.MaxFunc(items, func(a, b DeletedItem) int { return cmp.Compare(a.ID, b.ID) })
		_, err = s.RestoreDeleted(newest.ID, was)
		return err
	}
}

func restoreVersionHolding(name, text string) func(*testing.T, *Store, string) error {
	return func(t *testing.T, s *Store, folder string) error {
		t.Helper()
		versions, err := s.DocumentHistory(folder, name)
		if err != nil {
			return err
		}
		for _, v := range versions {
			if data, err := s.ReadDocumentVersion(folder, name, v.ID); err == nil && string(data) == text {
				return s.RestoreDocument(folder, name, v.ID, versions[0].ID)
			}
		}
		t.Fatalf("no version of %s holds %q", name, text)
		return nil
	}
}

func slotForCV(*testing.T, string) Slot { return CVSlot() }

func guardedChanges() map[string]guardedChange {
	return map[string]guardedChange{
		"attach over another name": {
			prepare: attachTo(slotForResume, "Old.pdf", "old file"),
			change:  attachTo(slotForResume, "New.pdf", "new file"),
			loses:   []string{"old file"},
		},
		"attach over the same name": {
			prepare: attachTo(slotForResume, "Same.pdf", "old file"),
			change:  attachTo(slotForResume, "Same.pdf", "new file"),
			loses:   []string{"old file"},
		},
		"attach over two files": {
			prepare: func(t *testing.T, s *Store, folder string) error {
				if err := attachTo(slotForResume, "New.pdf", "newer file")(t, s, folder); err != nil {
					return err
				}
				older := filepath.Join(folder, attachedDir, AttachedResume, "Older.pdf")
				return errors.Join(os.WriteFile(older, []byte("older file"), privateFileMode), os.Chtimes(older, time.Unix(1, 0), time.Unix(1, 0)))
			},
			change:  attachTo(slotForResume, "New.pdf", "newest file"),
			loses:   []string{"newer file", "older file"},
			partial: true,
		},
		"undo of an attached file": {
			prepare: inOrder(attachTo(slotForResume, "Same.pdf", "old file"), attachTo(slotForResume, "Same.pdf", "new file")),
			change:  restoreVersionHolding(attachmentHistoryName(AttachedResume), "old file"),
			loses:   []string{"new file"},
		},
		"remove an attached file": {
			prepare: attachTo(slotForResume, "Old.pdf", "old file"),
			change: func(t *testing.T, s *Store, folder string) error {
				slot := slotForResume(t, folder)
				_, err := s.RemoveAttached(slot, heldIn(t, s, slot))
				return err
			},
			loses: []string{"old file"},
		},
		"attach a general CV over another name": {
			prepare: attachTo(slotForCV, "Old.pdf", "old CV file"),
			change:  attachTo(slotForCV, "New.pdf", "new CV file"),
			loses:   []string{"old CV file"},
		},
		"attach a general CV over the same name": {
			prepare: attachTo(slotForCV, "Same.pdf", "old CV file"),
			change:  attachTo(slotForCV, "Same.pdf", "new CV file"),
			loses:   []string{"old CV file"},
		},
		"remove the general CV": {
			prepare: attachTo(slotForCV, "Old.pdf", "old CV file"),
			change: func(t *testing.T, s *Store, _ string) error {
				_, err := s.RemoveAttached(CVSlot(), heldIn(t, s, CVSlot()))
				return err
			},
			loses: []string{"old CV file"},
		},
		"client attaches a general CV": {
			prepare: attachTo(slotForCV, "Same.pdf", "old CV file"),
			change: func(t *testing.T, s *Store, _ string) error {
				_, _, err := s.AttachCVFile(textUpload(t, "Same.pdf", "new CV file"), heldIn(t, s, CVSlot()))
				return err
			},
			loses: []string{"old CV file"},
		},
		"client removes the general CV": {
			prepare: attachTo(slotForCV, "Old.pdf", "old CV file"),
			change: func(t *testing.T, s *Store, _ string) error {
				_, err := s.RemoveCVFile(heldIn(t, s, CVSlot()))
				return err
			},
			loses: []string{"old CV file"},
		},
		"build a CV under another name": {
			prepare: buildCV("Old.pdf", "old build"),
			change:  buildCV("New.pdf", "new build"),
			loses:   []string{string(testPDF("old build"))},
		},
		"build a CV under the same name": {
			prepare: buildCV("Same.pdf", "old build"),
			change:  buildCV("Same.pdf", "new build"),
			loses:   []string{string(testPDF("old build"))},
		},
		"build a Document": {
			prepare: func(_ *testing.T, s *Store, folder string) error {
				_, err := s.PublishPDF(folder, "Resume.pdf", testPDF("old build"))
				return err
			},
			change: func(_ *testing.T, s *Store, folder string) error {
				_, err := s.PublishPDF(folder, "Resume.pdf", testPDF("new build"))
				return err
			},
			loses: []string{string(testPDF("old build"))},
		},
		"write a Document": {
			prepare: writeResume("old resume"),
			change:  writeResume("new resume"),
			loses:   []string{"old resume"},
		},
		"write a Document an Editor changed": {
			prepare: func(t *testing.T, s *Store, folder string) error {
				return errors.Join(writeResume("first resume")(t, s, folder), os.WriteFile(filepath.Join(folder, resumeFile), []byte("edited resume"), privateFileMode))
			},
			change: writeResume("new resume"),
			loses:  []string{"edited resume"},
		},
		"write back an earlier text": {
			prepare: inOrder(writeResume("old resume"), writeResume("new resume")),
			change:  writeResume("old resume"),
			loses:   []string{"new resume"},
		},
		"client writes a Document": {
			prepare: inOrder(clientWritesResume("first resume"), writeResume("second resume"), clientWritesResume("third resume"), writeResume("fourth resume")),
			change:  clientWritesResume("fifth resume"),
			loses:   []string{"fourth resume"},
		},
		"client writes over a copy the history lacks": {
			prepare: func(t *testing.T, s *Store, folder string) error {
				kept := filepath.Join(folder, previousDir)
				return errors.Join(writeResume("old resume")(t, s, folder), os.MkdirAll(kept, privateDirMode),
					os.WriteFile(filepath.Join(kept, resumeFile), []byte("much older resume"), privateFileMode))
			},
			change: clientWritesResume("new resume"),
			loses:  []string{"old resume", "much older resume"},
		},
		"delete a Document": {
			prepare: writeResume("old resume"),
			change: func(_ *testing.T, s *Store, folder string) error {
				versions, err := s.DocumentHistory(folder, resumeFile)
				if err != nil {
					return err
				}
				return s.DeleteDocument(folder, resumeFile, versions[0].ID)
			},
			loses: []string{"old resume"},
		},
		"restore a Document": {
			prepare: inOrder(writeResume("old resume"), writeResume("new resume")),
			change:  restoreVersionHolding(resumeFile, "old resume"),
			loses:   []string{"new resume"},
		},
		"write a CV": {
			prepare: writeCVText("old CV"),
			change:  writeCVText("new CV"),
			loses:   []string{"old CV"},
		},
		"client writes a CV": {
			prepare: inOrder(writeCVText("first CV"), clientWritesCV("second CV"), writeCVText("third CV")),
			change:  clientWritesCV("fourth CV"),
			loses:   []string{"first CV", "third CV"},
		},
		"delete a CV": {
			prepare: inOrder(writeCVText("old CV"), buildCV("Old.pdf", "old build")),
			change:  deleteCV("old CV"),
			loses:   []string{"old CV", string(testPDF("old build"))},
			partial: true,
		},
		"restore a deleted CV": {
			prepare: inOrder(writeCVText("old CV"), buildCV("Old.pdf", "old build"), deleteCV("old CV")),
			change:  restoreNewest(""),
			loses:   []string{"old CV", string(testPDF("old build"))},
			partial: true,
		},
		"restore a deleted CV over another": {
			prepare: inOrder(writeCVText("old CV"), deleteCV("old CV"), writeCVText("new CV")),
			change:  restoreNewest(string(RevisionOf([]byte("new CV")))),
			loses:   []string{"old CV", "new CV"},
		},
		"write notes": {
			prepare: func(_ *testing.T, s *Store, folder string) error {
				return os.WriteFile(filepath.Join(folder, notesFile), []byte("old notes"), privateFileMode)
			},
			change: func(_ *testing.T, s *Store, folder string) error {
				_, _, err := s.EditNotes(folder, []byte("new notes"), string(RevisionOf([]byte("old notes"))), "why")
				return err
			},
			loses: []string{"old notes"},
		},
		"undo a note": {
			prepare: func(_ *testing.T, _ *Store, folder string) error {
				return os.WriteFile(filepath.Join(folder, notesFile), []byte("old notes with a note"), privateFileMode)
			},
			change: func(t *testing.T, s *Store, folder string) error {
				before := Notes{data: []byte("old notes"), has: true}
				return s.PutNotesBack(folder, before, string(RevisionOf([]byte("old notes with a note"))))
			},
			loses: []string{"old notes with a note"},
		},
		"undo a job ad": {
			prepare: func(_ *testing.T, s *Store, folder string) error {
				return s.WriteDocument(folder, jdFile, []byte("new ad"))
			},
			change: func(t *testing.T, s *Store, folder string) error {
				after, err := s.ReadEditFiles(folder, true)
				if err != nil {
					return err
				}
				before := after
				before.JD = FileBytes{data: []byte("old ad"), has: true}
				return s.PutEditBack(folder, before, after)
			},
			loses: []string{"new ad"},
		},
	}
}

func openWatched(t *testing.T, root string) (*Store, *watchedDisk) {
	t.Helper()
	s, err := OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	db, err := sql.Open("sqlite", DatabaseURL(filepath.ToSlash(filepath.Join(s.root, databaseName)), "mode=ro&_pragma=busy_timeout(5000)"))
	if err != nil {
		t.Fatal(err)
	}
	disk := &watchedDisk{t: t, root: s.root, db: db, changed: map[string]bool{}, unflushed: map[string]bool{}, placed: map[string]bool{}}
	// records stays empty: a crash may have come before anything was confirmed.
	s.files = disk
	return s, disk
}

func (w *watchedDisk) close(s *Store) {
	w.t.Helper()
	if err := errors.Join(w.db.Close(), s.Close()); err != nil {
		w.t.Error(err)
	}
}

// keeps reports whether the Owner can still get text back: from a file, or from the records.
func (w *watchedDisk) keeps(text string) bool {
	w.t.Helper()
	for path, data := range filesUnder(w.t, w.root) {
		if string(data) == text && !strings.HasPrefix(filepath.Base(path), ".meta-") {
			return true
		}
	}
	return inRecords(recordsOf(w.t, w.db), []byte(text))
}

const fernFolder = "jobs/SWE/fern"

// Whatever step fails, once or for good, no file goes without a confirmed copy, and the Owner is
// told what is in use.
func TestAFailedDiskNeverCostsTheOwnersOnlyCopy(t *testing.T) {
	t.Parallel()
	for name, c := range guardedChanges() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			prepared := copyRestartImported(t)
			s, err := OpenWorkspace(prepared)
			if err != nil {
				t.Fatal(err)
			}
			if err := errors.Join(c.prepare(t, s, filepath.Join(s.root, fernFolder)), s.Close()); err != nil {
				t.Fatal(err)
			}
			for _, lasting := range []bool{false, true} {
				const tooMany = 400
				for at := 1; ; at++ {
					if at > tooMany {
						t.Fatal("the change never ends")
					}
					if !c.failsAt(t, prepared, at, lasting) {
						if at == 1 {
							t.Error("the change never used the disk")
						}
						break
					}
				}
			}
		})
	}
}

// failsAt makes the change with the disk failing at one step, and reports whether it got there.
func (c guardedChange) failsAt(t *testing.T, prepared string, at int, lasting bool) bool {
	t.Helper()
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS(prepared)); err != nil {
		t.Fatal(err)
	}
	s, disk := openWatched(t, root)
	defer disk.close(s)
	folder := filepath.Join(s.root, fernFolder)
	before := ownersFiles(t, s.root)
	disk.failAt, disk.lasting = at, lasting
	err := c.change(t, s, folder)
	where := strings.Join(disk.failed, ", ")
	complain := func(format string, args ...any) {
		t.Helper()
		t.Errorf("step %d (%s): "+format, append([]any{at, where}, args...)...)
	}
	for _, violation := range disk.violations {
		complain("%s", violation)
	}
	for _, text := range c.loses {
		if !disk.keeps(text) {
			complain("%q is gone; the change gave %v", text, err)
		}
	}
	if err == nil {
		for path := range disk.placed {
			if _, gone := os.Lstat(path); gone == nil && !disk.confirmed(path) {
				complain("the change reported success, but the disk did not confirm %s", path)
			}
		}
	}
	if len(disk.failed) == 0 {
		if err != nil {
			complain("the change failed on a sound disk: %v", err)
		}
		return false
	}
	after := ownersFiles(t, s.root)
	for name := range after {
		if strings.Contains(name, ".meta-") && !lasting {
			complain("%s was left behind", name)
			delete(after, name)
		}
	}
	unfinishedChange, told := errors.AsType[*UnfinishedError](err)
	switch {
	case told:
		// The change is in place. It says so, and which file is used.
		if unfinishedChange.InUse == "" || !slices.ContainsFunc(slices.Collect(maps.Keys(after)), func(name string) bool {
			return strings.HasSuffix(name, "/"+unfinishedChange.InUse)
		}) {
			complain("%v; the files are %v", err, slices.Sorted(maps.Keys(after)))
		}
	case err != nil:
		if !c.partial {
			for name, text := range before {
				if after[name] != text {
					complain("%s holds %q, not %q, after %v", name, after[name], text, err)
				}
			}
		}
	}
	if !lasting {
		return true
	}
	// On a disk that is sound again the Owner's text is still there, and nothing stands in the way
	// of a next change.
	disk.failAt = 0
	disk.violations = nil
	clear(disk.placed)
	if _, _, err := s.Attach(slotForResume(t, folder), textUpload(t, "Later.pdf", "later file"), heldIn(t, s, slotForResume(t, folder))); err != nil {
		complain("a later change: %v", err)
	}
	if err := s.WriteDocument(folder, resumeFile, []byte("later resume")); err != nil {
		complain("a later save: %v", err)
	}
	for _, violation := range disk.violations {
		complain("a later change: %s", violation)
	}
	for _, text := range c.loses {
		if !disk.keeps(text) {
			complain("%q is gone after a later change", text)
		}
	}
	return true
}

// A disk that has no way to flush a folder is no disk that failed: every change goes through, by
// the same steps.
func TestADiskThatCannotConfirmStillSaves(t *testing.T) {
	t.Parallel()
	for name, c := range guardedChanges() {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s, disk := openWatched(t, copyRestartImported(t))
			defer disk.close(s)
			folder := filepath.Join(s.root, fernFolder)
			disk.noFlush = true
			if err := c.prepare(t, s, folder); err != nil {
				t.Fatal(err)
			}
			disk.violations = nil
			clear(disk.placed)
			if err := c.change(t, s, folder); err != nil {
				t.Error(err)
			}
			for _, violation := range disk.violations {
				t.Error(violation)
			}
			for _, text := range c.loses {
				if !disk.keeps(text) {
					t.Errorf("%q is gone", text)
				}
			}
		})
	}
}
