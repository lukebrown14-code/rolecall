package store

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// What an import of a Workspace from before the database does not put in its records, and
// keeps for the Owner instead (#636): the lines of meta.yml that Rolecall does not use, the
// Tracks it added and the folders it left out.

// usedKey reports a meta.yml key Rolecall reads. Every other key is the Owner's.
func usedKey(key string) bool {
	switch key {
	case formSchemaKey, keyTrack, keyContacts, keyLegacyContact, keyStatusLog, keyNextStep:
		return true
	}
	return slices.Contains(applicationColumns, key)
}

// unusedDate reports a followed_up value that is not a date, which reads as unset.
func unusedDate(key, raw string) bool {
	v, err := scalar(raw)
	return key == keyFollowedUp && (err != nil || v != "" && readFollowedUp(v) == "")
}

// oldDetails are the lines of the meta.yml text meta that Rolecall does not use, word for
// word: each key it does not know with the indented lines under it, and a followed_up that
// is not a date.
func oldDetails(meta []byte) []string {
	var found, blanks []string
	keeping := false
	text := strings.TrimPrefix(string(meta), "\ufeff") // an Editor may add one
	for _, line := range strings.Split(strings.TrimSuffix(text, "\n"), "\n") {
		line = strings.TrimSuffix(line, "\r")
		switch {
		case blank(line):
			// Part of a block only when more of it follows.
			blanks = append(blanks, line)
			continue
		case strings.HasPrefix(line, "#"):
			continue
		case strings.HasPrefix(line, " ") || strings.HasPrefix(line, "\t"):
			if keeping {
				found = append(append(found, blanks...), line)
			}
		default:
			key, raw, ok := strings.Cut(line, ":")
			keeping = !ok || !usedKey(key) || unusedDate(key, raw)
			if keeping {
				found = append(found, line)
			}
		}
		blanks = nil
	}
	return found
}

// OldDetails are the lines of the meta.yml in the Application folder that Rolecall does not
// use, read from the file as it is now. An import leaves that file as it was, and nothing in
// Rolecall writes it, so this is nil for an Application made since.
func (s *Store) OldDetails(folder string) ([]string, error) {
	if err := s.application(folder); err != nil {
		return nil, err
	}
	data, err := readRegular(filepath.Join(folder, metaFile))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return oldDetails(data), nil
}

// importNotesKey is the preference an import writes with its records, so that the Owner is
// told of what it did even when the open stops before the notice of it is recorded. It is no
// setting, so no settings read holds it.
const importNotesKey = "rolecall_import_notes"

type importNotes struct {
	// Tracks are those a record names and workspace.json did not list.
	Tracks []string `json:"tracks,omitempty"`
	// Folders are those under jobs/ with no meta.yml, by their path in the Workspace.
	Folders []string `json:"folders,omitempty"`
}

func (n importNotes) write(tx *sql.Tx) error {
	if len(n.Tracks) == 0 && len(n.Folders) == 0 {
		return nil
	}
	b, err := json.Marshal(n)
	if err != nil {
		return err
	}
	_, err = tx.Exec("INSERT INTO preferences VALUES(?,?)", importNotesKey, string(b))
	return err
}

func (s *Store) readImportNotes() (notes importNotes) {
	var raw []byte
	if s.db.QueryRow("SELECT value FROM preferences WHERE name=?", importNotesKey).Scan(&raw) != nil ||
		json.NewDecoder(bytes.NewReader(raw)).Decode(&notes) != nil {
		return importNotes{}
	}
	return notes
}

// addTrack lists name, which ValidTrackName takes, after the listed Tracks.
func addTrack(tx *sql.Tx, name string, listed []string) error {
	if _, err := tx.Exec("INSERT INTO tracks(id,name,position) VALUES("+newTrackID+",?,?)", name, len(listed)); err != nil {
		return err
	}
	// A workspace.json with no tracks list leaves no setting to read them by.
	_, err := tx.Exec("INSERT INTO preferences VALUES(?,'[]') ON CONFLICT(name) DO NOTHING", settingTracks)
	return err
}

// foldersWithoutRecord are the folders under jobs/ that are no Application: they have no
// meta.yml, and no record in the database. Links are not followed.
func (s *Store) foldersWithoutRecord() ([]string, error) {
	recorded, err := s.applicationFolders()
	if err != nil {
		return nil, err
	}
	jobs := filepath.Join(s.root, jobsSegment)
	if err := s.unlinked(jobs); err != nil {
		return nil, err
	}
	tracks, err := os.ReadDir(jobs)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var found []string
	for _, track := range tracks {
		if !track.IsDir() || track.Name() == ManualSweepsDir {
			continue
		}
		folders, err := os.ReadDir(filepath.Join(jobs, track.Name()))
		if err != nil {
			return nil, err
		}
		for _, folder := range folders {
			dir := filepath.Join(jobs, track.Name(), folder.Name())
			if !folder.IsDir() || slices.Contains(recorded, dir) {
				continue
			}
			if _, err := os.Lstat(filepath.Join(dir, metaFile)); errors.Is(err, fs.ErrNotExist) {
				found = append(found, s.relativePath(dir))
			} else if err != nil {
				return nil, err
			}
		}
	}
	return found, nil
}
