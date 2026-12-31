package store

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"

	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"

	"github.com/lukebrown14-code/rolecall/internal/private"
	"modernc.org/sqlite"
	sqlite3 "modernc.org/sqlite/lib"
	"runtime"
)

const backupSeal = "rolecall-backup.sha256"

// Hash both names and contents, including empty directories, in portable order.
func backupDigest(files map[string][sha256.Size]byte) string {
	named := make(map[string][sha256.Size]byte, len(files))
	for name, sum := range files {
		named[filepath.ToSlash(name)] = sum
	}
	return digestOfNames(named)
}

// digestOfNames is backupDigest of names that already have slashes, in which a backslash is
// part of a name.
func digestOfNames(files map[string][sha256.Size]byte) string {
	h := sha256.New()
	for _, name := range slices.Sorted(maps.Keys(files)) {
		_, _ = fmt.Fprintf(h, "%q %x\n", name, files[name])
	}
	return fmt.Sprintf("Rolecall backup v1 %x\n", h.Sum(nil))
}

// backupCopying, when a test sets it, runs during each Backup once the snapshot is taken.
var backupCopying func()

// backupNames are the Workspace parts, beside the contract's, whose files the database refers to.
// The recovery directory marks a copy as imported, so a later database loss is refused rather
// than re-imported.
var backupNames = []string{versionsDir, resumeSourcesDir, originalDir}

// activityNames are the activity log's files and the feedback notes. A Save backup copies them
// as they are once the other files are copied: they grow while Rolecall runs, and the database
// refers to nothing in them.
var activityNames = []string{ActivityFile, activityKept, FeedbackFile}

// sealedNames are the parts a backup's seal covers beside the Workspace contract.
var sealedNames = append([]string{versionsDir, resumeSourcesDir, databaseName, originalDir, archivedJournalName}, activityNames...)

// Backup saves a whole backup (whole_backup.go) of the Workspace to dest: every file in its
// folder, and a list of them. An Owner's file that it cannot hold in full the list names, and one
// of Rolecall's stops it. It takes a SQLite snapshot under the Workspace lock, then copies the
// files without it, so other writers wait only for the snapshot. Rolecall's parts must still be
// as they were at the snapshot: a stat of each taken with it is compared after the copy, so any
// change since fails the backup.
func (s *Store) Backup(dest string) error {
	_, err := s.backup(dest)
	return err
}

// FileList is files that the Owner is told of by name after a backup or a restore.
type FileList struct {
	// Says is what happened to them, and Then what to do about them or where else they are
	// listed.
	Says, Then string
	Names      []string
}

// Sentence is the list in one sentence or two, with a space after.
func (l FileList) Sentence() string {
	return l.Says + ": " + strings.Join(l.Names, ", ") + ". " + l.Then + " "
}

func sentences(lists []FileList) string {
	var all strings.Builder
	for _, l := range lists {
		all.WriteString(l.Sentence())
	}
	return all.String()
}

// BackupNote is what the Owner must know of a backup.
type BackupNote struct {
	// Rest is what there is to say besides the Lists, or "".
	Rest string
	// Lists are the files it does not hold in full.
	Lists []FileList
}

// String is the whole note, or "" when there is nothing to say.
func (n BackupNote) String() string {
	return strings.TrimSpace(n.Rest + " " + sentences(n.Lists))
}

// BackupReport is Backup, and says what the Owner must know of the backup: what it does not hold
// in full, who can read it, and that its disk cannot confirm it.
func (s *Store) BackupReport(dest string) (note BackupNote, err error) {
	made, err := s.backup(dest)
	if err != nil {
		return note, err
	}
	note.Rest = private.Note("This backup", made.exposed)
	if made.unconfirmed {
		note.Rest = strings.TrimSpace(note.Rest + " " + unconfirmedNote("backup", "the Workspace or another backup"))
	}
	if made.journal != "" {
		note.Rest = strings.TrimSpace(note.Rest + " The backup kept the remaining SQLite journal as " + made.journal + ".")
	}
	if missed := made.list.notHeld(); len(missed) > 0 {
		note.Lists = []FileList{{
			Says:  "The backup does not hold these in full",
			Then:  "Keep your own copy of any you need. " + backupListName + " in the backup lists them all.",
			Names: withReasons(missed),
		}}
	}
	return note, nil
}

// withReasons is each of files as a message names it.
func withReasons(files []NotHeld) []string {
	names := make([]string, len(files))
	for i, n := range files {
		names[i] = DisplayText(n.Path + " (" + n.Why + ")")
	}
	return names
}

// unconfirmedNote tells the Owner that a copy is on a disk that cannot confirm it, and what to
// keep meanwhile.
func unconfirmedNote(copied, keep string) string {
	return "This disk cannot confirm that the " + copied + " was saved, so a power cut soon after could lose it. Keep " + keep + " on another disk too."
}

// snapshotURL makes the database at path wait for the disk as the Workspace's own does.
func snapshotURL(path, goos string) string {
	query := "mode=rwc&_pragma=journal_mode(TRUNCATE)&_pragma=synchronous(EXTRA)"
	if goos == "darwin" {
		query += "&_pragma=fullfsync(ON)"
	}
	return DatabaseURL(filepath.ToSlash(path), query)
}

// snapshotOptions, when a test sets it, is added to the address of each copy of a database.
var snapshotOptions string

// snapshotDatabase configures the destination before SQLite writes its first page.
func snapshotDatabase(db *sql.DB, path string) error {
	path, err := Absolute(path)
	if err != nil {
		return err
	}
	ctx := context.Background()
	conn, err := db.Conn(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = conn.Close() }()
	err = conn.Raw(func(raw any) error {
		writer, ok := raw.(interface {
			NewBackup(string) (*sqlite.Backup, error)
		})
		if !ok {
			return errors.New("SQLite connection cannot take a snapshot")
		}
		snapshot, err := writer.NewBackup(snapshotURL(path, runtime.GOOS) + snapshotOptions)
		if err != nil {
			return err
		}
		if _, err = snapshot.Step(-1); err != nil {
			_ = snapshot.Finish() // it repeats the error
			return err
		}
		return snapshot.Finish()
	})
	var sqliteErr *sqlite.Error
	if errors.As(err, &sqliteErr) && sqliteErr.Code()&0xff == sqlite3.SQLITE_FULL {
		return errDiskFull
	}
	if err != nil {
		return err
	}
	return finishStagedDatabase(filepath.Dir(path))
}

var errDiskFull = errors.New("the disk is full, so the database was not copied. Free some space, then try again")

const archivedJournalName = "unapplied-sqlite-journal.bin"

// archiveBackupJournal keeps data left after recovery as name, apart from SQLite's files. It
// returns the SHA-256 of what it kept, or "" when there is nothing to keep.
func archiveBackupJournal(root, stage, name string) (string, error) {
	path := filepath.Join(root, databaseName+"-journal")
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", fmt.Errorf("expected a regular %s", filepath.Base(path))
	}
	if info.Size() == 0 {
		return "", nil
	}
	batch := &durableBatch{}
	sum, err := copyHashed(path, filepath.Join(stage, name), batch)
	if err != nil {
		return "", err
	}
	return sum, batch.sync()
}

// savedCopy is what a Save backup made.
type savedCopy struct {
	publishedCopy
	list backupList
	// journal is the name under which the backup kept a left SQLite journal, or "".
	journal string
}

var errChangedDuringBackup = errors.New("Workspace files changed during backup. Retry after saving edits")

// backup is Backup.
func (s *Store) backup(dest string) (made savedCopy, err error) {
	if !s.Imported() {
		return made, errors.New("open a complete Workspace before backing up")
	}
	root, err := resolve(s.root)
	if err != nil {
		return made, err
	}
	made.publishedCopy, err = publishCopy([]string{root}, dest, func(stage string) error {
		w, err := newWholeCopy(root)
		if err != nil {
			return err
		}
		if err := w.look(); err != nil {
			return err
		}
		db := filepath.Join(stage, databaseName)
		keep := []string{databaseName}
		apart := map[string]backupEntry{} // what the walk of the folder leaves to be copied alone
		var before map[string]fileStamp
		err = s.exclusively(func(s *Store) error {
			if err := snapshotDatabase(s.db, db); err != nil {
				return err
			}
			// Listed under a name of its own, so a restore checks it and SQLite never applies it.
			name, err := w.freeName(archivedJournalName)
			if err != nil {
				return err
			}
			sum, err := archiveBackupJournal(root, stage, name)
			if err != nil {
				return err
			}
			if sum != "" {
				made.journal = name
				keep = append(keep, name)
				apart[name] = backupEntry{kind: heldFile, is: sum, stored: name}
			}
			if err := os.Chmod(db, privateFileMode); err != nil {
				return err
			}
			before, err = workspaceStamps(root, backupNames...)
			return err
		})
		if err != nil {
			return err
		}
		// Explicitly sync the snapshot before publishing it.
		if err = syncFile(db); err != nil {
			return err
		}
		sum, err := copyHashed(db, "", nil)
		if err != nil {
			return err
		}
		apart[databaseName] = backupEntry{kind: heldFile, is: sum, stored: databaseName}
		if backupCopying != nil {
			backupCopying()
		}
		skips := skipping(databaseFiles)
		w.skips = func(name string, entry fs.DirEntry) bool {
			return skips(name, entry) || entry.Type().IsRegular() && slices.Contains(activityNames, name)
		}
		if made.list.entries, err = w.copyTo(stage, keep); err != nil {
			return err
		}
		// External editors do not take the Workspace lock, and other writers may have
		// run since the snapshot.
		after, err := workspaceStamps(root, backupNames...)
		if err != nil {
			return err
		}
		if !maps.Equal(before, after) {
			return errChangedDuringBackup
		}
		if err := copyActivity(root, stage, apart); err != nil {
			return err
		}
		maps.Copy(made.list.entries, apart)
		w.account(made.list.entries)
		if err := w.gaps(made.list); err != nil {
			return err
		}
		const copied, strict = true, true
		if made.list.differs, err = disagreements(stage, made.list, copied, strict); err != nil {
			return err
		}
		if _, err := writeList(stage, made.list); err != nil {
			return err
		}
		if _, err := readWhole(stage); err != nil {
			return fmt.Errorf("the backup did not read back: %w", err)
		}
		return nil
	}, func(bool) error { return s.confirmDatabase() })
	return made, err
}

// copyActivity copies each of activityNames that is a file at root, as it is now, to stage, and
// puts it in held. One that is not a file is left to the walk of the folder.
func copyActivity(root, stage string, held map[string]backupEntry) error {
	batch := &durableBatch{}
	for _, name := range activityNames {
		path := filepath.Join(root, name)
		if info, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) || err == nil && !info.Mode().IsRegular() {
			continue
		} else if err != nil {
			return err
		}
		sum, err := copyHashed(path, filepath.Join(stage, name), batch)
		switch unread := (unreadable{}); {
		case errors.As(err, &unread):
			held[name] = backupEntry{kind: notHeld, stored: name, why: reason(unread.err)}
		case err != nil:
			why := cannotStore(stage, filepath.Join(stage, name), err)
			if why == "" {
				return err
			}
			held[name] = backupEntry{kind: notHeld, stored: name, why: why}
		default:
			held[name] = backupEntry{kind: heldFile, is: sum, stored: name}
		}
	}
	return batch.sync()
}

// fileStamp is what a stat says of one Workspace file or folder: enough to see that it
// changed without reading it.
type fileStamp struct {
	size    int64
	modTime int64
	mode    os.FileMode
}

// workspaceStamps stats the parts of the Workspace at root: its contract and extra.
func workspaceStamps(root string, extra ...string) (map[string]fileStamp, error) {
	stamps := map[string]fileStamp{}
	for _, name := range append(workspaceNames(), extra...) {
		path := filepath.Join(root, name)
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			continue
		}
		err := filepath.WalkDir(path, func(path string, entry fs.DirEntry, err error) error {
			// What cannot be read is for the copy to name, with what to do about it.
			if errors.Is(err, os.ErrPermission) {
				return nil
			}
			if err != nil {
				return err
			}
			info, err := entry.Info()
			if errors.Is(err, os.ErrPermission) {
				return nil
			}
			if err != nil {
				return err
			}
			rel, err := filepath.Rel(root, path)
			if err != nil {
				return err
			}
			stamp := fileStamp{mode: info.Mode()}
			if !entry.IsDir() {
				stamp.size, stamp.modTime = info.Size(), info.ModTime().UnixNano()
			}
			stamps[rel] = stamp
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return stamps, nil
}

// RestoreBackup publishes a separate Workspace without opening the active one.
func RestoreBackup(source, dest string, protected ...string) error {
	_, err := RestoreBackupReport(source, dest, protected...)
	return err
}

// RestoreReport says what a restore changed in the Workspace it published, beyond copying
// the backup.
type RestoreReport struct {
	// GuardrailsSetToAsk are the Guardrails the backup held at Allow, which the restored
	// Workspace holds at Ask (ADR-0024).
	GuardrailsSetToAsk []Guardrail
	// NotHeld are files that were in the backed-up folder and did not come back in full,
	// because the backup does not hold them.
	NotHeld []NotHeld
	// Missing are files Rolecall had recorded that were gone when the backup was saved.
	Missing []string
	// Changed are files that were not as Rolecall had recorded them when the backup was saved.
	// They are restored as the backup holds them.
	Changed []string
	// SealKeptAs is the name under which the Owner's own file named like the backup's seal was
	// restored, or "".
	SealKeptAs string
	// Renamed are what this system could not hold under its own name.
	Renamed []Renamed
	// RenamedList is the file beside the restored folder that lists every one of Renamed.
	RenamedList string
	// Unlisted are files in the backup folder that its list does not name, so were left there.
	Unlisted []string
	// Exposed says that others may read the restored Workspace, and why, or is "".
	Exposed string
	// Unconfirmed is true when the disk cannot confirm that the restored Workspace was saved.
	Unconfirmed bool
}

// Note is what the Owner must know of the restore, as sentences each with a space after it:
// the Lists, then the Rest. It is empty when there is nothing to say.
func (r RestoreReport) Note() string {
	return sentences(r.Lists()) + r.Rest()
}

// Lists are what did not come back, and what was already wrong when the backup was saved.
func (r RestoreReport) Lists() []FileList {
	var lists []FileList
	add := func(says, then string, names []string) {
		if len(names) > 0 {
			lists = append(lists, FileList{says, then, names})
		}
	}
	add("Not restored in full, because the backup does not hold them",
		"Copy any you need from the folder the backup was made from.", withReasons(r.NotHeld))
	add("Missing from where Rolecall had recorded them when the backup was saved, so not restored there",
		"Look for them in the folder the backup was made from.", displayed(r.Missing))
	add("Not as Rolecall had recorded them when the backup was saved, and restored as the backup holds them",
		"Check them before you rely on them.", displayed(r.Changed))
	add("Not restored, because the backup's list does not name them",
		"They are still in the backup folder.", displayed(r.Unlisted))
	return lists
}

// Rest is what there is to say besides the Lists, each sentence with a space after it: what was
// given another name, which Guardrails were set from Allow to Ask each time, and whether others
// can read the restored Workspace.
func (r RestoreReport) Rest() string {
	var note strings.Builder
	if r.SealKeptAs != "" {
		note.WriteString(backupSeal + " was restored as " + DisplayText(r.SealKeptAs) + ", because Rolecall takes a folder with a file of the first name for a backup and does not open it. ")
	}
	if len(r.Renamed) > 0 {
		fmt.Fprintf(&note, "%d files or folders were given another name, because this computer cannot keep the old one. Every one is listed in %s. ",
			len(r.Renamed), DisplayText(r.RenamedList))
	}
	if len(r.GuardrailsSetToAsk) > 0 {
		names := make([]string, len(r.GuardrailsSetToAsk))
		for i, g := range r.GuardrailsSetToAsk {
			names[i] = g.Name()
		}
		note.WriteString("Guardrails at Allow were set to Ask each time: " + strings.Join(names, ", ") + ". ")
	}
	if r.Exposed != "" {
		note.WriteString(r.Exposed + " ")
	}
	if r.Unconfirmed {
		note.WriteString(unconfirmedNote("restored Workspace", "the backup") + " ")
	}
	return note.String()
}

var errBackupAside = errors.New("this backup may be incomplete or out of date: Rolecall could not finish saving it. Choose another backup")

var errRestoreFull = errors.New("the disk for the restored Workspace is full, so nothing was restored. The backup is as it was. Free some space, or choose a folder on another disk, then try again")

// RestoreBackupReport is RestoreBackup, and reports what it changed. Before the Workspace is
// published, and after the seal is verified, every Guardrail at Allow is set to Ask in the
// staged copy. The backup is never written.
func RestoreBackupReport(source, dest string, protected ...string) (RestoreReport, error) {
	var report RestoreReport
	if !filepath.IsAbs(source) {
		return report, errors.New("enter the full path of the backup folder")
	}
	// Restoring from a backup in WSL only reads it; restoring into WSL is refused.
	if leadsInsideWSL(dest) {
		return report, fmt.Errorf("%w Choose a new folder on a Windows disk for the restored Workspace.", ErrInsideWSL)
	}
	name := filepath.Base(filepath.Clean(source))
	if real, err := resolve(source); err == nil {
		name = filepath.Base(real)
	}
	if unfinishedName.MatchString(name) {
		return report, errBackupAside
	}
	var listExposed error // why others may read RenamedList, which is beside the Workspace
	made, err := publishCopy(append(protected, source), dest, func(stage string) error {
		seal, err := readRegular(filepath.Join(source, backupSeal))
		if err != nil {
			return fmt.Errorf("expected a Rolecall backup folder: %w", err)
		}
		if string(seal) == asideSeal {
			return errBackupAside
		}
		folds := windowsNames
		if !folds {
			if folds, err = diskFoldsCase(stage); err != nil {
				return err
			}
		}
		var plan restorePlan
		list, err := readRegular(filepath.Join(source, backupListName))
		switch {
		case err == nil:
			plan, err = restoreWhole(source, stage, seal, list, folds, &report)
		case !errors.Is(err, os.ErrNotExist):
		case string(seal) == wholeSeal:
			err = fmt.Errorf("backup is damaged or incomplete: %s is missing, so Rolecall cannot tell what else is. To use the backup as it is, copy its folder, delete %s from the copy and open the copy", backupListName, backupSeal)
		default:
			plan, err = restoreSealed(source, stage, seal, folds)
			if errors.Is(err, errDamaged) {
				err = whatWasLost(source, err)
			}
		}
		if err != nil {
			return err
		}
		if err := plan.settle(stage); err != nil {
			return err
		}
		if report.SealKeptAs, err = keepSealNameFree(stage); err != nil {
			return err
		}
		if err := finishStagedDatabase(filepath.Join(stage, originalDir)); err != nil {
			return err
		}
		if report.Renamed = renamed(plan.to); len(report.Renamed) > 0 {
			if report.RenamedList, listExposed, err = writeRenamedList(filepath.Clean(dest), report.Renamed); err != nil {
				return err
			}
		}
		if _, err := os.Lstat(filepath.Join(stage, databaseName)); errors.Is(err, os.ErrNotExist) {
			return nil // from before the database, and so before Guardrails
		}
		report.GuardrailsSetToAsk, err = askInsteadOfAllow(stage)
		if err != nil {
			return err
		}
		return finishStagedDatabase(stage)
	}, nil)
	if err != nil {
		if report.RenamedList != "" {
			_ = os.Remove(report.RenamedList) // it names a folder that was not made
		}
		if diskFull(err) && !made.aside {
			err = errRestoreFull
		}
		return RestoreReport{}, err
	}
	report.Unconfirmed = made.unconfirmed
	report.Exposed = private.Note("The restored Workspace", made.exposed)
	if made.exposed == nil {
		report.Exposed = private.Note("The list of renamed files", listExposed)
	}
	return report, nil
}

// keepSealNameFree renames what the restored folder at stage has under the name of the backup's
// seal, an Owner's own file, which would keep the folder from being opened. It returns the new
// name, or "".
func keepSealNameFree(stage string) (string, error) {
	path := filepath.Join(stage, backupSeal)
	seal, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	name, err := (&wholeCopy{root: stage}).freeName(backupSeal + ".yours")
	if err != nil {
		return "", err
	}
	// A link that led to it follows. Each is read before the file has its new name.
	moved := map[string]string{}
	if err := filepath.WalkDir(stage, func(at string, entry fs.DirEntry, err error) error {
		if err != nil || entry.Type()&fs.ModeSymlink == 0 {
			return err
		}
		link, err := os.Readlink(at)
		if err != nil {
			return err
		}
		if renamed := linkAfterRename(at, link, seal, name); renamed != link {
			moved[at] = renamed
		}
		return nil
	}); err != nil {
		return "", err
	}
	if err := os.Rename(path, filepath.Join(stage, name)); err != nil {
		return "", err
	}
	for at, link := range moved {
		if err := errors.Join(os.Remove(at), os.Symlink(link, at)); err != nil {
			return "", err
		}
	}
	return name, nil
}

// linkAfterRename is what the link at must say once file, which has the name of the backup's
// seal, has name. Each step of link is looked up as the system takes it, through other links.
func linkAfterRename(at, link string, file fs.FileInfo, name string) string {
	if filepath.IsAbs(link) {
		return link
	}
	const sep = string(filepath.Separator)
	parts := strings.Split(filepath.FromSlash(link), sep)
	changed := false
	for i, part := range parts {
		if !strings.EqualFold(part, backupSeal) {
			continue
		}
		// Not filepath.Join, which would take ".." before it follows a link.
		is, err := os.Lstat(filepath.Dir(at) + sep + strings.Join(strings.Split(filepath.FromSlash(link), sep)[:i+1], sep))
		if err == nil && os.SameFile(is, file) {
			parts[i], changed = name, true
		}
	}
	if !changed {
		return link
	}
	return strings.Join(parts, sep)
}

// publishedCopy is what is known of a new folder that publishCopy made.
type publishedCopy struct {
	// exposed is why others may read it, or nil.
	exposed error
	// unconfirmed is true when its disk has no way to confirm it. It is then no reason to delete
	// or replace anything that has no other safe copy.
	unconfirmed bool
	// aside is true for one that failed once it had its name, and is still there.
	aside bool
}

// publishCopy makes a new folder at dest from what copyFiles puts in the empty one it is given. A
// disk that fails to confirm it is an error. So is one from still, which runs just before the
// folder gets its name and again after, with named, unless it is nil. A backup has no seal that a restore accepts
// until that last look is over, so one that a stopped program left is refused. Once the folder has
// its name it is never deleted: after an error it is put aside.
func publishCopy(protected []string, dest string, copyFiles func(string) error, still func(named bool) error) (made publishedCopy, err error) {
	if !filepath.IsAbs(dest) {
		return made, errors.New("choose an absolute path for a new folder")
	}
	dest = filepath.Clean(dest)
	if err := refuseProgramFolder(dest); err != nil {
		return made, err
	}
	if _, err := os.Lstat(dest); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return made, err
		}
		return made, errors.New("destination already exists")
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(dest))
	if err != nil {
		return made, err
	}
	for _, source := range protected {
		root, err := resolve(source)
		if err != nil {
			return made, err
		}
		if rel, err := filepath.Rel(root, parent); err == nil && (rel == "." || filepath.IsLocal(rel)) {
			return made, errors.New("choose a folder outside the Workspace and backup")
		}
	}
	stage, exposed, err := private.MkdirTemp(parent, stagePrefix)
	made.exposed = exposed
	if err != nil {
		return made, err
	}
	mine, err := identify(stage)
	if err != nil {
		return made, err
	}
	defer func() {
		// Another program may have put a folder of its own there.
		if now, err := identify(stage); err == nil && os.SameFile(now, mine) {
			_ = os.RemoveAll(stage)
		}
	}()
	if err = copyFiles(stage); err != nil {
		return made, tooLong(err)
	}
	unsealed := "" // the name of the seal until then
	if still != nil {
		if unsealed, err = holdSeal(stage); err != nil {
			return made, err
		}
	}
	// Every folder again: some was written after the rest was synced, and one that cannot be
	// confirmed makes the whole copy so.
	confirmed, err := confirmTree(stage)
	if err != nil {
		return made, err
	}
	if err = atStep(dest, stepPublishing); err != nil {
		return made, err
	}
	if still == nil {
		still = func(bool) error { return nil }
	}
	if err = errors.Join(reachable(stage, dest), still(false)); err != nil {
		return made, err
	}
	if err = publishNew(stage, dest); err != nil {
		return made, tooLong(err)
	}
	named, err := confirmFolders(nil, parent)
	made.unconfirmed = !confirmed || !named
	if err == nil {
		err = atStep(dest, stepPublished)
	}
	if err == nil {
		err = still(true)
	}
	if err == nil && unsealed != "" {
		if err = os.Rename(filepath.Join(dest, unsealed), filepath.Join(dest, backupSeal)); err == nil {
			_, err = confirmFolders(nil, dest)
		}
	}
	if err != nil {
		made.aside = true
		return made, fmt.Errorf("%w. %s", tooLong(err), putAside(dest, mine))
	}
	return made, nil
}

// holdSeal gives the backup's seal at stage another name, and puts asideSeal in its place.
func holdSeal(stage string) (name string, err error) {
	seal := filepath.Join(stage, backupSeal)
	name = backupSeal + "." + rand.Text()
	if err := os.Rename(seal, filepath.Join(stage, name)); err != nil {
		return "", err
	}
	return name, writeNew(seal, []byte(asideSeal))
}

// asidePrefix begins the name of a copy that failed once it had its name. No name of a backup does.
const asidePrefix = "do-not-use-"

// stagePrefix begins the name of a copy that is being made.
const stagePrefix = ".rolecall-copy-"

// unfinishedName is a name that putAside gives, or publishCopy before a copy is whole. A restore refuses
// it: the program may have been stopped before it wrote asideSeal.
var unfinishedName = regexp.MustCompile("^(" + asidePrefix + "[A-Z2-7]{26}-|" + regexp.QuoteMeta(stagePrefix) + "[0-9]+$)")

// asideSeal takes the place of a failed backup's seal, or of one that is not checked yet, so that a
// restore refuses it under any name.
const asideSeal = "This backup may be incomplete or out of date. Do not restore it.\n"

// putAside gives the failed copy at dest a name that is not taken for a good one, and says where
// it is. What another program put at dest meanwhile stays as it is.
func putAside(dest string, mine os.FileInfo) string {
	const warn = "may be incomplete or out of date. Do not use it"
	if now, err := identify(dest); err != nil || !os.SameFile(now, mine) {
		return "The copy that was saved as " + DisplayText(dest) + " is not there now. It " + warn
	}
	at := filepath.Join(filepath.Dir(dest), asidePrefix+rand.Text()+"-"+filepath.Base(dest))
	if publishNew(dest, at) != nil {
		at = dest
	}
	// A restored Workspace has no seal, and gets none.
	if seal, err := os.OpenFile(filepath.Join(at, backupSeal), os.O_WRONLY|os.O_TRUNC, 0); err == nil {
		_, _ = seal.WriteString(asideSeal)
		_ = seal.Close()
	}
	return "The copy is in " + DisplayText(at) + " and " + warn
}

// confirmTree is confirmFolders for dir and every folder in it.
func confirmTree(dir string) (confirmed bool, err error) {
	var dirs []string
	err = filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err == nil && entry.IsDir() {
			dirs = append(dirs, path)
		}
		return err
	})
	if err != nil {
		return false, err
	}
	return confirmFolders(nil, dirs...)
}

// reachable is an error for a copy at stage with a path that could not be used once it is named dest:
// that may be longer, and every system limits the length of a path.
func reachable(stage, dest string) error {
	return filepath.WalkDir(stage, func(path string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// Nothing is at dest yet, and a system says first that a path is too long.
		if _, err = os.Lstat(dest + strings.TrimPrefix(path, stage)); errors.Is(err, syscall.ENAMETOOLONG) {
			return tooLong(err)
		}
		return nil
	})
}

// tooLong says what to do about err when a path was too long.
func tooLong(err error) error {
	if errors.Is(err, syscall.ENAMETOOLONG) {
		return fmt.Errorf("a path in the copy would be too long. Move the folder to a place with a shorter path, or give what is in it shorter names: %w", err)
	}
	return err
}

// errDamaged is a backup whose files are not the ones it was saved with.
var errDamaged = errors.New("backup is damaged or incomplete")

// restoreSealed copies a backup that has no list, whose seal covers everything it holds. The
// seal and the database are checked against the names the backup was saved with, whatever
// this system can call them.
func restoreSealed(source, stage string, seal []byte, folds bool) (restorePlan, error) {
	if !windowsNames && !folds {
		if _, err := workspaceFiles(source, stage, sealedNames...); err != nil {
			return restorePlan{}, collidedCopy(err, source, stage)
		}
		return restorePlan{}, verifyCopy(stage, seal)
	}
	onDisk := verbatim(source)
	found, err := workspaceFiles(onDisk, "", sealedNames...)
	if err != nil {
		return restorePlan{}, err
	}
	nameOf, err := savedNames(found, seal)
	if err != nil {
		return restorePlan{}, err
	}
	var names []string
	disk := map[string]string{}
	for rel := range found {
		name := nameOf(slashName(rel))
		names = append(names, name)
		disk[name] = rel
	}
	plan := planRestore(source, names, folds, func(name string) ([]byte, error) {
		return readStored(filepath.Join(onDisk, disk[name]))
	})
	_, err = copyWorkspaceFiles(onDisk, stage, func(rel string) string {
		return filepath.FromSlash(plan.to[nameOf(slashName(rel))])
	}, append(workspaceNames(), sealedNames...)...)
	if err != nil {
		return plan, collided(err, stage, plan.names, func(name string) string { return plan.to[name] })
	}
	// Read back, under the names the files had.
	staged, err := workspaceFiles(stage, "", sealedNames...)
	if err != nil {
		return plan, err
	}
	from := map[string]string{}
	for name, as := range plan.to {
		from[as] = name
	}
	files := map[string][sha256.Size]byte{}
	for rel, sum := range staged {
		was, ok := disk[from[slashName(rel)]]
		if !ok || found[was] != sum {
			return plan, errDamaged
		}
		name := filepath.FromSlash(from[slashName(rel)])
		if strings.HasSuffix(rel, string(filepath.Separator)) {
			name += string(filepath.Separator)
		}
		files[name] = sum
	}
	if len(files) != len(found) {
		return plan, errDamaged
	}
	db, err := workspaceDB(stage)
	if err != nil {
		return plan, err
	}
	return plan, errors.Join(validateSnapshot(db, files), db.Close())
}

// mostGuessed bounds the names whose spelling is tried both ways, which doubles with each.
const mostGuessed = 12

// savedNames gives each name on disk, with slashes, the spelling it was sealed with. A Windows
// disk may hold a character that WSL moved there, or that the name really had, so each such
// name is decided on its own: by the spellings that the seal matches.
func savedNames(found map[string][sha256.Size]byte, seal []byte) (func(string) string, error) {
	var moved []string
	for rel := range found {
		if name := slashName(rel); writtenName(path.Base(name)) != path.Base(name) {
			moved = append(moved, name)
		}
	}
	slices.Sort(moved)
	asIs := map[string]bool{}
	nameOf := func(disk string) string {
		parts := strings.Split(disk, "/")
		name := make([]string, len(parts))
		for i, part := range parts {
			if name[i] = writtenName(part); asIs[strings.Join(parts[:i+1], "/")] {
				name[i] = part
			}
		}
		return strings.Join(name, "/")
	}
	matches := func() bool {
		named := map[string][sha256.Size]byte{}
		for rel, sum := range found {
			name := nameOf(slashName(rel))
			if strings.HasSuffix(rel, string(filepath.Separator)) {
				name += "/"
			}
			named[name] = sum
		}
		return digestOfNames(named) == string(seal)
	}
	// All moved by WSL first, then none, which between them cover a backup from one system.
	if matches() {
		return nameOf, nil
	}
	for _, name := range moved {
		asIs[name] = true
	}
	if matches() {
		return nameOf, nil
	}
	if len(moved) <= mostGuessed {
		for mask := range 1 << len(moved) {
			for i, name := range moved {
				asIs[name] = mask&(1<<i) != 0
			}
			if matches() {
				return nameOf, nil
			}
		}
	}
	return nil, errDamaged
}

// slashName is the name with slashes of rel, a key of what workspaceFiles gives.
func slashName(rel string) string { return strings.TrimSuffix(filepath.ToSlash(rel), "/") }

// A nil seal creates a backup. Restore verifies the staged bytes against the
// existing seal before opening the database, leaving the backup untouched.
func verifyCopy(stage string, seal []byte) error {
	files, err := workspaceFiles(stage, "", sealedNames...)
	if err != nil {
		return err
	}
	return checkCopied(stage, files, seal)
}

// checkCopied is verifyCopy of what stage holds, given as files.
func checkCopied(stage string, files map[string][sha256.Size]byte, seal []byte) error {
	digest := backupDigest(files)
	if seal != nil && string(seal) != digest {
		return errDamaged
	}
	db, err := workspaceDB(stage)
	if err != nil {
		return err
	}
	if err = errors.Join(validateSnapshot(db, files), db.Close()); err != nil {
		return err
	}
	if seal != nil {
		return nil
	}
	return writeNew(filepath.Join(stage, backupSeal), []byte(digest))
}

func validateSnapshot(db *sql.DB, files map[string][sha256.Size]byte) error {
	unsettled, err := checkSnapshot(db, files)
	if err == nil && len(unsettled) > 0 {
		return fmt.Errorf("a copy of what was sent is not where the database says: %s", unsettled[0])
	}
	return err
}

// checkSnapshot refuses files that are not as db records them, but for unsettledSent, whose names it
// returns.
func checkSnapshot(db *sql.DB, files map[string][sha256.Size]byte) (found []string, err error) {
	if err := checkDatabase(db, true); err != nil {
		return nil, err
	}
	if err := checkIntegrity(db); err != nil {
		return nil, err
	}
	wrong, err := mismatches(db, files)
	if err != nil || len(wrong) == 0 {
		return nil, err
	}
	unsettled, err := unsettledSent(db, files)
	if err != nil {
		return nil, err
	}
	for _, m := range wrong {
		name := filepath.ToSlash(m.path)
		if !unsettled[name] {
			return nil, m.refusal()
		}
		found = append(found, name)
	}
	slices.Sort(found)
	return found, nil
}

// mismatch is one file that is not as the database records it.
type mismatch struct {
	path    string
	browser bool
}

func (m mismatch) refusal() error {
	if m.browser {
		return fmt.Errorf("missing or damaged browser submission file: %s", m.path)
	}
	return fmt.Errorf("missing or damaged submitted file, Document version or imported Resume: %s", m.path)
}

// mismatches are every file the database records that files lacks or holds differently.
func mismatches(db *sql.DB, files map[string][sha256.Size]byte) ([]mismatch, error) {
	wrong, err := submissionMismatches(db, files)
	if err != nil {
		return nil, err
	}
	query := "SELECT path,digest FROM application_sent_files"
	// A database that is not upgraded yet may lack either of these tables.
	for table, files := range map[string]string{
		"document_versions": `SELECT '` + versionsDir + `/' || application_id || '/' || lower(hex(digest)), digest
 FROM document_versions WHERE pending=0`,
		"resume_sources": `SELECT '` + resumeSourcesDir + `/' || path, NULL FROM resume_sources`,
	} {
		var exists bool
		if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name=?)", table).Scan(&exists); err != nil {
			return nil, err
		}
		if exists {
			query += " UNION ALL " + files
		}
	}
	rows, err := db.Query(query)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var path string
		var want []byte
		if err := rows.Scan(&path, &want); err != nil {
			return nil, err
		}
		got, ok := files[filepath.FromSlash(path)]
		if !ok || (want != nil && !bytes.Equal(got[:], want)) {
			wrong = append(wrong, mismatch{path: path})
		}
	}
	return wrong, rows.Err()
}

func holdsDigest(files map[string][sha256.Size]byte, path string, want []byte) bool {
	got, ok := files[path]
	return ok && bytes.Equal(got[:], want)
}

// holdsUpload reports that dir holds the staged PDF of document. Its name varies.
func holdsUpload(files map[string][sha256.Size]byte, dir, document string, want []byte) bool {
	for path := range files {
		if filepath.Dir(path) == dir && pdfOf(filepath.Base(path), document) && holdsDigest(files, path, want) {
			return true
		}
	}
	return false
}

// uploadIn names the staged PDF of document that dir lacks or holds changed: the one there by
// its name, and otherwise the one an earlier Rolecall gave it.
func uploadIn(files map[string][sha256.Size]byte, dir, document string) string {
	for _, path := range slices.Sorted(maps.Keys(files)) {
		if filepath.Dir(path) == dir && pdfOf(filepath.Base(path), document) {
			return path
		}
	}
	return filepath.Join(dir, map[string]string{AttachedResume: "Resume.pdf", AttachedCoverLetter: "Cover Letter.pdf"}[document])
}

// A confirmation can stop after publishing sent/ but before recording Applied.
// In either location the exact approved uploads must still be recoverable.
func submissionMismatches(db *sql.DB, files map[string][sha256.Size]byte) (wrong []mismatch, _ error) {
	var exists bool
	if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='browser_submissions')").Scan(&exists); err != nil || !exists {
		return nil, err
	}
	rows, err := db.Query(`SELECT a.folder,b.attempt,b.state,b.resume,b.letter,b.manifest
 FROM browser_submissions b JOIN applications a ON a.id=b.application_id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var folder, attempt, state string
		var resume, letter, manifest []byte
		if err := rows.Scan(&folder, &attempt, &state, &resume, &letter, &manifest); err != nil {
			return nil, err
		}
		dir := filepath.Join(folder, submissionPrefix+attempt)
		sent := filepath.Join(folder, sentDir)
		// An interrupted attempt may have published sent/, a copy of the staged files still in
		// dir. When confirming, an earlier Rolecall renamed dir to sent/ instead.
		_, published := files[sent+string(filepath.Separator)]
		if path := filepath.Join(sent, sentManifest); published && manifest != nil && !holdsDigest(files, path, manifest) {
			wrong = append(wrong, mismatch{path: path, browser: true})
		}
		if _, staged := files[dir+string(filepath.Separator)]; !staged && published && manifest != nil && state == SubmissionVerify {
			dir = sent
		}
		for document, want := range map[string][]byte{AttachedResume: resume, AttachedCoverLetter: letter} {
			if want != nil && !holdsUpload(files, filepath.Join(dir, outDir), document, want) {
				wrong = append(wrong, mismatch{path: uploadIn(files, filepath.Join(dir, outDir), document), browser: true})
			}
		}
	}
	return wrong, rows.Err()
}

// collidedCopy is collided for a copy of source that keeps every name.
func collidedCopy(err error, source, stage string) error {
	if !errors.Is(err, os.ErrExist) {
		return err
	}
	var names []string
	walkErr := filepath.WalkDir(source, func(at string, _ fs.DirEntry, walkErr error) error {
		if rel, err := filepath.Rel(source, at); err == nil && rel != "." {
			names = append(names, filepath.ToSlash(rel))
		}
		return walkErr
	})
	if walkErr != nil {
		return errors.Join(err, walkErr)
	}
	return collided(err, stage, names, func(name string) string { return name })
}
