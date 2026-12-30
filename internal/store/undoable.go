package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"strconv"
)

// Held is what a change touches, as read under the lock. ID says which item it is, so that
// another of the same name is not taken for it; Fields are what it holds.
type Held struct {
	ID     string
	Fields map[string]any
}

// Undoable makes one change and returns its Undo, or nil when nothing changed. do and undo
// each run a function under the lock every writer takes. The old value is read under the
// same hold as write. Undo runs restore only while the item and every field the change
// altered are still as it left them, and otherwise refuses with stale. restore is given the
// fields as they now are, with only the altered ones put back.
func Undoable[C any](do, undo func(func(C) error) error, read func(C) (Held, error), write func(C) error,
	restore func(C, map[string]any) error, stale string) (func() error, error) {
	var was, left Held
	err := do(func(c C) (err error) {
		if was, err = read(c); err != nil {
			return err
		}
		if err = write(c); err != nil {
			return err
		}
		left, err = read(c)
		return err
	})
	if err != nil {
		return nil, err
	}
	fields := maps.Clone(was.Fields)
	if fields == nil {
		fields = map[string]any{}
	}
	maps.Copy(fields, left.Fields)
	maps.DeleteFunc(fields, func(f string, _ any) bool { return reflect.DeepEqual(was.Fields[f], left.Fields[f]) })
	if was.ID == left.ID && len(fields) == 0 {
		return nil, nil
	}
	return func() error {
		return undo(func(c C) error {
			now, err := read(c)
			if err != nil {
				return err
			}
			if now.ID != left.ID {
				return UndoRefused(stale)
			}
			target := maps.Clone(now.Fields)
			if target == nil {
				target = map[string]any{}
			}
			for f := range fields {
				if !reflect.DeepEqual(now.Fields[f], left.Fields[f]) {
					return UndoRefused(stale)
				}
				target[f] = was.Fields[f]
			}
			return restore(c, target)
		})
	}, nil
}

// Hold runs fn under one hold of the Workspace lock, for Undoable.
func (s *Store) Hold(fn func(*Store) error) error { return s.Exclusively(context.Background(), fn) }

// newTrackID is the SQL for a new Track's id. A random one is not handed out again, as
// SQLite's next row id can be, so it says whether a Track is the one a change was made to.
const newTrackID = "(random() & 9007199254740991)"

// TrackID identifies the Track now called name, or is "" when none is. It stays with a
// Track through a rename.
func (s *Store) TrackID(name string) (string, error) {
	if !s.Imported() {
		return "", ErrNotImported
	}
	var id int64
	err := s.db.QueryRow("SELECT id FROM tracks WHERE name=?", name).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	return strconv.FormatInt(id, 10), err
}

// sourceHeld is the Source called name. Its ID is the settings version since which the name
// has been there, or has been absent, without a break.
func sourceHeld(name string) func(*Store) (Held, error) {
	return func(s *Store) (Held, error) {
		w, err := s.readWorkspace()
		if err != nil {
			return Held{}, err
		}
		history, err := s.SettingHistory()
		if err != nil {
			return Held{}, err
		}
		find := func(raw json.RawMessage) (entry any, err error) {
			list, err := sourceList(raw)
			for _, item := range list {
				if entryName(item) == name {
					return entry, json.Unmarshal(item, &entry)
				}
			}
			return nil, err
		}
		entry, err := find(w.Values[settingSources])
		if err != nil {
			return Held{}, err
		}
		var since int64
		for i := len(history) - 1; i >= 0; i-- {
			if history[i].Key != settingSources {
				continue
			}
			then, err := find(history[i].Value)
			if err != nil || (then == nil) != (entry == nil) {
				break
			}
			since = history[i].Version
		}
		return Held{ID: strconv.FormatInt(since, 10), Fields: map[string]any{"entry": entry}}, nil
	}
}

// sourceChange is Undoable for one Source. The Undo is run on the Store it is given.
func (s *Store) sourceChange(name string, write, restore func(*Store) error) (func(*Store) error, error) {
	var current *Store
	back, err := Undoable(s.Hold, func(fn func(*Store) error) error { return current.Hold(fn) },
		sourceHeld(name), write, func(s *Store, _ map[string]any) error { return restore(s) },
		name+" has changed since, or was renamed or removed, so nothing was undone. Check it on the Job boards page.")
	if back == nil {
		return nil, err
	}
	return func(c *Store) error {
		current = c
		return back()
	}, nil
}
