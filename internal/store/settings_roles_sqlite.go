package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
)

const catalogueSchema = `
CREATE TABLE role_catalogue (
 id INTEGER PRIMARY KEY CHECK(id=1),
 metadata TEXT NOT NULL CHECK(json_valid(metadata))
) STRICT;
CREATE TABLE target_roles (
 id INTEGER PRIMARY KEY,
 track_id INTEGER NOT NULL REFERENCES tracks(id),
 position INTEGER NOT NULL UNIQUE CHECK(position>=0),
 attributes TEXT NOT NULL CHECK(json_valid(attributes)),
 legacy_id TEXT GENERATED ALWAYS AS (json_extract(attributes,'$.id')) STORED UNIQUE NOT NULL
) STRICT;
CREATE TABLE role_aliases (
 role_id INTEGER NOT NULL REFERENCES target_roles(id),
 position INTEGER NOT NULL CHECK(position>=0),
 title TEXT NOT NULL CHECK(trim(title)<>''),
 PRIMARY KEY(role_id,position)
) STRICT;`

func importCatalogue(tx *sql.Tx, s *Store) error {
	if _, err := tx.Exec(catalogueSchema); err != nil {
		return err
	}
	data, path, err := s.RoleCatalogue()
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if err = checkSettingsJSON(tx, data); err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	var doc map[string]json.RawMessage
	var roles []map[string]json.RawMessage
	if json.Unmarshal(data, &doc) != nil || string(doc["version"]) != "1" || json.Unmarshal(doc[rolesKey], &roles) != nil || len(roles) == 0 {
		return fmt.Errorf("%s: invalid role catalogue", path)
	}
	delete(doc, rolesKey)
	meta, err := json.Marshal(doc)
	if err != nil {
		return err
	}
	if _, err = tx.Exec("INSERT INTO role_catalogue VALUES(1,?)", string(meta)); err != nil {
		return err
	}
	for i, role := range roles {
		if err = insertRole(tx, i, role); err != nil {
			return fmt.Errorf("%s: roles[%d]: %w", path, i, err)
		}
	}
	got, err := storedCatalogue(tx)
	if err != nil {
		return err
	}
	if !sameSettingsJSON(data, got) {
		return errors.New("role catalogue verification failed")
	}
	return nil
}

func insertRole(tx *sql.Tx, i int, role map[string]json.RawMessage) error {
	var track, id string
	var titles []string
	if json.Unmarshal(role["track"], &track) != nil || json.Unmarshal(role["id"], &id) != nil || strings.TrimSpace(id) == "" || json.Unmarshal(role["titles"], &titles) != nil || len(titles) == 0 {
		return errors.New("expected role id, Track and titles")
	}
	delete(role, "track")
	delete(role, "titles")
	fields, err := json.Marshal(role)
	if err != nil {
		return err
	}
	var rid int64
	err = tx.QueryRow(`INSERT INTO target_roles(track_id,position,attributes)
 VALUES((SELECT id FROM tracks WHERE name=?),?,?) RETURNING id`, track, i, string(fields)).Scan(&rid)
	if err != nil {
		return &advised{err: fmt.Errorf("the Track %q is not in workspace.json, or the id %q is used twice: %w", track, id, err),
			do: "Add the Track to workspace.json, or correct that file"}
	}
	for pos, title := range titles {
		if _, err = tx.Exec("INSERT INTO role_aliases VALUES(?,?,?)", rid, pos, title); err != nil {
			return err
		}
	}
	return nil
}

const storedRoleJSON = `json_set(r.attributes,'$.track',t.name,'$.titles',
 json((SELECT json_group_array(title ORDER BY position) FROM role_aliases WHERE role_id=r.id)))`

func storedCatalogue(tx *sql.Tx) ([]byte, error) {
	return readStoredCatalogue(tx, false)
}

func readStoredCatalogue(tx *sql.Tx, activeOnly bool) ([]byte, error) {
	var data []byte
	query := `SELECT json_set(metadata,'$.roles',json((
 SELECT json_group_array(` + storedRoleJSON + ` ORDER BY r.position)
 FROM target_roles r JOIN tracks t ON r.track_id=t.id`
	if activeOnly {
		query += ` WHERE NOT EXISTS(SELECT 1 FROM paused_tracks WHERE track_id=t.id)`
	}
	err := tx.QueryRow(query + `))) FROM role_catalogue`).Scan(&data)
	if errors.Is(err, sql.ErrNoRows) {
		err = os.ErrNotExist
	}
	return data, err
}

func (s *Store) renameStoredTrack(old, name string) (RenameImpact, error) {
	var res RenameImpact
	tx, err := s.db.Begin()
	if err != nil {
		return res, err
	}
	defer func() { _ = tx.Rollback() }()
	w, err := sqliteWorkspace(tx, s.root)
	if err != nil {
		return res, err
	}
	if s.workspaceChanged(w) {
		return res, ErrWorkspaceChanged
	}
	if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM target_roles r JOIN tracks t ON t.id=r.track_id WHERE t.name=?)", old).Scan(&res.Roles); err != nil {
		return res, err
	}
	if err = tx.QueryRow("SELECT count(*) FROM applications a JOIN tracks t ON a.track_id=t.id WHERE t.name=?", old).Scan(&res.Applications); err != nil {
		return res, err
	}
	if _, err = tx.Exec("UPDATE tracks SET name=?,revision=revision+1 WHERE name=?", name, old); err != nil {
		return res, err
	}
	return res, tx.Commit()
}
