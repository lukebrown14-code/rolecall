package store

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// Keep the packet itself on disk. Pin every file, including attachments,
// manifest and PDFs, to the bytes that were present at import or submission.
func (s *Store) indexSent(tx *sql.Tx, folder string, id int64) error {
	return s.indexSentFiles(tx, folder, id, false)
}

// indexSentFiles pins the files in sent/. With listed, only those that its manifest lists and the
// manifest itself: anything else there was not sent.
func (s *Store) indexSentFiles(tx *sql.Tx, folder string, id int64, listed bool) error {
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
	files, err := readSent(dir)
	if err != nil {
		return err
	}
	var entries []map[string]string
	if _, ok := files[sentManifest]; ok || listed {
		data, err := readRegular(filepath.Join(dir, sentManifest))
		if err != nil {
			return err
		}
		if entries, err = manifestEntries(data); err != nil {
			return err
		}
	}
	for _, entry := range entries {
		size, ok := wholeNumber(entry["bytes"])
		actual, found := files[entry["path"]]
		if !ok || !found || size != actual.size {
			return fmt.Errorf("missing or incomplete sent file %q", entry["path"])
		}
	}
	if listed {
		maps.DeleteFunc(files, func(name string, _ frozenFile) bool {
			return name != sentManifest && !slices.ContainsFunc(entries, func(e map[string]string) bool { return e["path"] == name })
		})
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		sum := files[name].sum
		if _, err := tx.Exec("INSERT INTO application_sent_files(application_id,path,digest) VALUES(?,?,?)",
			id, s.relativePath(filepath.Join(dir, filepath.FromSlash(name))), sum[:]); err != nil {
			return err
		}
	}
	return nil
}

// manifestEntries is the files a sent manifest lists, their paths relative to sent/.
func manifestEntries(data []byte) ([]map[string]string, error) {
	var entries []map[string]string
	for line := range strings.SplitSeq(string(data), "\n") {
		raw, ok := strings.CutPrefix(line, "  - ")
		if !ok {
			continue
		}
		entry, _, err := parseFlow(raw)
		if err != nil {
			return nil, err
		}
		entries = append(entries, entry)
	}
	return entries, nil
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
