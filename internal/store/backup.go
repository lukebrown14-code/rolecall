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
	"path/filepath"
	"slices"
	"strings"
	"syscall"
)

const backupSeal = "rolecall-backup.sha256"

// Hash both names and contents, including empty directories, in portable order.
func backupDigest(files map[string][sha256.Size]byte) string {
	h := sha256.New()
	names := slices.SortedFunc(maps.Keys(files), func(a, b string) int {
		return strings.Compare(filepath.ToSlash(a), filepath.ToSlash(b))
	})
	for _, name := range names {
		_, _ = fmt.Fprintf(h, "%q %x\n", filepath.ToSlash(name), files[name])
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
var sealedNames = append([]string{versionsDir, resumeSourcesDir, databaseName, originalDir}, activityNames...)

// Backup takes a SQLite snapshot under the Workspace lock, then copies the managed files
// without it, so other writers wait only for the snapshot. The files must still be as
// they were at the snapshot: a stat of each taken with it is compared after the copy,
// and the copy's bytes with the Workspace's, so any change since fails the backup.
func (s *Store) Backup(dest string) error {
	if !s.Imported() {
		return errors.New("open a complete Workspace before backing up")
	}
	return publishCopy([]string{s.root}, dest, func(stage string) error {
		var before map[string]fileStamp
		err := s.exclusively(func(s *Store) error {
			db := filepath.Join(stage, databaseName)
			if _, err := s.db.Exec("VACUUM INTO ?", db); err != nil {
				return err
			}
			if err := os.Chmod(db, privateFileMode); err != nil {
				return err
			}
			var err error
			before, err = workspaceStamps(s.root, backupNames...)
			return err
		})
		if err != nil {
			return err
		}
		// SQLite does not flush what VACUUM INTO writes.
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
		return verifyCopy(stage, nil)
	})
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
	// Unlisted are files in the backup folder that its list does not name, so were left there.
	Unlisted []string
}

// Note is what the Owner must know of the restore, as sentences each with a space after it:
// what did not come back, and which Guardrails were set from Allow to Ask each time. It is
// empty when there is nothing to say.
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
		names := make([]string, len(r.Renamed))
		for i, n := range r.Renamed {
			names[i] = n.Path + " as " + n.As
		}
		note.WriteString("Restored under another name, because Windows cannot keep the old one: " + noteNames(names) + ". ")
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
	err := publishCopy(append(protected, source), dest, func(stage string) error {
		seal, err := readRegular(filepath.Join(source, backupSeal))
		if err != nil {
			return fmt.Errorf("expected a Rolecall backup folder: %w", err)
		}
		list, err := readRegular(filepath.Join(source, backupListName))
		switch {
		case err == nil:
			err = restoreWhole(source, stage, seal, list, &report)
		case !errors.Is(err, os.ErrNotExist):
		case string(seal) == wholeSeal:
			err = fmt.Errorf("backup is damaged or incomplete: %s is missing, so Rolecall cannot tell what else is. To use the backup as it is, copy its folder, delete %s from the copy and open the copy", backupListName, backupSeal)
		default:
			err = restoreSealed(source, stage, seal, &report)
		}
		if err != nil {
			return err
		}
		if _, err := os.Lstat(filepath.Join(stage, databaseName)); errors.Is(err, os.ErrNotExist) {
			return nil // from before the database, and so before Guardrails
		}
		if len(report.Renamed) > 0 {
			if err := recordedNames(stage, report.Renamed); err != nil {
				return err
			}
		}
		report.GuardrailsSetToAsk, err = askInsteadOfAllow(stage)
		return err
	})
	if err != nil {
		return RestoreReport{}, err
	}
	return report, nil
}

func publishCopy(protected []string, dest string, copyFiles func(string) error) error {
	if !filepath.IsAbs(dest) {
		return errors.New("choose an absolute path for a new folder")
	}
	dest = filepath.Clean(dest)
	if err := refuseProgramFolder(dest); err != nil {
		return err
	}
	if _, err := os.Lstat(dest); !errors.Is(err, os.ErrNotExist) {
		if err != nil {
			return err
		}
		return errors.New("destination already exists")
	}
	parent, err := filepath.EvalSymlinks(filepath.Dir(dest))
	if err != nil {
		return err
	}
	for _, source := range protected {
		root, err := resolve(source)
		if err != nil {
			return err
		}
		if rel, err := filepath.Rel(root, parent); err == nil && (rel == "." || filepath.IsLocal(rel)) {
			return errors.New("choose a folder outside the Workspace and backup")
		}
	}
	stage, err := os.MkdirTemp(parent, ".rolecall-copy-")
	if err != nil {
		return err
	}
	defer func() { _ = os.RemoveAll(stage) }()
	if err = copyFiles(stage); err != nil {
		return tooLong(err)
	}
	// For what was written after the rest was synced.
	if err = (osFiles{}).SyncDir(stage); err != nil {
		return err
	}
	if err = atStep(dest, stepPublishing); err != nil {
		return err
	}
	if err = publishNew(stage, dest); err != nil {
		return tooLong(err)
	}
	if err = reachable(dest); err == nil {
		err = osFiles{}.SyncDir(parent)
	}
	if err != nil {
		// Taken back, so that no later try takes it for one that is on disk.
		return errors.Join(tooLong(err), publishNew(dest, stage))
	}
	return nil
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

// restoreSealed copies a backup that has no list, whose seal covers everything it holds. The
// seal and the database are checked against the names the backup was saved with, whatever
// this system can call them: the ones on this disk, or else those with what WSL moved put back.
func restoreSealed(source, stage string, seal []byte, report *RestoreReport) error {
	if !windowsNames {
		if _, err := workspaceFiles(source, stage, sealedNames...); err != nil {
			return err
		}
		return verifyCopy(stage, seal)
	}
	source = verbatim(source)
	found, err := workspaceFiles(source, "", sealedNames...)
	if err != nil {
		return err
	}
	nameOf := slashName
	if backupDigest(found) != string(seal) {
		nameOf = func(rel string) string { return writtenName(slashName(rel)) }
	}
	var names []string
	for rel := range found {
		names = append(names, nameOf(rel))
	}
	to := restoreNames(names)
	names = append(workspaceNames(), sealedNames...)
	_, err = copyWorkspaceFiles(source, stage, func(rel string) string {
		return filepath.FromSlash(to[nameOf(rel)])
	}, names...)
	if err != nil {
		return err
	}
	// Read back, under the names the files had.
	staged, err := workspaceFiles(stage, "", sealedNames...)
	if err != nil {
		return err
	}
	from := map[string]string{}
	for name, as := range to {
		from[as] = name
	}
	files := map[string][sha256.Size]byte{}
	for rel, sum := range staged {
		name := filepath.FromSlash(from[slashName(rel)])
		if strings.HasSuffix(rel, string(filepath.Separator)) {
			name += string(filepath.Separator)
		}
		files[name] = sum
	}
	report.Renamed = renamed(to)
	return checkCopied(stage, files, seal)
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
		return errors.New("backup is damaged or incomplete")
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
	if err := checkDatabase(db, true); err != nil {
		return err
	}
	if err := checkIntegrity(db); err != nil {
		return err
	}
	wrong, err := mismatches(db, files)
	if err != nil || len(wrong) == 0 {
		return err
	}
	if wrong[0].browser {
		return fmt.Errorf("missing or damaged browser submission file: %s", wrong[0].path)
	}
	return fmt.Errorf("missing or damaged submitted file, Document version or imported Resume: %s", wrong[0].path)
}

// mismatch is one file that is not as the database records it.
type mismatch struct {
	path    string
	browser bool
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

// A confirmation can stop after publishing sent/ but before recording Applied.
// In either location the exact approved uploads must still be recoverable.
func submissionMismatches(db *sql.DB, files map[string][sha256.Size]byte) (wrong []mismatch, _ error) {
	var exists bool
	if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='browser_submissions')").Scan(&exists); err != nil || !exists {
		return nil, err
	}
	rows, err := db.Query(`SELECT a.folder,b.attempt,b.resume,b.letter,b.manifest
 FROM browser_submissions b JOIN applications a ON a.id=b.application_id`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var folder, attempt string
		var resume, letter, manifest []byte
		if err := rows.Scan(&folder, &attempt, &resume, &letter, &manifest); err != nil {
			return nil, err
		}
		dir := filepath.Join(folder, submissionPrefix+attempt)
		sent := filepath.Join(folder, sentDir)
		if _, published := files[sent+string(filepath.Separator)]; published && manifest != nil {
			dir = sent
		}
		for name, want := range map[string][]byte{"out/Resume.pdf": resume, "out/Cover Letter.pdf": letter, sentManifest: manifest} {
			if want == nil {
				continue
			}
			path := filepath.Join(dir, name)
			if got, ok := files[path]; !ok || !bytes.Equal(got[:], want) {
				wrong = append(wrong, mismatch{path: path, browser: true})
			}
		}
	}
	return wrong, rows.Err()
}
