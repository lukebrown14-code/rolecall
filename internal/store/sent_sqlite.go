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
// manifest and PDFs, to the bytes that were present at import.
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
		return notSentFolder(dir)
	}
	files, err := readSent(dir)
	if err != nil {
		return err
	}
	if err := checkManifest(dir, files); err != nil {
		return err
	}
	if listed {
		manifest := filepath.Join(dir, sentManifest)
		data, err := readRegular(manifest)
		if err != nil {
			return err
		}
		entries, err := manifestEntries(manifest, data)
		if err != nil {
			return err
		}
		maps.DeleteFunc(files, func(name string, _ frozenFile) bool {
			return name != sentManifest && !slices.ContainsFunc(entries, func(e manifestEntry) bool { return e.path == name })
		})
	}
	return s.recordPacket(tx, folder, id, files)
}

// recordPacket records files as those of sent/.
func (s *Store) recordPacket(tx *sql.Tx, folder string, id int64, files map[string]frozenFile) error {
	for _, name := range slices.Sorted(maps.Keys(files)) {
		sum := files[name].sum
		if _, err := tx.Exec("INSERT INTO application_sent_files(application_id,path,digest) VALUES(?,?,?)",
			id, s.relativePath(filepath.Join(folder, sentDir, filepath.FromSlash(name))), sum[:]); err != nil {
			return err
		}
	}
	return nil
}

func notSentFolder(path string) error {
	return &advised{err: errors.New("sent is not a folder"), path: path, do: "Move that file out of the Application's folder"}
}

// checkManifest refuses the sent copy in dir, which has files, when its manifest lists one that
// is not there or has another size. A copy without a manifest passes.
func checkManifest(dir string, files map[string]frozenFile) error {
	if _, ok := files[sentManifest]; !ok {
		return nil
	}
	manifest := filepath.Join(dir, sentManifest)
	data, err := readRegular(manifest)
	if err != nil {
		return err
	}
	entries, err := manifestEntries(manifest, data)
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if actual, found := files[entry.path]; !found || entry.size != actual.size {
			return &advised{err: fmt.Errorf("missing or incomplete sent file %q", entry.path), path: manifest, line: entry.line,
				do: "Put that file back in sent/ as it was sent, from a copy or a backup"}
		}
	}
	return nil
}

// manifestEntry is one file a sent manifest lists, its path relative to sent/, on line.
type manifestEntry struct {
	path       string
	size, line int
}

// manifestEntries is the files listed in data, the sent manifest at manifest.
func manifestEntries(manifest string, data []byte) ([]manifestEntry, error) {
	var entries []manifestEntry
	for n, line := range strings.Split(string(data), "\n") {
		raw, ok := strings.CutPrefix(line, "  - ")
		if !ok {
			continue
		}
		entry, _, err := parseFlow(raw)
		if err != nil {
			return nil, &advised{err: err, path: manifest, line: n + 1, do: fixLine}
		}
		size, ok := wholeNumber(entry["bytes"])
		if !ok || entry["path"] == "" {
			return nil, &advised{err: errors.New("a sent file needs a path and its size in bytes"), path: manifest, line: n + 1, do: fixLine}
		}
		entries = append(entries, manifestEntry{path: entry["path"], size: size, line: n + 1})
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

// registerSent records the packet that publishSent returned.
func (s *Store) registerSent(folder string, packet map[string]frozenFile) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err = s.registerPacket(tx, folder, packet); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) registerPacket(tx *sql.Tx, folder string, packet map[string]frozenFile) error {
	var id int64
	if err := tx.QueryRow("SELECT id FROM applications WHERE folder=?", s.relativePath(folder)).Scan(&id); err != nil {
		return err
	}
	return s.recordPacket(tx, folder, id, packet)
}
