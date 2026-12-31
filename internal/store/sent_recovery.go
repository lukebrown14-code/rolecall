package store

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// A move to Applied and its Undo change a folder and the database, and Rolecall can stop between
// the two (#675). The folder is renamed first and the database committed after, so the commit
// decides, and application_sent_files with the Status history say what was meant: a copy with no
// recorded files belongs to no finished move, and recorded files that are not where the database
// says are in the folder that holds the same bytes. settleSent makes the two agree. Each of its
// steps is one rename or one transaction, and it works out the next from what is there, so it
// can itself stop anywhere and be run again. The caller has the Workspace lock.

const (
	// sentUndonePrefix starts the name of a sent/ whose move was undone.
	sentUndonePrefix = "sent.undone-"
	// sentUnfinishedPrefix starts the name of one that no finished move owns, or that may be of
	// a move whose Undo stopped. The Owner is told of these.
	sentUnfinishedPrefix = "sent.unfinished-"
)

// sentRecord is an Application's sent copies as the database has them: for each folder that
// holds one, the digest of each file by its slash path there.
type sentRecord struct {
	id      int64
	folder  string
	digests map[string]map[string][]byte
	// aside is set once settle has set a copy aside for the Owner to know of.
	aside bool
}

// sentRecords reads the sentRecord of the Application in folder, or of every one when it is "".
func (s *Store) sentRecords(folder string) ([]*sentRecord, error) {
	query, args := `SELECT a.id,a.folder,COALESCE(f.path,''),f.digest
	 FROM applications a LEFT JOIN application_sent_files f ON f.application_id=a.id`, []any(nil)
	if folder != "" {
		query, args = query+" WHERE a.folder=?", []any{s.relativePath(folder)}
	}
	rows, err := s.db.Query(query+" ORDER BY a.id", args...)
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
			records = append(records, &sentRecord{id: id, folder: filepath.Join(s.root, filepath.FromSlash(in)), digests: map[string]map[string][]byte{}})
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

// settleSent finishes or reverses a move to Applied, or an Undo of one, that stopped part way in
// the Application in folder. It deletes nothing.
func (s *Store) settleSent(folder string) error {
	records, err := s.sentRecords(folder)
	if err != nil {
		return err
	}
	for _, r := range records {
		if err := s.settle(r); err != nil {
			return err
		}
		if r.aside {
			all, err := s.sentRecords("")
			if err != nil {
				return err
			}
			s.noteSetAside(all)
		}
	}
	return nil
}

// settleAllSent is settleSent for every Application, when a Workspace is opened. One that cannot
// be settled is no reason to keep the others shut: the Owner is told, and the next open or move
// to Applied tries again.
func (s *Store) settleAllSent() {
	records, err := s.sentRecords("")
	var failed []string
	for _, r := range records {
		if s.settle(r) != nil {
			failed = append(failed, s.applicationName(r.folder))
		}
	}
	s.noteSetAside(records)
	if err != nil {
		failed = append(failed, "every Application")
	}
	if len(failed) > 0 {
		s.NotePrivacy("Rolecall could not check the copy of what was sent for: "+noteNames(failed)+
			". Nothing was deleted, but a backup may be refused. Close other programs that use the Workspace, then open Rolecall again.", false)
	}
}

// applicationName is Track/slug for the Application in folder.
func (s *Store) applicationName(folder string) string {
	return strings.TrimPrefix(s.relativePath(folder), jobsSegment+"/")
}

// noteSetAside tells the Owner of every copy set aside for them to know of, until they say they
// do. It goes by the folders that are there, so a program that opens the Workspace later says so
// too.
func (s *Store) noteSetAside(records []*sentRecord) {
	var names []string
	for _, r := range records {
		entries, _ := os.ReadDir(r.folder)
		for _, e := range entries {
			if e.IsDir() && strings.HasPrefix(e.Name(), sentUnfinishedPrefix) {
				names = append(names, s.applicationName(r.folder)+"/"+e.Name())
			}
		}
	}
	if len(names) == 0 {
		return
	}
	s.NotePrivacy("Rolecall found a copy of sent documents from a move to Applied that did not finish or was taken back, and set it aside: "+
		noteNames(names)+". Nothing was deleted. If you did send that application, the files are in that folder.", true)
}

// settle is settleSent for one record.
func (s *Store) settle(r *sentRecord) error {
	entries, err := os.ReadDir(r.folder)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	dirs := map[string]bool{}
	for _, e := range entries {
		if e.IsDir() && (e.Name() == sentDir || slices.ContainsFunc([]string{sentUndonePrefix, sentUnfinishedPrefix, sentStagingPrefix},
			func(prefix string) bool { return strings.HasPrefix(e.Name(), prefix) })) {
			dirs[e.Name()] = true
		}
	}
	if len(dirs) == 0 {
		return nil
	}
	if err := s.unlinked(r.folder); err != nil {
		return err
	}
	log, err := s.statusLogOf(r.id)
	if err != nil {
		return err
	}
	if err := s.reuniteSent(r, dirs, log); err != nil || !dirs[sentDir] {
		return err
	}
	move := moveOf(log, manifestTime(filepath.Join(r.folder, sentDir)))
	switch {
	case r.digests[sentDir] != nil:
		if !log.neverSentAfter(move) {
			return nil
		}
	case log.stands(move):
		return s.registerSent(r.folder)
	default:
		// A browser submission that published its copy finishes by itself.
		if cur, err := s.currentSubmission(r.id); err != nil || cur.manifest != nil {
			return err
		}
	}
	_, err = s.setAside(r.folder, sentUnfinishedPrefix, time.Now())
	r.aside = err == nil
	return err
}

// reuniteSent puts together recorded files and the folder that holds them, where a stop left
// each with another name.
func (s *Store) reuniteSent(r *sentRecord, dirs map[string]bool, log statusLog) error {
	for _, recorded := range slices.Sorted(maps.Keys(r.digests)) {
		var loose []string // folders that no recorded files name
		for _, dir := range slices.Sorted(maps.Keys(dirs)) {
			if r.digests[dir] == nil {
				loose = append(loose, dir)
			}
		}
		files := r.digests[recorded]
		if len(loose) == 0 || dirs[recorded] && holdsSent(filepath.Join(r.folder, recorded), files) {
			continue
		}
		i := slices.IndexFunc(loose, func(dir string) bool { return holdsSent(filepath.Join(r.folder, dir), files) })
		if i < 0 {
			continue
		}
		found := loose[i]
		published := found != sentDir && !strings.HasPrefix(found, sentStagingPrefix)
		undoStopped := recorded == sentDir && log.stands(moveOf(log, manifestTime(filepath.Join(r.folder, found))))
		switch {
		case !dirs[recorded] && (!published || undoStopped):
			if err := s.fs().Rename(filepath.Join(r.folder, found), filepath.Join(r.folder, recorded)); err != nil {
				return err
			}
			_ = s.fs().SyncDir(r.folder)
			delete(dirs, found)
			dirs[recorded] = true
		case published:
			if err := s.recordSentAt(s.db, r.folder, recorded, found); err != nil {
				return err
			}
			delete(r.digests, recorded)
			r.digests[found] = files
		}
	}
	return nil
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

// manifestTime is when the copy in dir was made, or zero when it does not say.
func manifestTime(dir string) time.Time {
	data, err := readRegular(filepath.Join(dir, sentManifest))
	if err != nil {
		return time.Time{}
	}
	return manifestAt(string(data))
}

// statusLog is an Application's Status history, as the database holds it.
type statusLog []StatusEntry

func (s *Store) statusLogOf(id int64) (statusLog, error) {
	rows, err := s.db.Query("SELECT status,at FROM status_history WHERE application_id=? ORDER BY seq", id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var log statusLog
	for rows.Next() {
		var e StatusEntry
		if err := rows.Scan(&e.Status, &e.At); err != nil {
			return nil, err
		}
		log = append(log, e)
	}
	return log, rows.Err()
}

// moveOf is the place in log of the move to Applied that made a copy at the time given, or -1.
// The manifest and the entry are given one time. Two moves can share a second: the last counts.
func moveOf(log statusLog, at time.Time) int {
	for i, e := range slices.Backward(log) {
		if e.Status != StatusApplied || at.IsZero() {
			continue
		}
		if entry, err := time.Parse(time.RFC3339, e.At); err == nil && entry.Equal(at.Truncate(time.Second)) {
			return i
		}
	}
	return -1
}

// before is the Status that the move at i left. A history that starts there left a Lead.
func (l statusLog) before(i int) string {
	if i == 0 {
		return StatusLead
	}
	return l[i-1].Status
}

// stands reports that the move at i was made and not taken back: the next entry of one that was
// is the Status it left.
func (l statusLog) stands(i int) bool {
	return i >= 0 && (i+1 == len(l) || l[i+1].Status != l.before(i))
}

// neverSentAfter reports that the move at i was taken back to a Status of an Application not yet
// sent, and that nothing since says it was sent. An Undo and a move back by hand look alike here.
func (l statusLog) neverSentAfter(i int) bool {
	return i >= 0 && !l.stands(i) && !SentStatus(l.before(i)) && l.before(i) != StatusDismissed &&
		!slices.ContainsFunc(l[i+1:], func(e StatusEntry) bool { return SentStatus(e.Status) })
}

// freeSentName is prefix with the day, and -2, -3… when that is taken.
func freeSentName(folder, prefix string, at time.Time) (string, error) {
	base := prefix + at.Format(time.DateOnly)
	name := base
	for n := 2; ; n++ {
		if taken, err := lexists(filepath.Join(folder, name)); err != nil || !taken {
			return name, err
		}
		name = fmt.Sprintf("%s-%d", base, n)
	}
}

// setAside renames sent/ to a free name with prefix, in the folder and in the database.
func (s *Store) setAside(folder, prefix string, at time.Time) (string, error) {
	name, err := freeSentName(folder, prefix, at)
	if err != nil {
		return "", err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()
	if err = s.carrySent(tx, folder, sentDir, name); err == nil {
		err = tx.Commit()
	}
	if err != nil {
		_ = tx.Rollback()
		s.carriedBack(folder, sentDir, name)
		return "", err
	}
	return name, nil
}

// carrySent renames the sent copy from to to, in the folder and in tx. A stop before the commit
// leaves the database as it was, and settleSent then goes by that.
func (s *Store) carrySent(tx *sql.Tx, folder, from, to string) error {
	if err := s.recordSentAt(tx, folder, from, to); err != nil {
		return err
	}
	if err := s.fs().Rename(filepath.Join(folder, from), filepath.Join(folder, to)); err != nil {
		return err
	}
	_ = s.fs().SyncDir(folder)
	return nil
}

// carriedBack renames the folder back after a carrySent whose transaction failed. Where that
// fails too, or the transaction was kept after all, settleSent finds which name is right.
func (s *Store) carriedBack(folder, from, to string) {
	if recorded, err := s.sentRecorded(folder, to); err != nil || recorded {
		return
	}
	if there, err := lexists(filepath.Join(folder, from)); err != nil || there {
		return
	}
	_ = s.fs().Rename(filepath.Join(folder, to), filepath.Join(folder, from))
}

// sentRecorded reports whether the database has files of a sent copy in dir.
func (s *Store) sentRecorded(folder, dir string) (recorded bool, err error) {
	err = s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM application_sent_files WHERE instr(path,?)=1)", s.relativePath(filepath.Join(folder, dir))+"/").Scan(&recorded)
	return recorded, err
}

// recordSentAt gives the recorded files of a sent copy the folder name to in place of from.
func (s *Store) recordSentAt(db interface {
	Exec(query string, args ...any) (sql.Result, error)
}, folder, from, to string) error {
	in := s.relativePath(folder)
	old, next := path.Join(in, from)+"/", path.Join(in, to)+"/"
	_, err := db.Exec("UPDATE application_sent_files SET path=?||substr(path,length(?)+1) WHERE instr(path,?)=1", next, old, old)
	return err
}

// dropSent takes away the sent/ that a failed move just made. One the database has after all
// stays. It gets the name of an unfinished copy first, so that a stop leaves no part of sent/.
func (s *Store) dropSent(folder string) {
	if recorded, err := s.sentRecorded(folder, sentDir); err != nil || recorded {
		return
	}
	staging, err := s.mkdirStaging(folder)
	if err != nil {
		return
	}
	_ = s.fs().Rename(filepath.Join(folder, sentDir), filepath.Join(staging, sentDir))
	_ = s.fs().RemoveAll(staging)
}

// UndoMove takes back a move of the Application in folder: it appends status, the one the move
// left, and with it sets aside the sent/ that the move made (madeSent), as SetAsideSent does. Both
// are done or neither. A move back to Applied brings back the copy of that Applied entry when it
// was set aside meanwhile.
func (s *Store) UndoMove(folder, status string, at time.Time, madeSent bool) (wrote, setAside bool, err error) {
	if !validStatus(status) {
		return false, false, fmt.Errorf("invalid Status %q", status)
	}
	err = s.exclusively(func(s *Store) error {
		if err := s.applicationRecord(folder); err != nil {
			return err
		}
		sent, err := lexists(filepath.Join(folder, sentDir))
		if err != nil {
			return err
		}
		from, to := "", ""
		switch {
		case sent && madeSent:
			from = sentDir
			to, err = freeSentName(folder, sentUndonePrefix, at)
		case !sent && status == StatusApplied:
			to = sentDir
			from, err = s.setAsideSince(folder)
		}
		if err != nil {
			return err
		}
		wrote, err = s.editRecord(folder, "", statusChange(status, at), func(tx *sql.Tx) error {
			if from == "" {
				return nil
			}
			return s.carrySent(tx, folder, from, to)
		})
		if err != nil && from != "" {
			s.carriedBack(folder, from, to)
		}
		setAside = wrote && from == sentDir
		return err
	})
	return wrote, setAside, err
}

// setAsideSince is the folder with the copy of the last move to Applied, or "" for none.
func (s *Store) setAsideSince(folder string) (string, error) {
	records, err := s.sentRecords(folder)
	if err != nil || len(records) == 0 {
		return "", err
	}
	log, err := s.statusLogOf(records[0].id)
	if err != nil {
		return "", err
	}
	last := -1
	for i, e := range log {
		if e.Status == StatusApplied {
			last = i
		}
	}
	for _, dir := range slices.Sorted(maps.Keys(records[0].digests)) {
		at := filepath.Join(folder, dir)
		if last >= 0 && dir != sentDir && moveOf(log, manifestTime(at)) == last && holdsSent(at, records[0].digests[dir]) {
			return dir, nil
		}
	}
	return "", nil
}
