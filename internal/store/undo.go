package store

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"maps"
	"reflect"
	"slices"
	"strconv"
	"strings"
)

// UndoRefused is why an Undo can no longer be done safely, in the Owner's words. Nothing
// was written.
type UndoRefused string

func (u UndoRefused) Error() string { return string(u) }

// Undoable makes one change to the settings and returns its Undo, or nil when the change
// changed nothing. The settings are read before and after the change in the change's own
// transaction, so what Undo knows is what was committed, with nobody else's change in it.
//
// Every Undo follows one rule. Each value the change altered must still be as the change left
// it, on the same Track or Source, and goes back alone (Revert). Undo writes nothing and
// refuses with stale if one is not, or if something since depends on what would go.
func (s *Store) Undoable(change func(*Store) error, stale string) (func() error, error) {
	var was, left settingsState
	err := s.atomically(func(s *Store) (err error) {
		if was, err = s.settingsState(); err != nil {
			return err
		}
		if err = change(s); err != nil {
			return err
		}
		left, err = s.settingsState()
		return err
	})
	if err != nil || reflect.DeepEqual(was.values, left.values) && slices.Equal(was.tracks, left.tracks) {
		return nil, err
	}
	current := *s
	current.expect = nil
	return func() error {
		return current.atomically(func(s *Store) error { return s.takeBack(was, left, UndoRefused(stale)) })
	}, nil
}

// atomically runs fn under the Workspace lock and in one transaction.
func (s *Store) atomically(fn func(*Store) error) error {
	return s.exclusively(func(s *Store) error { return s.inTx(fn) })
}

// Revert is the rule every Undo follows. was and left are the values before and after a
// change, and now is what is there. It returns now with only what the change altered put
// back, or false when any of that is no longer as the change left it. A value inside an
// object is compared by itself, so another writer's change beside it does not matter.
func Revert(was, left, now map[string]any) (map[string]any, bool) {
	next, ok := revert(was, left, now, nil)
	out, _ := next.(map[string]any)
	return out, ok
}

// revert takes nil for a value that is not there. unset is what one means that has a default.
func revert(was, left, now, unset any) (any, bool) {
	if reflect.DeepEqual(now, left) {
		return was, true
	}
	if unset != nil {
		for _, v := range []*any{&was, &left, &now} {
			if *v == nil {
				*v = unset
			}
		}
	}
	if reflect.DeepEqual(was, left) {
		return now, true
	}
	before, ok1 := was.(map[string]any)
	after, ok2 := left.(map[string]any)
	current, ok3 := now.(map[string]any)
	if !ok1 || !ok2 || !ok3 {
		return nil, false
	}
	defaults, _ := unset.(map[string]any)
	out := map[string]any{}
	for _, key := range keysOf(before, after, current) {
		value, ok := revert(before[key], after[key], current[key], defaults[key])
		if !ok {
			return nil, false
		}
		if value != nil {
			out[key] = value
		}
	}
	return out, true
}

func keysOf(objects ...map[string]any) []string {
	all := map[string]any{}
	for _, object := range objects {
		maps.Copy(all, object)
	}
	return slices.Sorted(maps.Keys(all))
}

// The parts of settingsState.values.
const (
	inSettings    = "settings"    // each key of the settings but Tracks and Sources
	inSources     = "sources"     // each Source by name
	inTracks      = "tracks"      // each Track by id
	inPreferences = "preferences" // the search preferences for every Track, by category
	trackPaused   = "paused"
)

// unsetValues are the settings that mean the same when they are not there as when they hold
// this. A Track's own preferences are not among them: having none means it shares.
var unsetValues = map[string]any{
	inSettings: map[string]any{
		settingSearchRules: map[string]any{RuleAmbiguousLabels: map[string]any{}, RuleMaxApplicants: map[string]any{}},
		settingSearchArea:  map[string]any{"places": []any{}, "remote": RemoteInPlaces},
		keyVisa:            map[string]any{},
	},
	inPreferences: map[string]any{
		PreferenceSearch:     map[string]any{},
		PreferenceThresholds: map[string]any{"minimum_fit": string(RatingMedium), "minimum_interest": ""},
	},
}

// settingsState is all that a change in Settings can alter, but config.toml.
type settingsState struct {
	values map[string]any
	// tracks are the Tracks' ids and sources the Sources' names, each in order.
	tracks, sources []string
	kept            map[string]trackSnapshot // by id, to put a removed Track back
	workspace       workspace
	version         int64 // the last of the settings history
}

func (st settingsState) in(part string) map[string]any {
	object, _ := st.values[part].(map[string]any)
	return object
}

func (s *Store) settingsState() (settingsState, error) {
	st := settingsState{kept: map[string]trackSnapshot{}}
	w, err := sqliteWorkspace(s.tx, s.root)
	if err != nil {
		return st, err
	}
	st.workspace = w
	settings, sources, tracks := map[string]any{}, map[string]any{}, map[string]any{}
	for key, raw := range w.Values {
		if key != settingTracks && key != settingSources {
			if settings[key], err = jsonValue(raw); err != nil {
				return st, err
			}
		}
	}
	list, err := sourceList(w.Values[settingSources])
	if err != nil {
		return st, err
	}
	st.sources = entryNames(list)
	for i, name := range st.sources {
		if sources[name], err = jsonValue(list[i]); err != nil {
			return st, err
		}
	}
	names, err := settingsTracks(s.tx)
	if err != nil {
		return st, err
	}
	for _, name := range names {
		id, t, err := readTrack(s.tx, name)
		if err != nil {
			return st, err
		}
		var used int
		if err := s.tx.QueryRow("SELECT count(*) FROM applications WHERE track_id=?", id).Scan(&used); err != nil {
			return st, err
		}
		key := strconv.FormatInt(id, 10)
		st.tracks, st.kept[key] = append(st.tracks, key), t
		tracks[key] = map[string]any{"name": name, trackPaused: t.Paused, inPreferences: map[string]any{},
			"held": []any{used, t.Positioning, t.Skips, t.Roles}}
	}
	st.values = map[string]any{inSettings: settings, inSources: sources, inTracks: tracks, inPreferences: map[string]any{}}
	err = queried(s.tx, func(rows *sql.Rows) error {
		var scope sql.NullString
		var category, raw string
		if err := rows.Scan(&scope, &category, &raw); err != nil {
			return err
		}
		holder := st.values
		if scope.Valid {
			holder = tracks[scope.String].(map[string]any)
		}
		value, err := jsonValue([]byte(raw))
		holder[inPreferences].(map[string]any)[category] = value
		return err
	}, "SELECT track_id,category,value FROM ("+savedPreferences+") WHERE value IS NOT NULL")
	if err != nil {
		return st, err
	}
	history, err := settingHistory(s.tx)
	if n := len(history); n > 0 {
		st.version = history[n-1].Version
	}
	return st, err
}

func jsonValue(raw []byte) (value any, err error) {
	d := json.NewDecoder(bytes.NewReader(raw))
	d.UseNumber()
	err = d.Decode(&value)
	return value, err
}

func entryNames(list []json.RawMessage) []string {
	names := make([]string, len(list))
	for i, item := range list {
		var src Source
		_ = json.Unmarshal(item, &src)
		names[i] = src.Name
	}
	return names
}

// takeBack undoes the change that took the settings from was to left.
func (s *Store) takeBack(was, left settingsState, stale UndoRefused) error {
	now, err := s.settingsState()
	if err != nil {
		return err
	}
	same, err := s.sameSources(was, left)
	if err != nil {
		return err
	}
	values, ok := revert(was.values, left.values, now.values, unsetValues)
	if !ok || !same {
		return stale
	}
	next := settingsState{values: values.(map[string]any)}
	next.sources, _ = revertOrder(was.sources, left.sources, now.sources, next.in(inSources))
	if next.tracks, ok = revertOrder(was.tracks, left.tracks, now.tracks, next.in(inTracks)); !ok {
		return stale
	}
	names := make([]string, len(next.tracks))
	for i, id := range next.tracks {
		names[i], _ = next.in(inTracks)[id].(map[string]any)["name"].(string)
	}
	if ValidTrackList(names) != nil || namedTwice(next.sources) {
		return stale
	}
	if err := s.writeState(was, now, next, names); err != nil {
		return err
	}
	after, err := s.settingsState()
	if err != nil {
		return err
	}
	if !after.fits(was, now) {
		return stale
	}
	return nil
}

// sameSources reports whether each Source the change altered has been there, or been absent,
// without a break since. One removed and added again is another Source of the same name.
func (s *Store) sameSources(was, left settingsState) (bool, error) {
	history, err := settingHistory(s.tx)
	if err != nil {
		return false, err
	}
	for _, v := range history {
		if v.Key != settingSources || v.Version <= left.version {
			continue
		}
		list, err := sourceList(v.Value)
		if err != nil {
			return false, err
		}
		names := entryNames(list)
		for _, name := range keysOf(was.in(inSources), left.in(inSources)) {
			altered := !reflect.DeepEqual(was.in(inSources)[name], left.in(inSources)[name])
			if altered && slices.Contains(names, name) != slices.Contains(left.sources, name) {
				return false, nil
			}
		}
	}
	return true, nil
}

// revertOrder is now without what keep lacks, and with what keep has besides put back after
// what came before it in was. A change of the order alone goes back only if now is as it
// left it.
func revertOrder(was, left, now []string, keep map[string]any) ([]string, bool) {
	if !slices.Equal(was, left) && slices.Equal(slices.Sorted(slices.Values(was)), slices.Sorted(slices.Values(left))) {
		return was, slices.Equal(now, left)
	}
	out := slices.DeleteFunc(slices.Clone(now), func(item string) bool { return keep[item] == nil })
	for i, item := range was {
		if keep[item] == nil || slices.Contains(out, item) {
			continue
		}
		at := 0
		for _, earlier := range was[:i] {
			at = max(at, slices.Index(out, earlier)+1)
		}
		out = slices.Insert(out, at, item)
	}
	return out, true
}

func namedTwice(names []string) bool {
	seen := map[string]bool{}
	for _, name := range names {
		seen[strings.ToLower(name)] = true
	}
	return len(seen) < len(names)
}

// writeState writes what differs between now and next, whose Tracks have these names.
func (s *Store) writeState(was, now, next settingsState, names []string) error {
	raw := map[string]json.RawMessage{}
	err := differing(now.in(inSettings), next.in(inSettings), func(key string, value json.RawMessage) error {
		raw[key] = value
		return nil
	})
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(now.in(inSources), next.in(inSources)) {
		list := make([]any, len(next.sources))
		for i, name := range next.sources {
			list[i] = next.in(inSources)[name]
		}
		// With no Source left, a Workspace that had no list goes back to having none.
		if raw[settingSources] = nil; len(list) > 0 || was.workspace.Values[settingSources] != nil {
			if raw[settingSources], err = json.Marshal(list); err != nil {
				return err
			}
		}
	}
	for _, key := range slices.Sorted(maps.Keys(raw)) {
		if err := s.replaceSetting(s.tx, key, now.workspace.Values[key], raw[key]); err != nil {
			return err
		}
	}
	if err := writePreferences(s.tx, sql.NullInt64{}, now.in(inPreferences), next.in(inPreferences)); err != nil {
		return err
	}
	for _, key := range next.tracks {
		before, there := now.in(inTracks)[key].(map[string]any)
		if !there {
			if err := restoreTrack(s.tx, was.kept[key]); err != nil {
				return err
			}
			continue
		}
		after := next.in(inTracks)[key].(map[string]any)
		id, err := strconv.ParseInt(key, 10, 64)
		if err != nil {
			return err
		}
		if before[trackPaused] != after[trackPaused] {
			if err := pauseTrack(s.tx, id, after[trackPaused] == true); err != nil {
				return err
			}
		}
		if err := writePreferences(s.tx, sql.NullInt64{Int64: id, Valid: true},
			before[inPreferences].(map[string]any), after[inPreferences].(map[string]any)); err != nil {
			return err
		}
	}
	return syncSettingsTracks(s.tx, names)
}

func writePreferences(tx *sql.Tx, track sql.NullInt64, now, next map[string]any) error {
	return differing(now, next, func(category string, value json.RawMessage) error {
		return writePreference(tx, track, category, sql.NullString{String: string(value), Valid: value != nil})
	})
}

// differing calls write for each key whose value differs, with the one in next as JSON, or
// nil when it is not there or holds nothing.
func differing(now, next map[string]any, write func(string, json.RawMessage) error) error {
	for _, key := range keysOf(now, next) {
		value := next[key]
		if reflect.DeepEqual(now[key], value) {
			continue
		}
		var raw json.RawMessage
		if object, ok := value.(map[string]any); value != nil && (!ok || len(object) > 0) {
			var err error
			if raw, err = json.Marshal(value); err != nil {
				return err
			}
		}
		if err := write(key, raw); err != nil {
			return err
		}
	}
	return nil
}

// fits reports whether the settings work together after an Undo: they can be read, each range
// is in order, and nothing names a Place or Source that is missing, unless it already did.
func (st settingsState) fits(was, now settingsState) bool {
	ws := settingsFrom(st.workspace)
	gates := map[string]string{}
	for _, key := range []string{GateResumePages, GateLetterCap, GateLetterMin, GateSkillsMin, GateSkillsMax} {
		if !reflect.DeepEqual(st.in(inSettings)[key], now.in(inSettings)[key]) {
			gates[key] = ""
		}
	}
	missing := st.missing()
	maps.DeleteFunc(missing, func(ref string, _ bool) bool { return was.missing()[ref] || now.missing()[ref] })
	return errors.Join(ws.Err, ws.checkGates(gates)) == nil && len(missing) == 0
}

// missing is each use of a Place or Source that is not there.
func (st settingsState) missing() map[string]bool {
	out := map[string]bool{}
	ws := settingsFrom(st.workspace)
	area, _ := st.in(inSettings)[settingSearchArea].(map[string]any)
	if preferred, _ := area["preferred_place"].(string); preferred != "" && ws.PreferredPlace == "" {
		out["place "+preferred] = true
	}
	listed := map[string]bool{}
	for _, name := range st.sources {
		listed[sourceKey(name)] = true
	}
	for name := range ws.Rules.MaxApplicants {
		if !listed[sourceKey(name)] {
			out["limit "+name] = true
		}
	}
	scopes := map[string]any{"": st.values}
	maps.Copy(scopes, st.in(inTracks))
	for id, scope := range scopes {
		chosen, _ := scope.(map[string]any)[inPreferences].(map[string]any)[PreferenceSources].([]any)
		for _, name := range chosen {
			if name, _ := name.(string); !slices.Contains(st.sources, name) {
				out["search "+id+" "+name] = true
			}
		}
	}
	return out
}
