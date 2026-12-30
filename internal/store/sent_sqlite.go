package store

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// Keep the packet itself on disk. Pin every file, including attachments,
// manifest and PDFs, to the bytes that were present at import or submission.
func (s *Store) indexSent(tx *sql.Tx, folder string, id int64) error {
	dir := filepath.Join(folder, sentDir)
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("%s is not a sent folder", dir)
	}
	sizes := map[string]int{}
	err = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		data, err := readRegular(path)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		sizes[filepath.ToSlash(rel)] = len(data)
		sum := sha256.Sum256(data)
		_, err = tx.Exec("INSERT INTO application_sent_files(application_id,path,digest) VALUES(?,?,?)", id, s.relativePath(path), sum[:])
		return err
	})
	if err != nil {
		return err
	}
	if _, ok := sizes[sentManifest]; !ok {
		return nil
	}
	data, err := readRegular(filepath.Join(dir, sentManifest))
	if err != nil {
		return err
	}
	for line := range strings.SplitSeq(string(data), "\n") {
		raw, ok := strings.CutPrefix(line, "  - ")
		if !ok {
			continue
		}
		entry, _, err := parseFlow(raw)
		if err != nil {
			return stopImport(filepath.Join(dir, sentManifest), err)
		}
		size, ok := wholeNumber(entry["bytes"])
		actual, found := sizes[entry["path"]]
		if !ok || !found || size != actual {
			return stopImport(filepath.Join(dir, sentManifest), &advised{err: fmt.Errorf("missing or incomplete sent file %q", entry["path"]),
				do: "Put that file back in sent/ as it was sent, from a copy or a backup"})
		}
	}
	return nil
}

func (s *Store) verifySent(f *os.File) error {
	var want []byte
	err := s.db.QueryRow("SELECT digest FROM application_sent_files WHERE path=?", s.relativePath(f.Name())).Scan(&want)
	if err != nil {
		return fmt.Errorf("sent reference: %w", err)
	}
	h := sha256.New()
	if _, err = io.Copy(h, f); err != nil {
		return err
	}
	if !bytes.Equal(h.Sum(nil), want) {
		return errors.New("sent file no longer matches the submitted copy")
	}
	_, err = f.Seek(0, io.SeekStart)
	return err
}

func (s *Store) registerSent(folder string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	var id int64
	if err = tx.QueryRow("SELECT id FROM applications WHERE folder=?", s.relativePath(folder)).Scan(&id); err != nil {
		return err
	}
	if err = s.indexSent(tx, folder, id); err != nil {
		return err
	}
	return tx.Commit()
}
