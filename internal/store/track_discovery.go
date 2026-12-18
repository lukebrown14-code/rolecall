package store

import (
	"errors"
	"fmt"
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
	out := map[string]bool{}
	if !s.ManagesTrackDiscovery() {
		return out, nil
	}
	rows, err := s.settingsDB.Query("SELECT name FROM tracks JOIN paused_tracks ON track_id=id")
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
