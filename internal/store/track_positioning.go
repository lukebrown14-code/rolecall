package store

import (
	"database/sql"
	"errors"
	"fmt"
	"strings"
)

const trackPositioningSchema = `
CREATE TABLE IF NOT EXISTS track_positioning (
 track_id INTEGER PRIMARY KEY REFERENCES tracks(id) ON DELETE CASCADE,
 emphasis TEXT NOT NULL,
 tone TEXT NOT NULL,
 restrictions TEXT NOT NULL,
 revision INTEGER NOT NULL CHECK(revision > 0)
) STRICT;`

// TrackPositioning controls how the shared Profile is presented for one Track.
type TrackPositioning struct {
	Emphasis     string `json:"emphasis"`
	Tone         string `json:"tone"`
	Restrictions string `json:"restrictions"`
	Revision     int64  `json:"revision"`
}

var ErrPositioningChanged = errors.New("Track positioning changed; reopen the editor")
var ErrPositioningInvalid = errors.New("invalid Track positioning")

func (s *Store) TrackPositioning(name string) (TrackPositioning, error) {
	var p TrackPositioning
	if !s.ManagesTrackDiscovery() {
		return p, ErrPositioningInvalid
	}
	err := s.settingsDB.QueryRow(`SELECT coalesce(emphasis,''),coalesce(tone,''),coalesce(restrictions,''),coalesce(p.revision,0)
 FROM tracks t LEFT JOIN track_positioning p ON p.track_id=t.id WHERE t.name=?`, name).
		Scan(&p.Emphasis, &p.Tone, &p.Restrictions, &p.Revision)
	return p, err
}

func (s *Store) SaveTrackPositioning(name string, p TrackPositioning) error {
	if !s.ManagesTrackDiscovery() {
		return ErrPositioningInvalid
	}
	if err := cleanPositioning(&p); err != nil {
		return err
	}
	return s.exclusively(func(s *Store) error {
		tx, err := s.settingsDB.Begin()
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()
		var id int64
		if err := tx.QueryRow("SELECT id FROM tracks WHERE name=?", name).Scan(&id); err != nil {
			return err
		}
		if err := saveTrackPositioning(tx, id, p); err != nil {
			return err
		}
		return tx.Commit()
	})
}

func cleanPositioning(p *TrackPositioning) error {
	for _, value := range []*string{&p.Emphasis, &p.Tone, &p.Restrictions} {
		*value = strings.TrimSpace(*value)
		if len(*value) > 4000 || strings.ContainsRune(*value, 0) {
			return ErrPositioningInvalid
		}
	}
	if p.Revision < 0 {
		return ErrPositioningInvalid
	}
	return nil
}

func saveTrackPositioning(tx *sql.Tx, id int64, p TrackPositioning) error {
	var revision int64
	if err := tx.QueryRow("SELECT coalesce((SELECT revision FROM track_positioning WHERE track_id=?),0)", id).Scan(&revision); err != nil {
		return err
	}
	if revision != p.Revision {
		return ErrPositioningChanged
	}
	_, err := tx.Exec(`INSERT INTO track_positioning VALUES(?,?,?,?,?)
 ON CONFLICT(track_id) DO UPDATE SET emphasis=excluded.emphasis,tone=excluded.tone,restrictions=excluded.restrictions,revision=excluded.revision`,
		id, p.Emphasis, p.Tone, p.Restrictions, revision+1)
	return err
}

// ApplyTrackSuggestion saves one approved role and its positioning together.
// Creating a Track is explicit so a renamed or mistyped Track is never recreated.
func (s *Store) ApplyTrackSuggestion(role TargetRole, p TrackPositioning, createTrack bool) error {
	if !s.ManagesTrackDiscovery() || role.Revision != "" {
		return ErrPositioningInvalid
	}
	if err := cleanTargetRole(&role); err != nil {
		return fmt.Errorf("%w: %s", ErrTargetRoleInvalid, err)
	}
	if err := cleanPositioning(&p); err != nil {
		return err
	}
	return s.exclusively(func(s *Store) error {
		tx, err := s.settingsDB.Begin()
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()
		if createTrack {
			names, err := settingsTracks(tx)
			if err != nil {
				return err
			}
			if err := ValidTrackName(role.Track, names); err != nil {
				return fmt.Errorf("%w: %s", ErrPositioningInvalid, err)
			}
			if _, err := tx.Exec("INSERT INTO tracks(name,position) VALUES(?,?)", role.Track, len(names)); err != nil {
				return err
			}
			if _, err := tx.Exec("INSERT INTO preferences VALUES('tracks','[]') ON CONFLICT DO NOTHING"); err != nil {
				return err
			}
		}
		var trackID int64
		if err := tx.QueryRow("SELECT id FROM tracks WHERE name=?", role.Track).Scan(&trackID); err != nil {
			return err
		}
		if err := saveTargetRole(tx, role); err != nil {
			return err
		}
		if err := saveTrackPositioning(tx, trackID, p); err != nil {
			return err
		}
		return tx.Commit()
	})
}
