package store

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// A move to Applied and its Undo change a folder and the database, and Rolecall can stop between
// the two (#675). Each renames whole folders first and commits last, and application_sent_files
// has the digest of every sent file, so a stop leaves recorded files in a folder with another
// name. repairSent puts that right, going by the digests alone: never by a Status or a time. What
// they do not prove it leaves as it is, for the Owner to look at. No sent copy is ever deleted.
// The caller of everything here has the Workspace lock.

const (
	// sentUndonePrefix starts the name of a sent/ whose move was undone.
	sentUndonePrefix = "sent.undone-"
	// sentEarlierPrefix starts the name of one that a newer sent/ took the place of.
	sentEarlierPrefix = "sent.earlier-"
	// sentUnfinishedPrefix starts the name of one made by a move that did not finish.
	sentUnfinishedPrefix = "sent.unfinished-"
)

// ErrSentChanged refuses an Undo whose sent copy is not the one its move left.
var ErrSentChanged = errors.New("the copy of what was sent changed since the move, so it was not undone")

// sentRecord is an Application's sent copies as the database has them: for each folder that
// holds one, the digest of each file by its slash path there.
type sentRecord struct {
	id      int64
	folder  string // relative to the Workspace, with slashes
	digests map[string]map[string][]byte
}

// sentRecords reads the sentRecord of the Application in folder, a path as the database has it, or
// of every one when it is "". Every version of the database can be read.
func sentRecords(db *sql.DB, folder string) ([]*sentRecord, error) {
	rows, err := db.Query(`SELECT a.id,a.folder,COALESCE(f.path,''),f.digest
 FROM applications a LEFT JOIN application_sent_files f ON f.application_id=a.id
 WHERE ?='' OR a.folder=? ORDER BY a.id,f.path`, folder, folder)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var records []*sentRecord
	for rows.Next() {
		var id int64
		var in, file string
		var digest []byte
		if err := rows.Scan(&id, &in, &file, &digest); err != nil {
			return nil, err
		}
		if len(records) == 0 || records[len(records)-1].id != id {
			records = append(records, &sentRecord{id: id, folder: in, digests: map[string]map[string][]byte{}})
		}
		r := records[len(records)-1]
		rel, ok := strings.CutPrefix(file, in+"/")
		dir, name, inside := strings.Cut(rel, "/")
		if !ok || !inside {
			continue
		}
		if r.digests[dir] == nil {
			r.digests[dir] = map[string][]byte{}
		}
		r.digests[dir][name] = digest
	}
	return records, rows.Err()
}

// sentStep is one repair: the folder from is renamed to to, or, with record, the recorded files
// of from are recorded in to instead.
type sentStep struct {
	from, to string
	record   bool
}

// repairs works out what is proven of r. dirs are the folders beside its documents, and holds
// reports that one has files with those digests. left are the recorded folders that nothing
// proven puts right.
func (r *sentRecord) repairs(dirs []string, holds func(dir string, files map[string][]byte) bool) (steps []sentStep, left []string) {
	is := map[string]string{} // the folder that has each name now, by its name at the start
	for _, dir := range dirs {
		if dir == sentDir || strings.HasPrefix(dir, sentDir+".") {
			is[dir] = dir
		}
	}
	good := map[string]bool{}
	for dir, files := range r.digests {
		good[dir] = is[dir] != "" && holds(is[dir], files)
	}
	found := func(files map[string][]byte) (one string, only bool) {
		for _, dir := range slices.Sorted(maps.Keys(is)) {
			if !good[dir] && holds(is[dir], files) {
				if one != "" {
					return "", false
				}
				one = dir
			}
		}
		return one, one != ""
	}
	recorded := slices.Sorted(maps.Keys(r.digests))
	// Each round puts one more in its place, and that can make room for another: an Undo that
	// stopped may have renamed two.
	for again := true; again; {
		again = false
		for _, dir := range recorded {
			if good[dir] || is[dir] != "" {
				continue
			}
			if from, only := found(r.digests[dir]); only {
				is[dir], good[dir], again = is[from], true, true
				delete(is, from)
				steps = append(steps, sentStep{from: from, to: dir})
			}
		}
	}
	for _, dir := range recorded {
		if good[dir] {
			continue
		}
		// An earlier Rolecall that stopped in Undo then let the next move to Applied make a new
		// sent/ under the records of the old one. Its own manifest tells that from a sent/ that
		// was edited.
		to, only := found(r.digests[dir])
		manifest, listed := r.digests[dir][sentManifest]
		if dir == sentDir && only && r.digests[to] == nil && listed && is[dir] != "" &&
			!holds(is[dir], map[string][]byte{sentManifest: manifest}) {
			steps = append(steps, sentStep{from: dir, to: to, record: true})
			continue
		}
		left = append(left, dir)
	}
	return steps, left
}

// repairsOnDisk is repairs for the folders as they are.
func (s *Store) repairsOnDisk(r *sentRecord) (steps []sentStep, left []string, err error) {
	if len(r.digests) == 0 {
		return nil, nil, nil
	}
	folder := filepath.Join(s.root, filepath.FromSlash(r.folder))
	entries, err := os.ReadDir(folder)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, nil, err
	}
	var dirs []string
	for _, e := range entries {
		if e.IsDir() {
			dirs = append(dirs, e.Name())
		}
	}
	steps, left = r.repairs(dirs, func(dir string, files map[string][]byte) bool { return holdsSent(filepath.Join(folder, dir), files) })
	return steps, left, nil
}

// repairSent puts right what is proven of r, and returns what is left. It can itself stop
// anywhere and be run again.
func (s *Store) repairSent(r *sentRecord) (left []string, err error) {
	steps, left, err := s.repairsOnDisk(r)
	if err != nil || len(steps) == 0 {
		return left, err
	}
	folder := filepath.Join(s.root, filepath.FromSlash(r.folder))
	if err := s.unlinked(folder); err != nil {
		return left, err
	}
	for _, step := range steps {
		if step.record {
			if err := s.recordNewSent(r.id, folder, step.to); err != nil {
				return left, err
			}
			continue
		}
		if err := s.fs().Rename(filepath.Join(folder, step.from), filepath.Join(folder, step.to)); err != nil {
			return left, err
		}
		if err := s.flushSent(folder); err != nil {
			return left, err
		}
	}
	return left, nil
}

// recordNewSent gives the recorded files of sent/ to the folder that has them, and records the
// newer copy in sent/ when the Application was sent.
func (s *Store) recordNewSent(id int64, folder, to string) error {
	a, err := s.applicationRow(folder)
	if err != nil {
		return err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err := s.recordSentAt(tx, folder, sentRename{sentDir, to}); err != nil {
		return err
	}
	if SentStatus(a.app.Status) {
		if err := s.indexSent(tx, folder, id); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// repairSentIn is repairSent for the Application in folder.
func (s *Store) repairSentIn(folder string) error {
	records, err := sentRecords(s.db, s.relativePath(folder))
	for _, r := range records {
		if _, wrong := s.repairSent(r); wrong != nil {
			err = errors.Join(err, wrong)
		}
	}
	return err
}

// checkAllSent is repairSent for every Application, when a Workspace is opened. What it cannot
// put right it tells the Owner of: that is no reason to keep the rest shut.
func (s *Store) checkAllSent() {
	records, err := sentRecords(s.db, "")
	if err != nil {
		s.NotePrivacy("Rolecall could not check the copies of what you sent: "+DisplayText(err.Error())+". Nothing was changed.", false)
		return
	}
	for _, r := range records {
		name := func(dir string) string { return "`" + DisplayText(r.folder+"/"+dir) + "/`" }
		left, err := s.repairSent(r)
		if err != nil {
			s.NotePrivacy("Rolecall could not check or put right the copy of what you sent for "+DisplayText(strings.TrimPrefix(r.folder, jobsSegment+"/"))+
				": "+DisplayText(err.Error())+". Nothing was deleted. Close other programs that use the Workspace, then open Rolecall again.", false)
		}
		for _, dir := range left {
			s.NotePrivacy("The copy of what you sent in "+name(dir)+" is not as Rolecall saved it: a file there was changed, or is missing. Rolecall left it as it is, and "+
				"cannot save a backup until it is put right. Put the files back as they were, from a backup, then open Rolecall again.", false)
		}
		s.noteUnrecorded(r)
		s.noteSetAside(r.folder)
	}
}

// noteUnrecorded tells the Owner of a sent/ that the database does not know: a move that made it
// stopped before it was recorded. A browser submission that did finishes by itself.
func (s *Store) noteUnrecorded(r *sentRecord) {
	folder := filepath.Join(s.root, filepath.FromSlash(r.folder))
	recorded, err := s.sentRecorded(folder, sentDir)
	if there, lost := lexists(filepath.Join(folder, sentDir)); err != nil || recorded || lost != nil || !there {
		return
	}
	if cur, err := s.currentSubmission(r.id); err != nil || cur.manifest != nil {
		return
	}
	s.note(privacyNote{text: "Rolecall found documents in `" + DisplayText(r.folder) + "/sent/` that it has no record of sending. A move to Applied may have stopped part way. " +
		"Rolecall left them there. Check these files before applying again.",
		still: func() bool {
			recorded, err := s.sentRecorded(folder, sentDir)
			there, lost := lexists(filepath.Join(folder, sentDir))
			return err != nil || lost != nil || there && !recorded
		}})
}

// noteSetAside tells the Owner of each copy set aside in folder, a path as the database has it,
// until they say they know. It goes by the folders that are there, so any program that opens the
// Workspace later says so too.
func (s *Store) noteSetAside(folder string) {
	in := filepath.Join(s.root, filepath.FromSlash(folder))
	entries, _ := os.ReadDir(in)
	for _, e := range entries {
		kept := "Rolecall kept a copy of your submitted documents in `" + DisplayText(folder+"/"+e.Name()) + "/`"
		switch {
		case !e.IsDir():
			continue
		case strings.HasPrefix(e.Name(), sentEarlierPrefix):
			kept += ", because a later move to Applied made a new copy. If you already sent this application, check which of the two you submitted."
		case strings.HasPrefix(e.Name(), sentUnfinishedPrefix):
			kept += ", because the move to Applied that made it did not finish. Check these files before applying again."
		default:
			continue
		}
		s.note(privacyNote{text: kept, once: true, still: func() bool {
			there, err := lexists(filepath.Join(in, e.Name()))
			return err != nil || there
		}})
	}
}

// holdsSent reports that dir has each of the files, with the bytes recorded. Others may be there too.
func holdsSent(dir string, files map[string][]byte) bool {
	for name, want := range files {
		data, err := readRegular(filepath.Join(dir, filepath.FromSlash(name)))
		if err != nil {
			return false
		}
		if sum := sha256.Sum256(data); !bytes.Equal(sum[:], want) {
			return false
		}
	}
	return true
}

// stoppedSent are the recorded sent files that are not where db says in files, a whole backup's,
// and that repairSent will put right once the Workspace is open.
func stoppedSent(db *sql.DB, files map[string][sha256.Size]byte) (map[string]bool, error) {
	records, err := sentRecords(db, "")
	stopped := map[string]bool{}
	for _, r := range records {
		in := map[string][sha256.Size]byte{}
		for name, sum := range files {
			if rel, ok := strings.CutPrefix(filepath.ToSlash(name), r.folder+"/"); ok {
				in[rel] = sum
			}
		}
		var dirs []string
		for name := range in {
			if dir, _, inside := strings.Cut(name, "/"); inside && !slices.Contains(dirs, dir) {
				dirs = append(dirs, dir)
			}
		}
		_, left := r.repairs(dirs, func(dir string, files map[string][]byte) bool {
			for name, want := range files {
				if got, ok := in[dir+"/"+name]; !ok || !bytes.Equal(got[:], want) {
					return false
				}
			}
			return true
		})
		for dir, files := range r.digests {
			for name := range files {
				stopped[path.Join(r.folder, dir, name)] = !slices.Contains(left, dir)
			}
		}
	}
	return stopped, err
}

// sentStopped reports a move or an Undo that stopped part way in any Application, and that
// repairSent will put right.
func (s *Store) sentStopped() (bool, error) {
	records, err := sentRecords(s.db, "")
	for _, r := range records {
		steps, _, wrong := s.repairsOnDisk(r)
		if len(steps) > 0 {
			return true, nil
		}
		err = errors.Join(err, wrong)
	}
	return false, err
}

// frozenFile is one file of a sent copy.
type frozenFile struct {
	size int
	sum  [sha256.Size]byte
}

// readSent reads each file of the sent copy in dir, by its slash path there.
func readSent(dir string) (map[string]frozenFile, error) {
	files := map[string]frozenFile{}
	err := filepath.WalkDir(dir, func(at string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := readRegular(at)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, at)
		files[filepath.ToSlash(rel)] = frozenFile{len(data), sha256.Sum256(data)}
		return err
	})
	return files, err
}

// sentPrint tells one sent copy from another: "" when dir is not there.
func sentPrint(dir string) (string, error) {
	if there, err := lexists(dir); err != nil || !there {
		return "", err
	}
	files, err := readSent(dir)
	if err != nil {
		return "", err
	}
	sums := map[string][sha256.Size]byte{}
	for name, f := range files {
		sums[name] = f.sum
	}
	return digestOfNames(sums), nil
}

// sameSent reports that sent/ in folder is whole and has the same documents as the copy in staging,
// whatever their manifests say.
func (s *Store) sameSent(folder, staging string) (bool, error) {
	dir := filepath.Join(folder, sentDir)
	was, err := readSent(dir)
	if err != nil {
		return false, nil // not one to go by
	}
	if checkManifest(dir, was) != nil {
		return false, nil
	}
	now, err := readSent(staging)
	if err != nil {
		return false, err
	}
	delete(was, sentManifest)
	if !maps.Equal(was, now) {
		return false, nil
	}
	records, err := sentRecords(s.db, s.relativePath(folder))
	if err != nil {
		return false, err
	}
	for _, r := range records {
		if !holdsSent(dir, r.digests[sentDir]) {
			return false, nil
		}
	}
	return true, nil
}

// freeSentName is prefix with the day, and -2, -3… when that is taken.
func (s *Store) freeSentName(folder, prefix string, at time.Time) (string, error) {
	base := prefix + at.Format(time.DateOnly)
	name := base
	for n := 2; ; n++ {
		there, err := lexists(filepath.Join(folder, name))
		if err != nil {
			return "", err
		}
		recorded, err := s.sentRecorded(folder, name)
		if err != nil || !there && !recorded {
			return name, err
		}
		name = fmt.Sprintf("%s-%d", base, n)
	}
}

// sentRename is a sent copy's folder name and its next.
type sentRename struct{ from, to string }

// setAsideSent renames sent/ to a free name with prefix, in the folder and in the database, and
// returns the name.
func (s *Store) setAsideSent(folder, prefix string, at time.Time) (string, error) {
	name, err := s.freeSentName(folder, prefix, at)
	if err != nil {
		return "", err
	}
	if err := s.renameSent(folder, sentRename{sentDir, name}); err != nil {
		return "", err
	}
	s.noteSetAside(s.relativePath(folder))
	return name, nil
}

// renameSent renames one sent copy, in the folder and in the database: both or neither.
func (s *Store) renameSent(folder string, r sentRename) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err = s.carrySent(tx, folder, r); err == nil {
		err = tx.Commit()
	}
	if err == nil {
		return nil
	}
	_ = tx.Rollback()
	kept, back := s.carriedBack(folder, r)
	if kept {
		return nil
	}
	return joined(err, back)
}

// carrySent renames sent copies in tx and then in the folder, in turn. A stop before the commit
// leaves the database as it was, and repairSent then goes by that.
func (s *Store) carrySent(tx *sql.Tx, folder string, renames ...sentRename) error {
	for _, r := range renames {
		if err := s.recordSentAt(tx, folder, r); err != nil {
			return err
		}
	}
	for _, r := range renames {
		if err := s.fs().Rename(filepath.Join(folder, r.from), filepath.Join(folder, r.to)); err != nil {
			return err
		}
	}
	return s.flushSent(folder)
}

// carriedBack renames the folders back after a carrySent whose transaction failed. kept reports
// that the transaction was kept after all, so the folders stay.
func (s *Store) carriedBack(folder string, renames ...sentRename) (kept bool, err error) {
	// The first new name was free, so its records can only be from this.
	kept, err = s.sentRecorded(folder, renames[0].to)
	if err != nil || kept {
		return kept, err // when it cannot be told, the next open goes by the digests
	}
	moved := false
	for _, r := range slices.Backward(renames) {
		from, to := filepath.Join(folder, r.from), filepath.Join(folder, r.to)
		if back, err := lexists(from); err != nil {
			return false, err
		} else if there, err := lexists(to); err != nil {
			return false, err
		} else if back || !there {
			continue
		}
		if err := s.fs().Rename(to, from); err != nil {
			return false, fmt.Errorf("the sent copy is in %s until Rolecall is opened again: %w", r.to, err)
		}
		moved = true
	}
	if moved {
		return false, s.flushSent(folder)
	}
	return false, nil
}

// flushSent makes renames in folder durable. Only a disk that has no way to do it is let off.
func (s *Store) flushSent(folder string) error {
	err := s.fs().SyncDir(folder)
	if dirSyncUnsupported(err) || errors.Is(err, errors.ErrUnsupported) {
		return nil
	}
	return err
}

// joined is err, and then too when that failed as well.
func joined(err, then error) error {
	if then == nil {
		return err
	}
	return errors.Join(err, then)
}

// sentRecorded reports whether the database has files of a sent copy in dir.
func (s *Store) sentRecorded(folder, dir string) (recorded bool, err error) {
	err = s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM application_sent_files WHERE instr(path,?)=1)", s.relativePath(filepath.Join(folder, dir))+"/").Scan(&recorded)
	return recorded, err
}

// recordSentAt gives the recorded files of a sent copy the folder name r.to in place of r.from.
func (s *Store) recordSentAt(tx *sql.Tx, folder string, r sentRename) error {
	in := s.relativePath(folder)
	old, next := path.Join(in, r.from)+"/", path.Join(in, r.to)+"/"
	_, err := tx.Exec("UPDATE application_sent_files SET path=?||substr(path,length(?)+1) WHERE instr(path,?)=1", next, old, old)
	return err
}

// unpublishSent puts sent/ back after a move to Applied that failed once its copy was published:
// the new copy is kept as an unfinished one, and the one it took the place of is back in sent/.
// moved reports that the database has the move after all, so both stay.
func (s *Store) unpublishSent(folder string, r MoveResult, at time.Time) (moved bool, err error) {
	if r.MadeSent {
		if moved, err = s.sentRecorded(folder, sentDir); err != nil || moved {
			return moved, err
		}
		name, err := s.freeSentName(folder, sentUnfinishedPrefix, at)
		if err == nil {
			err = s.fs().Rename(filepath.Join(folder, sentDir), filepath.Join(folder, name))
		}
		if err != nil {
			return false, fmt.Errorf("the copy it made is still in %s: %w", sentDir, err)
		}
		s.noteSetAside(s.relativePath(folder))
	}
	if r.SetAside != "" {
		if err := s.renameSent(folder, sentRename{r.SetAside, sentDir}); err != nil {
			return false, fmt.Errorf("the earlier sent copy is still in %s: %w", r.SetAside, err)
		}
		return false, nil
	}
	return false, s.flushSent(folder)
}

// SentUndo is what an Undo of a move must find: which copy the move left in sent/, and which it
// set aside.
type SentUndo struct {
	made                 bool
	sent                 string // sentPrint of sent/
	earlier, earlierSent string // the folder set aside, and its sentPrint
	err                  error  // why sent/ could not be read
}

// SentAfter is the SentUndo of the move of the Application in folder that gave r just now.
func (s *Store) SentAfter(folder string, r MoveResult) SentUndo {
	u := SentUndo{made: r.MadeSent, earlier: r.SetAside}
	u.sent, u.err = sentPrint(filepath.Join(folder, sentDir))
	if u.earlier != "" && u.err == nil {
		u.earlierSent, u.err = sentPrint(filepath.Join(folder, u.earlier))
	}
	return u
}

// still is ErrSentChanged unless folder has the copies that u says.
func (u SentUndo) still(folder string) error {
	if u.err != nil {
		return ErrSentChanged // which one it was is not known
	}
	sent, err := sentPrint(filepath.Join(folder, sentDir))
	if err != nil {
		return err
	}
	earlier := ""
	if u.earlier != "" {
		if earlier, err = sentPrint(filepath.Join(folder, u.earlier)); err != nil {
			return err
		}
	}
	if sent != u.sent || earlier != u.earlierSent {
		return ErrSentChanged
	}
	return nil
}

// UndoMove takes back a move of the Application in folder: it appends status, the one the move
// left, and with it sets aside the sent/ that the move made and puts back the one that move set
// aside. All of it is done or none. An Undo that needs a copy which is no longer the one u says is
// refused with ErrSentChanged.
func (s *Store) UndoMove(folder, status string, at time.Time, u SentUndo) (wrote bool, err error) {
	if !validStatus(status) {
		return false, fmt.Errorf("invalid Status %q", status)
	}
	return writing(s, func(s *Store) (bool, error) {
		if err := s.applicationRecord(folder); err != nil {
			return false, err
		}
		if u.made || status == StatusApplied {
			if err := u.still(folder); err != nil {
				return false, err
			}
		}
		if !u.made {
			return s.editRecord(folder, "", statusChange(status, at))
		}
		undone, err := s.freeSentName(folder, sentUndonePrefix, at)
		if err != nil {
			return false, err
		}
		renames := []sentRename{{sentDir, undone}}
		if u.earlier != "" {
			renames = append(renames, sentRename{u.earlier, sentDir})
		}
		wrote, err := s.editRecord(folder, "", statusChange(status, at), func(tx *sql.Tx) error {
			return s.carrySent(tx, folder, renames...)
		})
		if err != nil {
			kept, back := s.carriedBack(folder, renames...)
			if kept {
				return true, nil
			}
			return false, joined(err, back)
		}
		return wrote, nil
	})
}
