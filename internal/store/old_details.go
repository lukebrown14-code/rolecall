package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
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

// valuesInFull are how a whole value on one line reads, by what it starts with. A comment may
// follow it.
var valuesInFull = map[byte]*regexp.Regexp{
	'\'': regexp.MustCompile(`^'([^']|'')*'(\s+#.*)?$`),
	'[':  regexp.MustCompile(`^\[.*\](\s+#.*)?$`),
	'{':  regexp.MustCompile(`^\{.*\}(\s+#.*)?$`),
}

// blockIndicator starts a block of text on the lines that follow.
var blockIndicator = regexp.MustCompile(`^[|>][1-9+-]*(\s+#.*)?$`)

// unusedValue checks raw, the text after a key Rolecall does not use, and reports whether the
// indented lines that follow are its value. A value that is not whole is an error: what
// follows it may be the rest of the record.
func unusedValue(raw string) (block bool, err error) {
	v := strings.TrimSpace(raw)
	if v == "" || strings.HasPrefix(v, "#") || blockIndicator.MatchString(v) {
		return true, nil
	}
	whole := valuesInFull[v[0]]
	if v[0] == '"' {
		_, err = scalar(raw)
	} else if whole != nil && !whole.MatchString(v) {
		err = errors.New("invalid value: its quote or bracket is not closed, or text follows it")
	}
	return false, err
}

// nearUsedKey is the key Rolecall reads that key is one typing mistake from, or "": one letter
// left out, added or changed, or two letters swapped.
func nearUsedKey(key string) string {
	for _, used := range append([]string{formSchemaKey, keyTrack, keyContacts, keyLegacyContact, keyStatusLog, keyNextStep}, applicationColumns...) {
		if oneMistake(key, used) {
			return used
		}
	}
	return ""
}

func oneMistake(a, b string) bool {
	if len(a) > len(b) {
		a, b = b, a
	}
	i := 0
	for i < len(a) && a[i] == b[i] {
		i++
	}
	switch {
	case len(b)-len(a) == 1:
		return a[i:] == b[i+1:]
	case len(a) != len(b) || i == len(a):
		return false
	case a[i+1:] == b[i+1:]:
		return true
	}
	return i+1 < len(a) && a[i] == b[i+1] && a[i+1] == b[i] && a[i+2:] == b[i+2:]
}

// importNotes is what an import did that its records do not say.
type importNotes struct {
	// Tracks are those a record names and workspace.json did not list.
	Tracks []string `json:"tracks,omitempty"`
	// Folders are those under jobs/ with no meta.yml, by their path in the Workspace.
	Folders []string `json:"folders,omitempty"`
	// Files are each meta.yml with lines Rolecall does not use, by its path in the Workspace.
	Files []string `json:"files,omitempty"`
}

// An import writes its notes with its records, so that the Owner is told even when the open
// stops before the notice of it is recorded. They go into that record once it is written
// (writeOpened). Until then they are a preference, under a name no setting of the Owner's has,
// whose number the application_id gives, as it does for the record (firstOpenKey).
const notedByImport = openedByV1 + 0x100

func importNotesKey(number int64) string {
	return fmt.Sprintf("rolecall_import_notes-%d", number)
}

func (n importNotes) write(tx *sql.Tx) error {
	if len(n.Tracks) == 0 && len(n.Folders) == 0 && len(n.Files) == 0 {
		return nil
	}
	b, err := json.Marshal(n)
	if err != nil {
		return err
	}
	number := int64(1)
	for ; ; number++ {
		var taken bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM preferences WHERE name=?)", importNotesKey(number)).Scan(&taken); err != nil {
			return err
		}
		if !taken {
			break
		}
	}
	if number > mostFirstOpenKeys {
		return errors.New("no preference is free for what the import did")
	}
	if _, err := tx.Exec("INSERT INTO preferences VALUES(?,?)", importNotesKey(number), string(b)); err != nil {
		return err
	}
	_, err = tx.Exec(fmt.Sprintf("PRAGMA application_id=%d", notedByImport+number))
	return err
}

// importNotesKeyIn is the preference in the database that holds the notes of an import no
// first open has recorded yet, or "" when it has none.
func importNotesKeyIn(db queryRower) (string, error) {
	var id int64
	if err := db.QueryRow("PRAGMA application_id").Scan(&id); err != nil {
		return "", err
	}
	if number := id - notedByImport; number > 0 && number <= mostFirstOpenKeys {
		return importNotesKey(number), nil
	}
	return "", nil
}

// pendingImportNotes are those notes and the preference that holds them, or nil and "".
func pendingImportNotes(db queryRower) (*importNotes, string, error) {
	key, err := importNotesKeyIn(db)
	if err != nil || key == "" {
		return nil, "", err
	}
	var raw string
	var notes importNotes
	if err := db.QueryRow("SELECT value FROM preferences WHERE name=?", key).Scan(&raw); errors.Is(err, sql.ErrNoRows) {
		return nil, "", nil
	} else if err != nil {
		return nil, "", err
	}
	if err := json.Unmarshal([]byte(raw), &notes); err != nil {
		return nil, "", err
	}
	return &notes, key, nil
}

// unlistedTracks are the Tracks the records under jobs/ name that listed does not have, in the
// order of their folders. A record that cannot be read, or a name no Track may have, is left
// for the import of that record to refuse.
func (s *Store) unlistedTracks(listed []string) ([]string, error) {
	dirs, err := s.legacyFolders()
	if err != nil {
		return nil, err
	}
	all := slices.Clone(listed)
	for _, dir := range dirs {
		data, err := readRegular(filepath.Join(dir, metaFile))
		if err != nil {
			continue
		}
		if a := readApplication(dir, data); a.Malformed == nil && !slices.Contains(all, a.Track) && ValidTrackName(a.Track, all) == nil {
			all = append(all, a.Track)
		}
	}
	return all[len(listed):], nil
}

// addTrack lists name, which ValidTrackName takes, at position after the listed Tracks.
func addTrack(tx *sql.Tx, name string, position int) error {
	if _, err := tx.Exec("INSERT INTO tracks(id,name,position) VALUES("+newTrackID+",?,?)", name, position); err != nil {
		return err
	}
	// A workspace.json with no tracks list leaves no setting to read them by.
	_, err := tx.Exec("INSERT INTO preferences VALUES(?,'[]') ON CONFLICT(name) DO NOTHING", settingTracks)
	return err
}

// hiddenOrReserved reports a folder under jobs/ that is not the Owner's to look for an
// Application in: the archive, the manual Sweep records and dot-folders.
func hiddenOrReserved(track, folder string) bool {
	return isNonTrack(track) || strings.HasPrefix(folder, ".")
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
		if !track.IsDir() {
			continue
		}
		folders, err := os.ReadDir(filepath.Join(jobs, track.Name()))
		if err != nil {
			return nil, err
		}
		for _, folder := range folders {
			dir := filepath.Join(jobs, track.Name(), folder.Name())
			if !folder.IsDir() || hiddenOrReserved(track.Name(), folder.Name()) || slices.Contains(recorded, dir) {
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
