package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
)

// SetTracks writes tracks to workspace.json. Only the tracks key changes: every other key
// keeps its value and its place, and the file is re-indented with 2 spaces. A missing file
// is created; an invalid one is never written over. A list that breaks the Track name
// rules is refused, so the app never writes a file Tracks would then reject.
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
	return s.setWorkspaceKey("tracks", value)
}

// AddTrack appends a Track to workspace.json, as the first Lead of a fresh Workspace
// does. A Track already listed is left as it is; a tracks list Tracks refuses is never
// written over.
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
		return s.SetTracks(append(tracks, name))
	})
}

// setWorkspaceKey replaces one top-level key of workspace.json, appending it when absent.
func (s *Store) setWorkspaceKey(key string, value json.RawMessage) error {
	return s.exclusively(func(s *Store) error {
		if s.settingsDB != nil {
			return s.changeSetting(key, value)
		}
		w, err := s.readWorkspace()
		if err != nil {
			return err
		}
		mode := os.FileMode(privateFileMode)
		keys, values := w.Keys, w.Values
		if w.Raw == nil {
			keys, values = nil, map[string]json.RawMessage{}
		} else {
			if w.ParseErr != nil {
				return fmt.Errorf("%s is not valid JSON, not writing: %w", w.Path, w.ParseErr)
			}
			if info, e := os.Stat(w.Path); e == nil {
				mode = info.Mode().Perm()
			}
		}
		// A schema this build does not know is never written over: the Owner may be on a
		// newer rolecall, and rewriting would drop keys it added.
		if raw, ok := values["schema"]; ok {
			if _, err := workspaceSchemaVersion(w.Path, raw); err != nil {
				return err
			}
		}
		// A write the caller expected to land on the file it read is refused when another
		// writer got there first, so neither change silently overwrites the other.
		if s.workspaceChanged(w) {
			return ErrWorkspaceChanged
		}
		if _, ok := values[key]; !ok {
			keys = append(keys, key)
		}
		values[key] = value
		var out bytes.Buffer
		out.WriteByte('{')
		for i, k := range keys {
			if i > 0 {
				out.WriteByte(',')
			}
			name, _ := json.Marshal(k)
			out.Write(name)
			out.WriteByte(':')
			out.Write(values[k])
		}
		out.WriteByte('}')
		var pretty bytes.Buffer
		if err := json.Indent(&pretty, out.Bytes(), "", "  "); err != nil {
			return err
		}
		pretty.WriteByte('\n')
		// Even with no Expect, the file is only published while it still holds the bytes the
		// change was applied to: a writer that does not
		// take the Workspace lock, such as an Editor, is refused, not overwritten.
		unchanged := func(string) error {
			now, err := os.ReadFile(w.Path)
			if err != nil && !os.IsNotExist(err) {
				return err
			}
			if !bytes.Equal(now, w.Raw) {
				return ErrWorkspaceChanged
			}
			return nil
		}
		return atomicWriteIf(s.files, w.Path, pretty.Bytes(), mode, unchanged)
	})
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
