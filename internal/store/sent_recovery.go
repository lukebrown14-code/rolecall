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
	"reflect"
	"slices"
	"strings"
	"time"
)

// A move to Applied and its Undo change a folder and the database, and Rolecall can stop between
// the two (#675). Each renames whole folders first and commits last, and application_sent_files
// has the digest of every sent file, so a stop leaves recorded files in a folder with another
// name. repairSent puts that right, going by the digests alone: never by a Status or a time. Where
// they do not say which copy was sent, it changes nothing, backups hold it all as it is, and the
// next move to Applied makes a new copy beside the old ones. No sent copy is ever deleted.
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

// sentLook is what the digests say of an Application's sent copies.
type sentLook struct {
	// renames put recorded files back in the folder that the database names.
	renames []sentRename
	// unclear has, for each recorded folder that is missing or has other files, another folder with
	// a complete copy of the recorded ones. Which of the two was sent is not known.
	unclear map[string]string
	// wrong are the recorded folders whose files are not as recorded, nor anywhere else.
	wrong []string
	// dirs are the folders there, once the renames are made.
	dirs []string
}

// isSentFolder reports a name that a sent copy's folder can have.
func isSentFolder(name string) bool { return name == sentDir || strings.HasPrefix(name, sentDir+".") }

// looseIn reports a folder that nothing recorded is in and that is no staging folder.
func (r *sentRecord) looseIn(dir string) bool {
	return r.digests[dir] == nil && !strings.HasPrefix(dir, sentStagingPrefix)
}

// look compares r with the folders dirs beside its documents, whose files read gives.
func (r *sentRecord) look(dirs []string, read func(dir string) map[string]frozenFile) sentLook {
	is := map[string]map[string]frozenFile{} // by the name each folder has now
	for _, dir := range dirs {
		if isSentFolder(dir) {
			is[dir] = read(dir)
		}
	}
	good := map[string]bool{}
	for dir, rows := range r.digests {
		good[dir] = is[dir] != nil && holdsSent(is[dir], rows)
	}
	l := sentLook{unclear: map[string]string{}}
	recorded := slices.Sorted(maps.Keys(r.digests))
	// The folders with every recorded file of dir, a loose one first.
	copies := func(dir string) (found []string) {
		for _, loose := range []bool{true, false} {
			for _, other := range slices.Sorted(maps.Keys(is)) {
				if other != dir && r.looseIn(other) == loose && holdsSent(is[other], r.digests[dir]) {
					found = append(found, other)
				}
			}
		}
		return found
	}
	// Each round puts one more in its place, and that can make room for another: an Undo that
	// stopped may have renamed two.
	for again := true; again; {
		again = false
		for _, dir := range recorded {
			if good[dir] || is[dir] != nil {
				continue
			}
			free := slices.DeleteFunc(copies(dir), func(other string) bool { return good[other] })
			// Those with the recorded files and nothing else are one copy. More in one makes it unclear.
			if len(free) == 0 || slices.ContainsFunc(free, func(other string) bool { return len(is[other]) != len(r.digests[dir]) }) {
				continue
			}
			from := free[0]
			if is[sentDir] != nil && slices.Contains(free, sentDir) {
				from = sentDir // whose own files may be waiting for the name
			}
			is[dir], good[dir], again = is[from], true, true
			delete(is, from)
			l.renames = append(l.renames, sentRename{from, dir})
		}
	}
	for _, dir := range recorded {
		if good[dir] {
			continue
		}
		if found := copies(dir); len(found) > 0 {
			l.unclear[dir] = found[0]
		} else {
			l.wrong = append(l.wrong, dir)
		}
	}
	l.dirs = slices.Sorted(maps.Keys(is))
	return l
}

// holdsSent reports that files has each recorded one, with the bytes recorded. Others may be there too.
func holdsSent(files map[string]frozenFile, rows map[string][]byte) bool {
	for name, want := range rows {
		if got, ok := files[name]; !ok || !bytes.Equal(got.sum[:], want) {
			return false
		}
	}
	return true
}

// looksWhole reports that nothing gives a reason to read the sent copies of r in folder: every
// recorded file is there with the size its manifest gives, and no other folder is beside them.
func (r *sentRecord) looksWhole(folder string, dirs []string) bool {
	for _, dir := range dirs {
		if dir != sentDir && r.digests[dir] == nil {
			return false
		}
	}
	for dir, rows := range r.digests {
		in := filepath.Join(folder, dir)
		sizes := map[string]int{}
		if rows[sentManifest] != nil {
			path := filepath.Join(in, sentManifest)
			data, err := readRegular(path)
			if err != nil {
				return false
			}
			entries, err := manifestEntries(path, data)
			if err != nil {
				return false
			}
			for _, e := range entries {
				sizes[e.path] = e.size
			}
		}
		for name := range rows {
			info, err := os.Lstat(filepath.Join(in, filepath.FromSlash(name)))
			if err != nil || !info.Mode().IsRegular() {
				return false
			}
			if size, known := sizes[name]; known && int64(size) != info.Size() {
				return false
			}
		}
	}
	return true
}

// repairSent makes the renames that the digests of r prove, and returns what it saw. It can itself
// stop anywhere and be run again. With quick, it reads the files only when there is a reason to.
func (s *Store) repairSent(r *sentRecord, quick bool) (sentLook, error) {
	folder := filepath.Join(s.root, filepath.FromSlash(r.folder))
	entries, err := os.ReadDir(folder)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return sentLook{}, err
	}
	var dirs []string
	for _, e := range entries {
		if e.IsDir() && isSentFolder(e.Name()) {
			dirs = append(dirs, e.Name())
		}
	}
	if len(r.digests) == 0 || quick && r.looksWhole(folder, dirs) {
		return sentLook{dirs: dirs}, nil
	}
	l := r.look(dirs, func(dir string) map[string]frozenFile {
		files, err := readSent(filepath.Join(folder, dir))
		if err != nil {
			files[""] = frozenFile{} // there may be more in it, so it is never exact
		}
		return files
	})
	if len(l.renames) == 0 {
		return l, nil
	}
	if err := s.unlinked(folder); err != nil {
		return l, err
	}
	for _, step := range l.renames {
		if err := s.fs().Rename(filepath.Join(folder, step.from), filepath.Join(folder, step.to)); err != nil {
			return l, err
		}
		if err := s.flushSent(folder); err != nil {
			return l, err
		}
	}
	return l, nil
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
		l, err := s.repairSent(r, true)
		if err != nil {
			s.NotePrivacy("Rolecall could not check or put right the copy of what you sent for "+DisplayText(strings.TrimPrefix(r.folder, jobsSegment+"/"))+
				": "+DisplayText(err.Error())+". Nothing was deleted. Fix the problem, then open Rolecall again.", false)
			continue
		}
		for _, dir := range slices.Sorted(maps.Keys(l.unclear)) {
			state := name(dir) + " has other files, and Rolecall cannot vouch for them"
			if !slices.Contains(l.dirs, dir) {
				state = name(dir) + " is missing"
			}
			s.note(privacyNote{still: s.recordedStill(r.folder, dir, r.digests[dir]), text: "The files that Rolecall recorded as sent are in " + name(l.unclear[dir]) + ". " + state +
				". Rolecall changed nothing. Check which you sent. The next move to Applied keeps the old folders and makes a new copy."})
		}
		for _, dir := range l.wrong {
			s.noteWrong(r.folder, dir, r.digests[dir])
		}
		if r.digests[sentDir] == nil && slices.Contains(l.dirs, sentDir) {
			s.noteUnrecorded(r)
		}
		for _, dir := range l.dirs {
			s.noteSetAside(r.folder, dir)
		}
	}
}

// noteWrong tells the Owner that the files recorded in dir of folder, as rows, are not there.
func (s *Store) noteWrong(folder, dir string, rows map[string][]byte) {
	s.note(privacyNote{still: s.recordedStill(folder, dir, rows), text: "The copy of what you sent in `" + DisplayText(folder+"/"+dir) + "/` is not as Rolecall saved it: a file there was changed, or is missing. Rolecall left it as it is, and " +
		"cannot save a backup until it is put right. Put the files back as they were, from a backup, then open Rolecall again."})
}

// recordedStill reports whether rows are still the records of dir in folder. A move to Applied
// can give them to another folder, and what a note says to do in dir is then wrong.
func (s *Store) recordedStill(folder, dir string, rows map[string][]byte) func() bool {
	return func() bool {
		now, err := sentRecords(s.db, folder)
		return err != nil || len(now) == 1 && reflect.DeepEqual(now[0].digests[dir], rows)
	}
}

// noteUnrecorded tells the Owner of a sent/ that the database does not know: a move that made it
// stopped before it was recorded. A browser submission that did finishes by itself.
func (s *Store) noteUnrecorded(r *sentRecord) {
	if cur, err := s.currentSubmission(r.id); err != nil || cur.manifest != nil {
		return
	}
	folder := filepath.Join(s.root, filepath.FromSlash(r.folder))
	s.note(privacyNote{text: "Rolecall found documents in `" + DisplayText(r.folder) + "/sent/` that it has no record of sending. A move to Applied may have stopped part way. " +
		"Rolecall left them there. Check these files before applying again.",
		still: func() bool {
			recorded, err := s.sentRecorded(folder, sentDir)
			there, lost := lexists(filepath.Join(folder, sentDir))
			return err != nil || lost != nil || there && !recorded
		}})
}

// noteIfUnrecorded is noteUnrecorded for a sent/ that an Undo has just left without records.
func (s *Store) noteIfUnrecorded(folder string) {
	there, err := lexists(filepath.Join(folder, sentDir))
	if err != nil || !there {
		return
	}
	if records, err := sentRecords(s.db, s.relativePath(folder)); err == nil && len(records) == 1 && records[0].digests[sentDir] == nil {
		s.noteUnrecorded(records[0])
	}
}

// noteSetAside tells the Owner of the copy that a move set aside in dir of folder, a path as the
// database has it, until they say they know. It goes by the folder's name, so any program that
// opens the Workspace later says so too.
func (s *Store) noteSetAside(folder, dir string) {
	kept := "Rolecall kept a copy of your submitted documents in `" + DisplayText(folder+"/"+dir) + "/`"
	switch {
	case strings.HasPrefix(dir, sentEarlierPrefix):
		kept += ", because a later move to Applied made a new copy. If you already sent this application, check which of the two you submitted."
	case strings.HasPrefix(dir, sentUnfinishedPrefix):
		kept += ", because the move to Applied that made it did not finish. Check these files before applying again."
	default:
		return
	}
	at := filepath.Join(s.root, filepath.FromSlash(folder), dir)
	s.note(privacyNote{text: kept, once: true, still: func() bool {
		there, err := lexists(at)
		return err != nil || there
	}})
}

// unsettledSent are the recorded sent files that a backup must take as they are in files: those
// of a move or an Undo that stopped, which repairSent puts right or the next move to Applied settles.
func unsettledSent(db *sql.DB, files map[string][sha256.Size]byte) (map[string]bool, error) {
	records, err := sentRecords(db, "")
	if err != nil {
		return nil, err
	}
	unsettled := map[string]bool{}
	for _, r := range records {
		if len(r.digests) == 0 {
			continue
		}
		in := map[string]map[string]frozenFile{}
		for name, sum := range files {
			rel, ok := strings.CutPrefix(filepath.ToSlash(name), r.folder+"/")
			dir, file, inside := strings.Cut(rel, "/")
			if !ok || !inside {
				continue
			}
			if in[dir] == nil {
				in[dir] = map[string]frozenFile{}
			}
			if file != "" && !strings.HasSuffix(file, "/") {
				in[dir][file] = frozenFile{sum: sum}
			}
		}
		l := r.look(slices.Collect(maps.Keys(in)), func(dir string) map[string]frozenFile { return in[dir] })
		for dir, rows := range r.digests {
			for name := range rows {
				unsettled[path.Join(r.folder, dir, name)] = !slices.Contains(l.wrong, dir)
			}
		}
	}
	return unsettled, nil
}

// frozenFile is one file of a sent copy.
type frozenFile struct {
	size int
	sum  [sha256.Size]byte
}

// readSent reads each file of the sent copy in dir, by its slash path there. One that cannot be read
// is there without its bytes, and is an error.
func readSent(dir string) (map[string]frozenFile, error) {
	files := map[string]frozenFile{}
	var failed error
	err := filepath.WalkDir(dir, func(at string, d fs.DirEntry, err error) error {
		if err != nil {
			failed = errors.Join(failed, err)
			return nil
		}
		if d.IsDir() {
			return nil
		}
		rel, err := filepath.Rel(dir, at)
		if err != nil {
			return err
		}
		data, err := readRegular(at)
		if err != nil {
			failed = errors.Join(failed, err)
			files[filepath.ToSlash(rel)] = frozenFile{}
			return nil
		}
		files[filepath.ToSlash(rel)] = frozenFile{len(data), sha256.Sum256(data)}
		return nil
	})
	return files, errors.Join(err, failed)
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

// sameSent reports that the copy was, of dir, is whole and as recorded in rows, and has the same
// documents as now, whatever their manifests say.
func sameSent(dir string, was, now map[string]frozenFile, rows map[string][]byte) bool {
	if checkManifest(dir, was) != nil || !holdsSent(was, rows) {
		return false
	}
	documents := maps.Clone(was)
	delete(documents, sentManifest)
	return maps.Equal(documents, now)
}

// sentState is what the database holds of an Application's sending, to tell after a commit that
// reported an error whether it was made.
type sentState struct {
	status  string
	entries int // in the Status history
	digests map[string]map[string][]byte
}

func (s *Store) sentStateOf(folder string) (st sentState, err error) {
	row, err := s.applicationRow(folder)
	if err != nil {
		return st, err
	}
	records, err := sentRecords(s.db, s.relativePath(folder))
	if err != nil || len(records) != 1 {
		return st, errors.Join(err, s.applicationRecord(folder))
	}
	return sentState{row.app.Status, len(row.app.StatusLog), records[0].digests}, nil
}

// renamed is st once its recorded folders have the new names.
func (st sentState) renamed(renames ...sentRename) sentState {
	st.digests = maps.Clone(st.digests)
	for _, r := range renames {
		if rows := st.digests[r.from]; rows != nil {
			delete(st.digests, r.from)
			st.digests[r.to] = rows
		}
	}
	return st
}

// moved is st once a Status entry was added, with packet as the recorded sent/ when it is not nil.
func (st sentState) moved(status string, packet map[string]frozenFile) sentState {
	st.status, st.entries = status, st.entries+1
	if packet != nil {
		st.digests = maps.Clone(st.digests)
		st.digests[sentDir] = map[string][]byte{}
		for name, f := range packet {
			st.digests[sentDir][name] = f.sum[:]
		}
	}
	return st
}

// committed reports that the database holds exactly want.
func (s *Store) committed(folder string, want sentState) (bool, error) {
	now, err := s.sentStateOf(folder)
	return err == nil && reflect.DeepEqual(now, want), err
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
	s.noteSetAside(s.relativePath(folder), name)
	return name, nil
}

// renameSent renames one sent copy, in the folder and in the database: both or neither.
func (s *Store) renameSent(folder string, r sentRename) error {
	was, err := s.sentStateOf(folder)
	if err != nil {
		return err
	}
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
	kept, back := s.carriedBack(folder, was, was.renamed(r), r)
	if kept {
		s.opened.keptAnyway(err)
		return nil
	}
	return errors.Join(err, back)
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
// that the database was changed from was to want after all, so the folders stay.
func (s *Store) carriedBack(folder string, was, want sentState, renames ...sentRename) (kept bool, err error) {
	kept, err = s.committed(folder, want)
	kept = kept && !reflect.DeepEqual(was, want) // renaming what has no records changes none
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

// confirmSent makes the folders of the staged copy in dir durable, and with them the names of its
// files, which were each made durable as they were written.
func (s *Store) confirmSent(dir string) error {
	return filepath.WalkDir(dir, func(at string, d fs.DirEntry, err error) error {
		if err != nil || !d.IsDir() {
			return err
		}
		return s.flushSent(at)
	})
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

// unpublishSent puts sent/ back after a move to Applied that was not made, though its copy was
// published: the new copy is kept as an unfinished one, and the one it took the place of is back.
func (s *Store) unpublishSent(folder string, r MoveResult, at time.Time) error {
	if r.MadeSent {
		name, err := s.freeSentName(folder, sentUnfinishedPrefix, at)
		if err == nil {
			err = s.fs().Rename(filepath.Join(folder, sentDir), filepath.Join(folder, name))
		}
		if err != nil {
			return fmt.Errorf("the copy it made is still in %s: %w", sentDir, err)
		}
		s.noteSetAside(s.relativePath(folder), name)
	}
	if r.SetAside != "" {
		if err := s.renameSent(folder, sentRename{r.SetAside, sentDir}); err != nil {
			return fmt.Errorf("the earlier sent copy is still in %s: %w", r.SetAside, err)
		}
		return nil
	}
	if r.MadeSent {
		return s.flushSent(folder)
	}
	return nil
}

// SentUndo is what an Undo of a move must find: which copy the move left in sent/, and which it
// set aside.
type SentUndo struct {
	made                 bool
	kept                 bool   // a copy from before was used again
	recorded             bool   // and it had no records before the move
	sent                 string // sentPrint of sent/
	earlier, earlierSent string // the folder set aside, and its sentPrint
	err                  error  // why sent/ could not be read
	corrects             string // the Status the Undo marks as recorded by mistake, or ""
}

// CorrectStatus puts the Application in folder back to status, because wrong, the Status it is
// at, was recorded by mistake. The history keeps both and marks the new entry, so counts and dates
// leave the mistake out. With neverSent the Application was not sent after all, and its sent/ is
// set aside as an Undo sets it aside. undo takes the correction back with UndoMove.
func (s *Store) CorrectStatus(folder, status, wrong string, at time.Time, neverSent bool) (wrote bool, undo SentUndo, err error) {
	if !validStatus(wrong) || status == wrong {
		return false, undo, fmt.Errorf("invalid Status %q to correct", wrong)
	}
	_, err = writing(s, func(s *Store) (bool, error) {
		sent := filepath.Join(folder, sentDir)
		there, err := lexists(sent)
		if err != nil {
			return false, err
		}
		now := SentUndo{corrects: wrong}
		if neverSent && there {
			now.made = true
			if now.sent, now.err = sentPrint(sent); now.err != nil {
				return false, now.err
			}
		}
		var aside string
		if wrote, aside, err = s.undoMove(folder, status, at, now); err != nil {
			return false, err
		}
		undo = SentUndo{corrects: status, earlier: aside}
		if undo.sent, undo.err = sentPrint(sent); undo.err == nil && aside != "" {
			undo.earlierSent, undo.err = sentPrint(filepath.Join(folder, aside))
		}
		return wrote, nil
	})
	return wrote, undo, err
}

// SentAfter is the SentUndo of the move of the Application in folder that gave r just now.
func (s *Store) SentAfter(folder string, r MoveResult) SentUndo {
	u := SentUndo{made: r.MadeSent, kept: r.KeptSent, recorded: r.recorded, earlier: r.SetAside}
	if r.dated {
		u.corrects = StatusApplied // how long ago it was recorded cannot be read from a day
	}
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
// refused with ErrSentChanged. The records of sent/ are again what they were before the move: an
// Undo never makes a copy one that was sent.
func (s *Store) UndoMove(folder, status string, at time.Time, u SentUndo) (wrote bool, err error) {
	if !validStatus(status) {
		return false, fmt.Errorf("invalid Status %q", status)
	}
	return writing(s, func(s *Store) (bool, error) {
		wrote, _, err := s.undoMove(folder, status, at, u)
		return wrote, err
	})
}

// undoMove is UndoMove with the Workspace lock held. aside is the folder it set sent/ aside to.
func (s *Store) undoMove(folder, status string, at time.Time, u SentUndo) (wrote bool, aside string, err error) {
	if err := s.applicationRecord(folder); err != nil {
		return false, "", err
	}
	if u.made || u.kept || u.earlier != "" || u.corrects == "" && status == StatusApplied {
		if err := u.still(folder); err != nil {
			return false, "", err
		}
	}
	change := correction(status, u.corrects, at)
	if !u.made && !u.recorded && u.earlier == "" {
		wrote, err = s.editRecord(folder, "", change)
		return wrote, "", err
	}
	var renames []sentRename
	if u.made {
		aside, err = s.freeSentName(folder, sentUndonePrefix, at)
		if err != nil {
			return false, "", err
		}
		renames = append(renames, sentRename{sentDir, aside})
	}
	if u.earlier != "" {
		renames = append(renames, sentRename{u.earlier, sentDir})
	}
	was, err := s.sentStateOf(folder)
	if err != nil {
		return false, "", err
	}
	want := was.renamed(renames...).moved(status, nil)
	if u.recorded {
		delete(want.digests, sentDir)
	}
	wrote, err = s.editRecord(folder, "", change, func(tx *sql.Tx) error {
		if u.recorded {
			in := s.relativePath(filepath.Join(folder, sentDir)) + "/"
			_, err := tx.Exec("DELETE FROM application_sent_files WHERE instr(path,?)=1", in)
			return err
		}
		return s.carrySent(tx, folder, renames...)
	})
	if err != nil {
		kept, back := s.carriedBack(folder, was, want, renames...)
		if !kept {
			return false, "", errors.Join(err, back)
		}
		s.opened.keptAnyway(err)
		wrote = true
	}
	s.noteIfUnrecorded(folder)
	return wrote, aside, nil
}
