package store

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"unicode/utf8"

	_ "modernc.org/sqlite"
)

const settingsSources = "sources"

const settingsSchema = `
CREATE TABLE IF NOT EXISTS tracks (id INTEGER PRIMARY KEY, name TEXT NOT NULL UNIQUE CHECK(trim(name) <> ''), position INTEGER NOT NULL UNIQUE CHECK(position >= 0), revision INTEGER NOT NULL DEFAULT 1 CHECK(revision >= 1)) STRICT;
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

func settingsDatabase(root string) (*sql.DB, error) {
	path, err := filepath.Abs(filepath.Join(root, "rolecall.sqlite"))
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s: expected regular file", path)
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: "mode=rw&_pragma=foreign_keys(1)&_pragma=recursive_triggers(1)"}
	return sql.Open("sqlite", u.String())
}

// MigrateSettingsSQLite imports a disposable Workspace copy. Schema creation
// and verification share the transaction, so failed imports can be retried.
func MigrateSettingsSQLite(root string) error {
	s, err := Open(root)
	if err != nil {
		return err
	}
	return s.exclusively(func(locked *Store) error { return locked.importSettings() })
}

func (s *Store) importSettings() error {
	root := s.root
	path := filepath.Join(root, "workspace.json")
	if err := s.unlinked(path); err != nil {
		return err
	}
	w, err := readWorkspace(root)
	if err != nil {
		return err
	}
	ws := settingsFrom(w)
	if ws.Err != nil {
		return ws.Err
	}
	if _, err = strictSearchRules(w.Values["search_rules"], w.Values[settingsSources]); err != nil {
		return err
	}
	if err = ValidTrackList(ws.Tracks); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(root, "rolecall.sqlite"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, privateFileMode)
	if err == nil {
		if err = f.Close(); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrExist) {
		return err
	}
	db, err := settingsDatabase(root)
	if err != nil {
		return err
	}
	defer func() { _ = db.Close() }()
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.Exec(settingsSchema + trackDiscoverySchema); err != nil {
		return err
	}
	if w.Raw != nil {
		if err = checkSettingsJSON(tx, w.Raw); err != nil {
			return fmt.Errorf("workspace.json: %w", err)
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
			return fmt.Errorf("workspace.json %s: %w", key, err)
		}
	}
	if err = importCatalogue(tx, s); err != nil {
		return err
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
	return tx.Commit()
}

// OpenSettingsSQLite explicitly opens a migrated copy. Open remains file-backed.
func OpenSettingsSQLite(root string) (*Store, func() error, error) {
	s, err := Open(root)
	if err != nil {
		return nil, nil, err
	}
	s.settingsDB, err = settingsDatabase(root)
	if err != nil {
		return nil, nil, err
	}
	if _, err = s.readWorkspace(); err != nil {
		_ = s.settingsDB.Close()
		return nil, nil, err
	}
	// Older preview copies predate Track discovery state.
	if _, err = s.settingsDB.Exec(trackDiscoverySchema); err != nil {
		_ = s.settingsDB.Close()
		return nil, nil, err
	}
	return s, s.settingsDB.Close, nil
}

func (s *Store) readWorkspace() (workspace, error) {
	if s.settingsDB == nil {
		return readWorkspace(s.root)
	}
	tx, err := s.settingsDB.Begin()
	if err != nil {
		return workspace{}, err
	}
	defer func() { _ = tx.Rollback() }()
	return sqliteWorkspace(tx, s.root)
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
	case "tracks":
		var names []string
		if err := json.Unmarshal(value, &names); err != nil {
			return err
		}
		if err := syncSettingsTracks(tx, names); err != nil {
			return err
		}
		value = json.RawMessage("[]")
	case settingsSources, "search_rules", "search_area":
		if key == settingsSources && bytes.HasPrefix(bytes.TrimSpace(value), []byte("[")) {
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
			if key == settingsSources {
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

func syncSettingsTracks(tx *sql.Tx, names []string) error {
	old, err := settingsTracks(tx)
	if err != nil || slices.Equal(old, names) {
		return err
	}
	if _, err = tx.Exec("UPDATE tracks SET position=position+?", len(old)+len(names)); err != nil {
		return err
	}
	for i, name := range names {
		if _, err = tx.Exec(`INSERT INTO tracks(name,position) VALUES(?,?)
 ON CONFLICT(name) DO UPDATE SET position=excluded.position, revision=revision+1`, name, i); err != nil {
			return err
		}
	}
	_, err = tx.Exec("DELETE FROM tracks WHERE position>=?", len(names))
	return err
}

func sqliteWorkspace(tx *sql.Tx, root string) (workspace, error) {
	w := workspace{Path: filepath.Join(root, "rolecall.sqlite"), Values: map[string]json.RawMessage{}}
	rows, err := tx.Query(`SELECT p.name, CASE
 WHEN p.name='tracks' THEN (SELECT json_group_array(name ORDER BY position) FROM tracks)
 WHEN count(i.position)=0 THEN p.value
 WHEN p.value='[]' THEN json_group_array(json(i.value) ORDER BY i.position)
 ELSE json_group_object(i.name,json(i.value) ORDER BY i.position)
 END FROM preferences p LEFT JOIN setting_items i ON p.name=i.preference
 GROUP BY p.name ORDER BY p.name`)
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
	tx, err := s.settingsDB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	w, err := sqliteWorkspace(tx, s.root)
	if err != nil {
		return err
	}
	if s.workspaceChanged(w) {
		return ErrWorkspaceChanged
	}
	if _, err = tx.Exec("DELETE FROM preferences WHERE name=?", key); err != nil {
		return err
	}
	if err = putSetting(tx, key, value); err != nil {
		return err
	}
	return tx.Commit()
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
