package store

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Paused state belongs to a Track ID, so applications and the catalogue keep
// their references when a Track is renamed or moved.
const trackDiscoverySchema = `
CREATE TABLE IF NOT EXISTS paused_tracks (
 track_id INTEGER PRIMARY KEY REFERENCES tracks(id) ON DELETE CASCADE
) STRICT;`

// ManagesTrackDiscovery reports whether this Workspace has the migrated settings store.
func (s *Store) ManagesTrackDiscovery() bool { return s.settingsDB != nil }

// PausedTracks returns the configured Tracks excluded from discovery.
func (s *Store) PausedTracks() (map[string]bool, error) {
	if !s.ManagesTrackDiscovery() {
		return nil, nil
	}
	return pausedTracks(s.settingsDB)
}

func pausedTracks(db interface {
	Query(string, ...any) (*sql.Rows, error)
}) (map[string]bool, error) {
	out := map[string]bool{}
	rows, err := db.Query("SELECT name FROM tracks JOIN paused_tracks ON track_id=id")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			return nil, err
		}
		out[name] = true
	}
	return out, rows.Err()
}

// SweepCatalogue contains the catalogue and its Track state at the same revision.
type SweepCatalogue struct {
	Data   []byte
	Path   string
	Tracks []string
	Paused map[string]bool
}

// ReadSweepCatalogue reads Track names and the catalogue together when migrated.
// File-backed discovery continues to use the Track names from SweepSettings.
func (s *Store) ReadSweepCatalogue() (SweepCatalogue, error) {
	if !s.ManagesTrackDiscovery() {
		data, path, err := s.RoleCatalogue()
		if errors.Is(err, os.ErrNotExist) {
			err = nil
		}
		return SweepCatalogue{Data: data, Path: path}, err
	}
	out := SweepCatalogue{Path: filepath.Join(s.root, "jobs", "roles.json")}
	tx, err := s.settingsDB.Begin()
	if err != nil {
		return out, err
	}
	defer func() { _ = tx.Rollback() }()
	if out.Tracks, err = settingsTracks(tx); err != nil {
		return out, err
	}
	if out.Paused, err = pausedTracks(tx); err != nil {
		return out, err
	}
	out.Data, err = storedCatalogue(tx)
	if errors.Is(err, os.ErrNotExist) {
		err = nil
	}
	return out, err
}

// SetTrackPaused changes discovery without changing an Application or role.
func (s *Store) SetTrackPaused(name string, paused bool) error {
	if !s.ManagesTrackDiscovery() {
		return errors.New("pausing Tracks requires migrated settings")
	}
	return s.exclusively(func(s *Store) error {
		tx, err := s.settingsDB.Begin()
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()
		var id int64
		if err := tx.QueryRow("SELECT id FROM tracks WHERE name=?", name).Scan(&id); err != nil {
			return fmt.Errorf("find Track %q: %w", name, err)
		}
		if paused {
			_, err = tx.Exec("INSERT INTO paused_tracks(track_id) VALUES(?) ON CONFLICT DO NOTHING", id)
		} else {
			_, err = tx.Exec("DELETE FROM paused_tracks WHERE track_id=?", id)
		}
		if err != nil {
			return err
		}
		return tx.Commit()
	})
}
