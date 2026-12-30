package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"slices"
	"strings"
)

// SetTracks writes the list of Tracks, and no other setting. A list that breaks the Track
// name rules is refused, so the app never writes one Tracks would then reject.
func (s *Store) SetTracks(tracks []string) error {
	if err := ValidTrackList(tracks); err != nil {
		return err
	}
	if tracks == nil {
		tracks = []string{}
	}
	value, err := json.Marshal(tracks)
	if err != nil {
		return err
	}
	return s.setWorkspaceKey(settingTracks, value)
}

// AddTrack appends a Track, as the first Lead of a fresh Workspace does. A Track already
// listed is left as it is; a list Tracks refuses is never written over.
func (s *Store) AddTrack(name string) error {
	return s.exclusively(func(s *Store) error {
		name = strings.TrimSpace(name)
		tracks, err := s.Tracks()
		if err != nil {
			return err
		}
		if slices.Contains(tracks, name) {
			return nil
		}
		if err := ValidTrackName(name, tracks); err != nil {
			return err
		}
		return s.SetTracks(append(tracks, name))
	})
}

// setWorkspaceKey replaces one top-level setting, adding it when absent.
func (s *Store) setWorkspaceKey(key string, value json.RawMessage) error {
	return s.exclusively(func(s *Store) error { return s.changeSetting(key, value) })
}

// orderedObject parses a JSON object keeping the order of its keys.
func orderedObject(b []byte) ([]string, map[string]json.RawMessage, error) {
	dec := json.NewDecoder(bytes.NewReader(b))
	if t, err := dec.Token(); err != nil || t != json.Delim('{') {
		if err == nil {
			err = errors.New("top level is not an object")
		}
		return nil, nil, err
	}
	var keys []string
	values := map[string]json.RawMessage{}
	for dec.More() {
		t, err := dec.Token()
		if err != nil {
			return nil, nil, err
		}
		k, _ := t.(string)
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, nil, err
		}
		if _, dup := values[k]; !dup {
			keys = append(keys, k)
		}
		values[k] = v
	}
	if _, err := dec.Token(); err != nil {
		return nil, nil, err
	}
	if _, err := dec.Token(); err == nil {
		return nil, nil, errors.New("trailing data")
	}
	return keys, values, nil
}
