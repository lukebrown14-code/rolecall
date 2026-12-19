package store

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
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

// Backup takes a SQLite snapshot and copies managed files under one writer lock.
func (s *Store) Backup(dest string) error {
	if s.applications == nil || s.settingsDB == nil {
		return errors.New("open a complete Workspace before backing up")
	}
	return s.exclusively(func(s *Store) error {
		return publishCopy([]string{s.root}, dest, func(stage string) error {
			db := filepath.Join(stage, databaseName)
			if _, err := s.applications.Exec("VACUUM INTO ?", db); err != nil {
				return err
			}
			if err := os.Chmod(db, privateFileMode); err != nil {
				return err
			}
			// The recovery directory marks the copy as imported, so a later
			// database loss is refused rather than re-imported.
			files, err := workspaceFiles(s.root, stage, ".versions", resumeSourcesDir, originalDir)
			if err != nil {
				return err
			}
			// External editors do not take the Workspace lock.
			current, err := workspaceFiles(s.root, "", ".versions", resumeSourcesDir, originalDir)
			if err != nil {
				return err
			}
			if !maps.Equal(files, current) {
				return errors.New("Workspace files changed during backup. Retry after saving edits")
			}
			return verifyCopy(stage, nil)
		})
	})
}

// RestoreBackup publishes a separate Workspace without opening the active one.
func RestoreBackup(source, dest string, protected ...string) error {
	if !filepath.IsAbs(source) {
		return errors.New("enter the full path of the backup folder")
	}
	return publishCopy(append(protected, source), dest, func(stage string) error {
		seal, err := readRegular(filepath.Join(source, backupSeal))
		if err != nil {
			return fmt.Errorf("expected a Rolecall backup folder: %w", err)
		}
		_, err = workspaceFiles(source, stage, ".versions", resumeSourcesDir, databaseName, originalDir)
		if err != nil {
			return err
		}
		return verifyCopy(stage, seal)
	})
}

func publishCopy(protected []string, dest string, copyFiles func(string) error) error {
	if !filepath.IsAbs(dest) {
		return errors.New("choose an absolute path for a new folder")
	}
	dest = filepath.Clean(dest)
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
		return err
	}
	if err = os.Rename(stage, dest); err != nil {
		return err
	}
	return osFiles{}.SyncDir(parent)
}

// A nil seal creates a backup. Restore verifies the staged bytes against the
// existing seal before opening the database, leaving the backup untouched.
func verifyCopy(stage string, seal []byte) error {
	files, err := workspaceFiles(stage, "", ".versions", resumeSourcesDir, databaseName, originalDir)
	if err != nil {
		return err
	}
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
	return atomicWrite(nil, filepath.Join(stage, backupSeal), []byte(digest), privateFileMode)
}

func validateSnapshot(db *sql.DB, files map[string][sha256.Size]byte) error {
	if err := checkDatabase(db, true); err != nil {
		return err
	}
	if err := checkIntegrity(db); err != nil {
		return err
	}
	if err := validateSubmissionFiles(db, files); err != nil {
		return err
	}
	rows, err := db.Query(`SELECT path,digest FROM application_sent_files
 UNION ALL SELECT '.versions/' || application_id || '/' || lower(hex(digest)), digest
 FROM document_versions WHERE pending=0
 UNION ALL SELECT '` + resumeSourcesDir + `/' || path, NULL FROM resume_sources`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var path string
		var want []byte
		if err := rows.Scan(&path, &want); err != nil {
			return err
		}
		got, ok := files[filepath.FromSlash(path)]
		if !ok || (want != nil && !bytes.Equal(got[:], want)) {
			return fmt.Errorf("missing or damaged submitted file, Document version or imported Resume: %s", path)
		}
	}
	return rows.Err()
}

// A confirmation can stop after publishing sent/ but before recording Applied.
// In either location the exact approved uploads must still be recoverable.
func validateSubmissionFiles(db *sql.DB, files map[string][sha256.Size]byte) error {
	var exists bool
	if err := db.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE name='browser_submissions')").Scan(&exists); err != nil || !exists {
		return err
	}
	rows, err := db.Query(`SELECT a.folder,b.attempt,b.resume,b.letter,b.manifest
 FROM browser_submissions b JOIN applications a ON a.id=b.application_id`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var folder, attempt string
		var resume, letter, manifest []byte
		if err := rows.Scan(&folder, &attempt, &resume, &letter, &manifest); err != nil {
			return err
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
				return fmt.Errorf("missing or damaged browser submission file: %s", path)
			}
		}
	}
	return rows.Err()
}
