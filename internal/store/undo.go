package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

// UndoRefused is why an Undo can no longer be done safely, in the Owner's words. Nothing
// was written.
type UndoRefused string

func (u UndoRefused) Error() string { return string(u) }

// placeAgain is where a removed item goes back in names: after the one that was before it,
// else before the one that was after it, else where it was.
func placeAgain(names []string, was int, prev, next string) int {
	if i := slices.Index(names, prev); prev != "" && i >= 0 {
		return i + 1
	}
	if i := slices.Index(names, next); next != "" && i >= 0 {
		return i
	}
	return min(was, len(names))
}

// neighbour is names[i], or "" past either end.
func neighbour(names []string, i int) string {
	if i < 0 || i >= len(names) {
		return ""
	}
	return names[i]
}

// trackTables hold what a Track has of its own, which goes with it when it is removed.
var trackTables = []string{"search_preferences", "discovery_thresholds", "track_positioning", "paused_tracks", "skipped_ads"}

// RemovedTrack is a removed Track: its place in the list and what it held.
type RemovedTrack struct {
	name, prev, next string
	at               int
	held             map[string]trackRows
}

type trackRows struct {
	columns []string
	rows    [][]any
}

// RemoveTrack takes a Track off the list and returns what RestoreTrack needs to put it
// back, read and removed in one transaction. A Track with Applications or target roles is
// refused.
func (s *Store) RemoveTrack(name string) (*RemovedTrack, error) {
	removed := &RemovedTrack{name: name, held: map[string]trackRows{}}
	err := s.changeTracks(func(tx *sql.Tx, id func(string) (int64, error), tracks []string) ([]string, func() error, error) {
		removed.at = slices.Index(tracks, name)
		if removed.at < 0 {
			return nil, nil, errors.New("there is no such Track")
		}
		removed.prev, removed.next = neighbour(tracks, removed.at-1), neighbour(tracks, removed.at+1)
		track, err := id(name)
		if err != nil {
			return nil, nil, err
		}
		used, err := rowsOn(tx, track, "applications", "target_roles")
		if err != nil {
			return nil, nil, err
		}
		if used {
			return nil, nil, errors.New(name + " is in use, so it cannot be removed")
		}
		for _, table := range trackTables {
			if removed.held[table], err = readTrackRows(tx, table, track); err != nil {
				return nil, nil, err
			}
		}
		return slices.Delete(tracks, removed.at, removed.at+1), nil, nil
	})
	if err != nil {
		return nil, err
	}
	return removed, nil
}

// RestoreTrack puts a removed Track back with what it held, leaving every other Track as
// it now is.
func (s *Store) RestoreTrack(removed *RemovedTrack) error {
	return s.changeTracks(func(tx *sql.Tx, id func(string) (int64, error), tracks []string) ([]string, func() error, error) {
		if slices.ContainsFunc(tracks, func(t string) bool { return strings.EqualFold(t, removed.name) }) {
			return nil, nil, UndoRefused(removed.name + " is on your list again, so nothing was changed. Check its settings on its own page.")
		}
		next := slices.Insert(tracks, placeAgain(tracks, removed.at, removed.prev, removed.next), removed.name)
		return next, func() error {
			track, err := id(removed.name)
			if err != nil {
				return err
			}
			for table, held := range removed.held {
				if err := writeTrackRows(tx, table, track, held); err != nil {
					return err
				}
			}
			return nil
		}, nil
	})
}

// UndoAddTrack takes off the list a Track that was just added. One that has since been
// given anything of its own stays.
func (s *Store) UndoAddTrack(name string) error {
	return s.changeTracks(func(tx *sql.Tx, id func(string) (int64, error), tracks []string) ([]string, func() error, error) {
		i := slices.Index(tracks, name)
		if i < 0 {
			return nil, nil, UndoRefused(name + " is no longer on your list, so there is nothing to undo.")
		}
		track, err := id(name)
		if err != nil {
			return nil, nil, err
		}
		used, err := rowsOn(tx, track, "applications", "target_roles", "paused_tracks", "skipped_ads")
		if err != nil {
			return nil, nil, err
		}
		var own bool
		if err := tx.QueryRow(`SELECT EXISTS(SELECT 1 FROM search_preferences WHERE track_id=?1 AND value IS NOT NULL)
 OR EXISTS(SELECT 1 FROM discovery_thresholds WHERE track_id=?1 AND minimum_fit IS NOT NULL)
 OR EXISTS(SELECT 1 FROM track_positioning WHERE track_id=?1 AND emphasis||tone||restrictions<>'')`, track).Scan(&own); err != nil {
			return nil, nil, err
		}
		if used || own {
			return nil, nil, UndoRefused(name + " has been used or changed since you added it, so it was left. Remove it on its own page.")
		}
		return slices.Delete(tracks, i, i+1), nil, nil
	})
}

// UndoTrackOrder puts the Tracks back in the order was, only while they are still in the
// order the move left.
func (s *Store) UndoTrackOrder(left, was []string) error {
	return s.changeTracks(func(_ *sql.Tx, _ func(string) (int64, error), tracks []string) ([]string, func() error, error) {
		if !slices.Equal(tracks, left) {
			return nil, nil, UndoRefused("Your Tracks have changed since the move, so they were left as they are. Use Move up to reorder them.")
		}
		return was, nil, nil
	})
}

// changeTracks changes the Track list in one transaction under the Workspace lock. change
// reads what it needs and returns the new list, and may give a step to run once the list
// is written.
func (s *Store) changeTracks(change func(tx *sql.Tx, id func(string) (int64, error), tracks []string) ([]string, func() error, error)) error {
	if !s.Imported() {
		return ErrNotImported
	}
	return s.exclusively(func(s *Store) error {
		tx, err := s.db.Begin()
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
		tracks, err := settingsTracks(tx)
		if err != nil {
			return err
		}
		next, then, err := change(tx, func(name string) (id int64, err error) {
			err = tx.QueryRow("SELECT id FROM tracks WHERE name=?", name).Scan(&id)
			return id, err
		}, tracks)
		if err != nil {
			return err
		}
		if err := ValidTrackList(next); err != nil {
			return err
		}
		value, err := json.Marshal(next)
		if err != nil {
			return err
		}
		if err := s.replaceSetting(tx, settingTracks, w.Values[settingTracks], value); err != nil {
			return err
		}
		if then != nil {
			if err := then(); err != nil {
				return err
			}
		}
		return tx.Commit()
	})
}

// rowsOn reports whether any of the tables holds a row of the Track.
func rowsOn(tx *sql.Tx, track int64, tables ...string) (found bool, err error) {
	for _, table := range tables {
		if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM "+table+" WHERE track_id=?)", track).Scan(&found); err != nil || found {
			return found, err
		}
	}
	return false, nil
}

func readTrackRows(tx *sql.Tx, table string, track int64) (out trackRows, err error) {
	rows, err := tx.Query("SELECT * FROM "+table+" WHERE track_id=?", track)
	if err != nil {
		return out, err
	}
	defer func() { _ = rows.Close() }()
	if out.columns, err = rows.Columns(); err != nil {
		return out, err
	}
	for rows.Next() {
		row := make([]any, len(out.columns))
		into := make([]any, len(row))
		for i := range row {
			into[i] = &row[i]
		}
		if err = rows.Scan(into...); err != nil {
			return out, err
		}
		out.rows = append(out.rows, row)
	}
	return out, rows.Err()
}

// writeTrackRows inserts rows as readTrackRows read them, under the Track's new id.
func writeTrackRows(tx *sql.Tx, table string, track int64, held trackRows) error {
	query := "INSERT INTO " + table + "(" + strings.Join(held.columns, ",") + ") VALUES(?" + strings.Repeat(",?", len(held.columns)-1) + ")"
	for _, row := range held.rows {
		row = slices.Clone(row)
		row[slices.Index(held.columns, "track_id")] = track
		if _, err := tx.Exec(query, row...); err != nil {
			return err
		}
	}
	return nil
}
