package store

import (
	"bytes"
	"context"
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

// backupNames are the Workspace parts a backup copies beside the database. The recovery
// directory marks the copy as imported, so a later database loss is refused rather than
// re-imported.
var backupNames = []string{versionsDir, resumeSourcesDir, originalDir}

// activityNames are the activity log's files and the feedback notes. A backup copies them
// as they are when its files are checked, apart from the check: they grow while Rolecall
// runs, and the database refers to nothing in them.
var activityNames = []string{ActivityFile, activityKept, FeedbackFile}

// sealedNames are the parts a backup's seal covers beside the Workspace contract.
var sealedNames = append([]string{versionsDir, resumeSourcesDir, databaseName, originalDir, archivedJournalName}, activityNames...)

// Backup takes a SQLite snapshot under the Workspace lock, then copies the managed files
// without it, so other writers wait only for the snapshot. The files must still be as
// they were at the snapshot: a stat of each taken with it is compared after the copy,
// and the copy's bytes with the Workspace's, so any change since fails the backup.
func (s *Store) Backup(dest string) error {
	_, err := s.backup(dest, nil)
	return err
}

// BackupReport is Backup, and says what the Owner must know of the backup, or "": who can read it,
// and that its disk cannot confirm it.
func (s *Store) BackupReport(dest string) (note string, err error) {
	var archived bool
	made, err := s.backup(dest, &archived)
	if err != nil {
		return "", err
	}
	note = private.Note("This backup", made.exposed)
	if made.unconfirmed {
		note = strings.TrimSpace(note + " " + unconfirmedNote("backup", "the Workspace or another backup"))
	}
	if archived {
		note = strings.TrimSpace(note + " The backup kept the remaining SQLite journal as " + archivedJournalName + ".")
	}
	return note, nil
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
		snapshot, err := writer.NewBackup(snapshotURL(path, runtime.GOOS))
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

// backup is Backup. archived, when not nil, is set when a left journal was kept.
func (s *Store) backup(dest string, archived *bool) (made publishedCopy, err error) {
	if !s.Imported() {
		return publishedCopy{}, errors.New("open a complete Workspace before backing up")
	}
	made, err = publishCopy([]string{s.root}, dest, func(stage string) error {
		var before map[string]fileStamp
		err := s.exclusively(func(s *Store) error {
			db := filepath.Join(stage, databaseName)
			if err := snapshotDatabase(s.db, db); err != nil {
				return err
			}
			kept, err := archiveBackupJournal(s.root, stage, archivedJournalName)
			if err != nil {
				return err
			}
			if archived != nil {
				*archived = kept != ""
			}
			if err := os.Chmod(db, privateFileMode); err != nil {
				return err
			}
			before, err = workspaceStamps(s.root, backupNames...)
			return err
		})
		if err != nil {
			return err
		}
		// Explicitly sync the snapshot before publishing it.
		if err = syncFile(filepath.Join(stage, databaseName)); err != nil {
			return err
		}
		if backupCopying != nil {
			backupCopying()
		}
		files, err := workspaceFiles(s.root, stage, backupNames...)
		if err != nil {
			return err
		}
		// External editors do not take the Workspace lock, and other writers may have
		// run since the snapshot.
		current, err := workspaceFiles(s.root, "", backupNames...)
		if err != nil {
			return err
		}
		after, err := workspaceStamps(s.root, backupNames...)
		if err != nil {
			return err
		}
		if !maps.Equal(files, current) || !maps.Equal(before, after) {
			return errors.New("Workspace files changed during backup. Retry after saving edits")
		}
		if err := copyActivity(s.root, stage); err != nil {
			return err
		}
		if err := verifyCopy(stage, nil); err != nil {
			return err
		}
		return writeBackupNames(stage)
	})
	if !errors.Is(err, errUnsettledSent) {
		return made, err
	}
	err = s.exclusively(func(s *Store) error {
		version, err := databaseVersion(s.db)
		if err != nil {
			return err
		}
		const strict, reuse = true, false
		saved, err := s.saveWholeBackup(dest, version, strict, reuse, nil, "")
		if err == nil {
			made = saved.publishedCopy
		}
		return err
	})
	return made, err
}

// copyActivity copies activityNames under root, as they are now, to stage.
func copyActivity(root, stage string) error {
	for _, name := range activityNames {
		data, err := readRegular(filepath.Join(root, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if err = writeNew(filepath.Join(stage, name), data); err != nil {
			return err
		}
	}
	return nil
}

// fileStamp is what a stat says of one Workspace file or folder: enough to see that it
// changed without reading it.
type fileStamp struct {
	size    int64
	modTime int64
	mode    os.FileMode
}

// workspaceStamps stats what workspaceFiles would copy.
func workspaceStamps(root string, extra ...string) (map[string]fileStamp, error) {
	stamps := map[string]fileStamp{}
	for _, name := range append(workspaceNames(), extra...) {
		path := filepath.Join(root, name)
		if _, err := os.Lstat(path); errors.Is(err, os.ErrNotExist) {
			continue
		}
		err := filepath.WalkDir(path, func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			info, err := entry.Info()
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
// what did not come back, which Guardrails were set from Allow to Ask each time, and whether
// others can read it. It is empty when there is nothing to say.
func (r RestoreReport) Note() string {
	var note strings.Builder
	if len(r.NotHeld) > 0 {
		names := make([]string, len(r.NotHeld))
		for i, n := range r.NotHeld {
			names[i] = n.Path + " (" + n.Why + ")"
		}
		note.WriteString("Not restored in full, because the backup does not hold them: " + noteNames(names) + ". ")
	}
	if len(r.Renamed) > 0 {
		fmt.Fprintf(&note, "%d files or folders were given another name, because this computer cannot keep the old one. Every one is listed in %s. ",
			len(r.Renamed), DisplayText(r.RenamedList))
	}
	if len(r.Unlisted) > 0 {
		note.WriteString("Not restored, because the backup's list does not name them: " + noteNames(r.Unlisted) + ". They are still in the backup folder. ")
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
	var listExposed error // why others may read RenamedList, which is beside the Workspace
	made, err := publishCopy(append(protected, source), dest, func(stage string) error {
		seal, err := readRegular(filepath.Join(source, backupSeal))
		if err != nil {
			return fmt.Errorf("expected a Rolecall backup folder: %w", err)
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
	})
	if err != nil {
		if report.RenamedList != "" {
			_ = os.Remove(report.RenamedList) // it names a folder that was not made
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

// publishedCopy is what is known of a new folder that publishCopy made.
type publishedCopy struct {
	// exposed is why others may read it, or nil.
	exposed error
	// unconfirmed is true when its disk has no way to confirm it. It is then no reason to delete
	// or replace anything that has no other safe copy.
	unconfirmed bool
}

// publishCopy makes a new folder at dest from what copyFiles puts in the empty one it is given. A
// disk that fails to confirm it is an error.
func publishCopy(protected []string, dest string, copyFiles func(string) error) (made publishedCopy, err error) {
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
	stage, exposed, err := private.MkdirTemp(parent, ".rolecall-copy-")
	made.exposed = exposed
	if err != nil {
		return made, err
	}
	defer func() { _ = os.RemoveAll(stage) }()
	if err = copyFiles(stage); err != nil {
		return made, tooLong(err)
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
	if err = publishNew(stage, dest); err != nil {
		return made, tooLong(err)
	}
	if err = reachable(dest); err == nil {
		var named bool
		named, err = confirmFolders(nil, parent)
		made.unconfirmed = !confirmed || !named
	}
	if err != nil {
		// Taken back, so that no later try takes it for one that is on disk.
		return made, errors.Join(tooLong(err), publishNew(dest, stage))
	}
	return made, nil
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

// reachable is an error for a copy with a path that cannot be used: its name may be longer
// than that of the folder it was made in, and every system limits the length of a path.
func reachable(dir string) error {
	return filepath.WalkDir(dir, func(_ string, entry fs.DirEntry, err error) error {
		if err == nil {
			_, err = entry.Info()
		}
		return err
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

// errUnsettledSent refuses an ordinary backup, which cannot hold a move to Applied that stopped
// part way. A whole one can.
var errUnsettledSent = errors.New("a copy of what was sent is not where the database says")

func validateSnapshot(db *sql.DB, files map[string][sha256.Size]byte) error {
	unsettled, err := checkSnapshot(db, files)
	if err == nil && len(unsettled) > 0 {
		return fmt.Errorf("%w: %s", errUnsettledSent, unsettled[0])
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
