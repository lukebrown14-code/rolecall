package store

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"reflect"
	"slices"
	"unicode/utf8"

	_ "modernc.org/sqlite"
)

const trackSettingsSchema = trackDiscoverySchema + trackPositioningSchema + searchPreferencesSchema

const settingsSchema = trackSchema + `
CREATE TABLE preferences (
 name TEXT PRIMARY KEY,
 value TEXT NOT NULL CHECK(json_valid(value))
) STRICT;
CREATE TABLE setting_items (
 preference TEXT NOT NULL REFERENCES preferences(name) ON DELETE CASCADE,
 position INTEGER NOT NULL CHECK(position>=0),
 name TEXT,
 value TEXT NOT NULL CHECK(json_valid(value)),
 PRIMARY KEY(preference,position), UNIQUE(preference,name)
) STRICT;
`

// MigrateSettingsSQLite imports a disposable Workspace copy. Schema creation
// and verification share the transaction, so failed imports can be retried.
func MigrateSettingsSQLite(root string) error {
	s, err := openFolder(root, nil)
	if err != nil {
		return err
	}
	return s.exclusively(func(locked *Store) error { return locked.importSettings() })
}

func (s *Store) importSettings() error {
	root := s.root
	path := filepath.Join(root, legacyWorkspaceFile)
	if err := s.unlinked(path); err != nil {
		return err
	}
	w, err := readWorkspace(root)
	if err != nil {
		return stopImport(path, err)
	}
	ws := settingsFrom(w)
	if ws.Err != nil {
		return stopImport(path, ws.Err)
	}
	if _, err = strictSearchRules(w.Values[settingSearchRules], w.Values[settingSources]); err != nil {
		return stopImport(path, err)
	}
	if err = ValidTrackList(ws.Tracks); err != nil {
		return stopImport(path, err)
	}
	if err = createDatabaseFile(root); err != nil {
		return err
	}
	db, err := workspaceDB(root)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	// Create the current table before the version-1 IF NOT EXISTS definition.
	if _, err = tx.Exec(settingsSchema + skippedAdsSchema + trackSettingsSchema); err != nil {
		return err
	}
	if w.Raw != nil {
		if err = checkSettingsJSON(tx, w.Raw); err != nil {
			return stopImport(path, err)
		}
	}
	existing, err := settingsTracks(tx)
	if err != nil {
		return err
	}
	if len(existing) > 0 && !slices.Equal(existing, ws.Tracks) {
		return errors.New("tracks disagree with workspace.json")
	}
	for _, key := range w.Keys {
		if err = putSetting(tx, key, w.Values[key]); err != nil {
			return stopImport(path, fmt.Errorf("%s: %w", key, err))
		}
	}
	if err = importProfile(tx, s); err != nil {
		return err
	}
	got, err := sqliteWorkspace(tx, root)
	if err != nil {
		return err
	}
	if w.Raw != nil && !sameSettingsJSON(w.Raw, got.Raw) {
		return errors.New("settings verification failed")
	}
	// The Tracks the records name come before the role catalogue, which may name them too.
	added, err := s.unlistedTracks(ws.Tracks)
	if err != nil {
		return err
	}
	for i, name := range added {
		if err = addTrack(tx, name, len(ws.Tracks)+i); err != nil {
			return err
		}
	}
	if err = importCatalogue(tx, s); err != nil {
		return stopImport(filepath.Join(root, jobsSegment, "roles.json"), err)
	}
	return tx.Commit()
}

func (s *Store) readWorkspace() (workspace, error) {
	if !s.Imported() {
		return readWorkspace(s.root)
	}
	var w workspace
	err := s.inTx(func(s *Store) (err error) {
		w, err = sqliteWorkspace(s.tx, s.root)
		return err
	})
	return w, err
}

// inTx runs fn in one transaction, which every read and write of the settings through the
// Store it is given joins. An error undoes all of it.
func (s *Store) inTx(fn func(*Store) error) error {
	if s.tx != nil {
		return fn(s)
	}
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	held := *s
	held.tx = tx
	if err := fn(&held); err != nil {
		return err
	}
	return tx.Commit()
}

func settingsTracks(tx *sql.Tx) ([]string, error) {
	rows, err := tx.Query("SELECT name FROM tracks ORDER BY position")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	names := []string{}
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			return nil, err
		}
		names = append(names, name)
	}
	return names, rows.Err()
}

// Store one item per rule, Search area field or Source. Empty containers
// preserve the distinction between unset, empty and legacy platform maps.
func putSetting(tx *sql.Tx, key string, value json.RawMessage) error {
	var items []json.RawMessage
	var names []string
	switch key {
	case settingTracks:
		var names []string
		if err := json.Unmarshal(value, &names); err != nil {
			return err
		}
		if err := syncSettingsTracks(tx, names); err != nil {
			return err
		}
		value = json.RawMessage("[]")
	case settingSources, settingSearchRules, settingSearchArea:
		if key == settingSources && bytes.HasPrefix(bytes.TrimSpace(value), []byte("[")) {
			if err := json.Unmarshal(value, &items); err != nil {
				return err
			}
			if _, _, err := readRegistry(items); err != nil {
				return err
			}
			if len(decodeSources(value)) != len(items) {
				return errors.New("invalid Source")
			}
			value = json.RawMessage("[]")
		} else {
			if key == settingSources {
				if _, err := readPlatformTargets(value); err != nil {
					return err
				}
			}
			keys, values, err := orderedObject(value)
			if err != nil {
				return err
			}
			names = keys
			for _, k := range keys {
				items = append(items, values[k])
			}
			value = json.RawMessage("{}")
		}
	}
	if _, err := tx.Exec("INSERT INTO preferences VALUES(?,?)", key, string(value)); err != nil {
		return err
	}
	for i, item := range items {
		var name any
		if names != nil {
			name = names[i]
		}
		if _, err := tx.Exec("INSERT INTO setting_items VALUES(?,?,?,?)", key, i, name, string(item)); err != nil {
			return err
		}
	}
	return nil
}

// newTrackID is the SQL for a new Track's id. A random one is not handed out again, as
// SQLite's next row id can be, so it says whether a Track is the one a change was made to.
// It is never 0, which the unique indexes of the search preferences take for every Track.
const newTrackID = "((random() & 9007199254740990) + 1)"

func syncSettingsTracks(tx *sql.Tx, names []string) error {
	old, err := settingsTracks(tx)
	if err != nil || slices.Equal(old, names) {
		return err
	}
	if _, err = tx.Exec("UPDATE tracks SET position=position+?", len(old)+len(names)); err != nil {
		return err
	}
	for i, name := range names {
		if _, err = tx.Exec(`INSERT INTO tracks(id,name,position) VALUES(`+newTrackID+`,?,?)
 ON CONFLICT(name) DO UPDATE SET position=excluded.position, revision=revision+1`, name, i); err != nil {
			return err
		}
	}
	_, err = tx.Exec("DELETE FROM tracks WHERE position>=?", len(names))
	return err
}

func sqliteWorkspace(tx *sql.Tx, root string) (workspace, error) {
	w := workspace{Path: filepath.Join(root, databaseName), Values: map[string]json.RawMessage{}}
	hidden := []any{settingsHistoryKey, settingsHistoryKey, sourceConfirmationsKey, sourceReadsKey, settingsHistoryKey}
	if key, err := firstOpenKeyIn(tx); err != nil {
		return w, err
	} else if key != "" {
		hidden[1] = key
	}
	if key, err := importNotesKeyIn(tx); err != nil {
		return w, err
	} else if key != "" {
		hidden[4] = key
	}
	rows, err := tx.Query(`SELECT p.name, CASE
 WHEN p.name='tracks' THEN (SELECT json_group_array(name ORDER BY position) FROM tracks)
 WHEN count(i.position)=0 THEN p.value
 WHEN p.value='[]' THEN json_group_array(json(i.value) ORDER BY i.position)
 ELSE json_group_object(i.name,json(i.value) ORDER BY i.position)
 END FROM preferences p LEFT JOIN setting_items i ON p.name=i.preference
 WHERE p.name NOT IN (?,?,?,?,?)
 GROUP BY p.name ORDER BY p.name`, hidden...)
	if err != nil {
		return w, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var key string
		var value []byte
		if err = rows.Scan(&key, &value); err != nil {
			return w, err
		}
		w.Keys = append(w.Keys, key)
		w.Values[key] = value
	}
	if err = rows.Err(); err != nil {
		return w, err
	}
	w.Raw, err = json.Marshal(w.Values)
	return w, err
}

func (s *Store) changeSetting(key string, value json.RawMessage) error {
	return s.changeSettings(map[string]json.RawMessage{key: value})
}

// changeSettings writes several keys in one transaction, so a pair of values that only make
// sense together never lands by halves.
func (s *Store) changeSettings(values map[string]json.RawMessage) error {
	return s.inTx(func(s *Store) error {
		w, err := sqliteWorkspace(s.tx, s.root)
		if err != nil {
			return err
		}
		if s.workspaceChanged(w) {
			return ErrWorkspaceChanged
		}
		for _, key := range slices.Sorted(maps.Keys(values)) {
			if err = s.replaceSetting(s.tx, key, w.Values[key], values[key]); err != nil {
				return err
			}
		}
		return nil
	})
}

func sameSettingsJSON(a, b []byte) bool {
	var left, right any
	for _, v := range []struct {
		raw  []byte
		dest *any
	}{{a, &left}, {b, &right}} {
		d := json.NewDecoder(bytes.NewReader(v.raw))
		d.UseNumber()
		if d.Decode(v.dest) != nil {
			return false
		}
	}
	return reflect.DeepEqual(left, right)
}

// Reject ambiguous objects before decoding maps can silently discard a value.
func checkSettingsJSON(tx *sql.Tx, data []byte) error {
	if !utf8.Valid(data) || !json.Valid(data) {
		return errors.New("invalid JSON")
	}
	var duplicate bool
	if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM json_tree(?) GROUP BY parent,key HAVING count(*)>1)`, string(data)).Scan(&duplicate); err != nil {
		return err
	}
	if duplicate {
		return errors.New("duplicate JSON key")
	}
	return nil
}
