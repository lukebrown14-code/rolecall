package store

// An AI client's settings writes (docs/reference/mcp.md → Workspace settings), and the
// version history every writer of a setting keeps, so a replaced value can be put back.

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"
	"unicode"
)

// settingsHistoryKey is the preference that holds every version of the settings. It is not
// a setting: sqliteWorkspace leaves it out, so no settings read, revision or write sees it.
const settingsHistoryKey = "settings_history"

// The keys of workspace.json that the settings hold, as every reader and writer of them
// names them. ChangeSettings writes all but settingTracks, which has its own tools, and
// leaves out the Build gates and templatePreset, which are named where they are checked.
const (
	settingTracks       = "tracks"
	settingSources      = "sources"
	settingSearchArea   = "search_area"
	settingSearchRules  = "search_rules"
	settingBlockers     = "blockers"
	settingDropBlockers = "drop_default_blockers"
)

// actorUnrecorded is who wrote a value that was there before its history began.
const actorUnrecorded = "unrecorded"

// maxSettingBytes is the most a client writes to one setting.
const maxSettingBytes = 64 << 10

// ErrSourceUnconfirmed refuses a change that adds, changes or enables a Source without
// the caller saying the Owner asked for it.
var ErrSourceUnconfirmed = errors.New("adding, changing or enabling a Source needs confirmation")

// SettingError is a value a setting does not take. Reason names keys and places in the
// value, never what it holds.
type SettingError struct{ Key, Reason string }

func (e *SettingError) Error() string { return e.Key + ": " + e.Reason }

// SettingVersion is one value a setting has held. A nil Value means it was not set.
type SettingVersion struct {
	Version int64           `json:"version"`
	Key     string          `json:"key"`
	Value   json.RawMessage `json:"value,omitempty"`
	Actor   string          `json:"actor"`
	At      string          `json:"at"`
}

// SettingHistory is every version of the settings, oldest first.
func (s *Store) SettingHistory() ([]SettingVersion, error) {
	if !s.Imported() {
		return nil, ErrNotImported
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, err
	}
	defer func() { _ = tx.Rollback() }()
	return settingHistory(tx)
}

func settingHistory(tx *sql.Tx) ([]SettingVersion, error) {
	var raw []byte
	err := tx.QueryRow("SELECT value FROM preferences WHERE name=?", settingsHistoryKey).Scan(&raw)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []SettingVersion
	if err := json.Unmarshal(raw, &out); err != nil {
		return nil, fmt.Errorf("settings history: %w", err)
	}
	return out, nil
}

// ownerOnly are the preferences only the Owner writes: the links they trust (ADR-0022) and
// the modes of the AI guardrails (ADR-0024). They are no setting of a client's, so no
// settings read or history holds them.
var ownerOnly = []string{trustedLinksKey, guardrailsKey}

// recordSetting adds to the history, in the transaction that changes key from before to
// after. A before the history does not end with is added first, so it can be put back.
// Tracks have their own tools, and ownerOnly preferences are never copied anywhere.
func recordSetting(tx *sql.Tx, key string, before, after json.RawMessage, actor string) error {
	if key == settingTracks || slices.Contains(ownerOnly, key) || sameSetting(before, after) {
		return nil
	}
	history, err := settingHistory(tx)
	if err != nil {
		return err
	}
	var latest *SettingVersion
	next := int64(1)
	for i, v := range history {
		if v.Key == key {
			latest = &history[i]
		}
		next = v.Version + 1
	}
	at := time.Now().UTC().Format(time.RFC3339)
	if latest == nil || !sameSetting(latest.Value, before) {
		history = append(history, SettingVersion{Version: next, Key: key, Value: before, Actor: actorUnrecorded, At: at})
		next++
	}
	history = append(history, SettingVersion{Version: next, Key: key, Value: after, Actor: actor, At: at})
	raw, err := json.Marshal(history)
	if err != nil {
		return err
	}
	_, err = tx.Exec("INSERT INTO preferences VALUES(?,?) ON CONFLICT(name) DO UPDATE SET value=excluded.value", settingsHistoryKey, string(raw))
	return err
}

// sameSetting reports two values of a setting that say the same; nil is one not set.
func sameSetting(a, b json.RawMessage) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return sameSettingsJSON(a, b)
}

// replaceSetting writes one setting, or removes it for a nil value, and records it.
func (s *Store) replaceSetting(tx *sql.Tx, key string, before, value json.RawMessage) error {
	if _, err := tx.Exec("DELETE FROM preferences WHERE name=?", key); err != nil {
		return err
	}
	if value != nil {
		if err := putSetting(tx, key, value); err != nil {
			return err
		}
	}
	return recordSetting(tx, key, before, value, s.versionActor())
}

// SettingsChange is one write of an AI client's to the settings.
type SettingsChange struct {
	// Revision is the one the values were read at (SettingsRevision).
	Revision Revision
	// Values replace settings by key. A search_rules object updates only the fields named,
	// except during a restore. A nil value or JSON null removes a setting or rule.
	Values map[string]json.RawMessage
	// Restoring says Values are earlier versions, which need only be what Rolecall can
	// read, not what a client may newly write.
	Restoring bool
	// Confirmed says the Owner asked for the Source changes among Values.
	Confirmed bool
	Compile   BlockerCompiler
	// Source changes one Source instead: Values is then empty.
	Source *SourceEdit
}

// ChangeSettings checks and writes every value in one transaction under the Workspace
// lock, and returns the keys that changed. One refused value writes nothing.
func (s *Store) ChangeSettings(change SettingsChange) ([]string, error) {
	changed, _, err := s.EditSettings(change)
	return changed, err
}

// EditSettings is ChangeSettings for a change that can remove a Source: deleted is the
// DeletedItem that keeps it for RestoreDeleted, or 0.
func (s *Store) EditSettings(change SettingsChange) (changed []string, deleted int64, err error) {
	if !s.Imported() {
		return nil, 0, ErrNotImported
	}
	err = s.exclusively(func(s *Store) error {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()
		var before, after map[string]json.RawMessage
		before, after, changed, err = s.checkedSettings(tx, change)
		if err != nil {
			return err
		}
		if change.Source != nil {
			_, removed, err := change.Source.apply(before[settingSources])
			if err != nil {
				return err
			}
			if removed != nil {
				if deleted, err = s.keepDeleted(tx, DeletedSource, change.Source.Name, removed); err != nil {
					return err
				}
			}
		}
		for _, key := range changed {
			if err := s.replaceSetting(tx, key, before[key], after[key]); err != nil {
				return err
			}
		}
		return tx.Commit()
	})
	if err != nil && !Made(err) {
		return nil, 0, err
	}
	return changed, deleted, err
}

// checkedSettings is every setting as it is and as change would leave it, and the keys that
// differ, once each value of change has been checked.
func (s *Store) checkedSettings(tx *sql.Tx, change SettingsChange) (before, after map[string]json.RawMessage, changed []string, err error) {
	w, err := sqliteWorkspace(tx, s.root)
	if err != nil {
		return nil, nil, nil, err
	}
	if revisionOf(w.Raw) != change.Revision {
		return nil, nil, nil, ErrWorkspaceChanged
	}
	current := settingsFrom(w)
	if current.Err != nil {
		// The error can quote the file, so only the file is named.
		return nil, nil, nil, &RulesError{Path: w.Path, Reason: "the settings cannot be read, so nothing was written"}
	}
	next := workspace{Path: w.Path, Raw: w.Raw, Values: maps.Clone(w.Values)}
	keys := slices.Sorted(maps.Keys(change.Values))
	if change.Source != nil {
		keys = []string{settingSources}
	}
	for _, key := range keys {
		value, err := change.value(key, w)
		if err != nil {
			return nil, nil, nil, err
		}
		if value == nil {
			delete(next.Values, key)
		} else {
			next.Values[key] = value
		}
		if !sameSetting(w.Values[key], value) {
			changed = append(changed, key)
		}
	}
	read := settingsFrom(next)
	// The gates limit each other, so they are judged as they will be together.
	for _, key := range changed {
		if err := read.checkGates(map[string]string{key: ""}); err != nil {
			return nil, nil, nil, &SettingError{key, err.Error()}
		}
	}
	if read.Err != nil {
		return nil, nil, nil, &SettingError{strings.Join(changed, ", "), "Rolecall could not read the settings with this value"}
	}
	return w.Values, next.Values, changed, nil
}

// PreviewSettings is what ChangeSettings would replace, by key, and what with: a key removed
// is not in after. Sources are listed by the fields that say something, so one written out
// with its defaults is the same as one without. It writes nothing.
func (s *Store) PreviewSettings(change SettingsChange) (before, after map[string]json.RawMessage, err error) {
	if !s.Imported() {
		return nil, nil, ErrNotImported
	}
	tx, err := s.db.Begin()
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = tx.Rollback() }()
	was, next, changed, err := s.checkedSettings(tx, change)
	if err != nil {
		return nil, nil, err
	}
	return previewed(was, changed), previewed(next, changed), nil
}

func previewed(values map[string]json.RawMessage, keys []string) map[string]json.RawMessage {
	out := map[string]json.RawMessage{}
	for _, key := range keys {
		value, set := values[key]
		if !set {
			continue
		}
		if key == settingSources {
			value = plainSources(value)
		}
		out[key] = value
	}
	return out
}

// plainSources is sources as a list of what each entry says (sourceEntry.meaning), or raw
// when an entry cannot be read, so that none is left out unsaid.
func plainSources(raw json.RawMessage) json.RawMessage {
	entries, list := sourceEntries(raw), []json.RawMessage{}
	if json.Unmarshal(raw, &list) == nil && len(list) != len(entries) {
		return raw
	}
	said := []map[string]any{}
	for _, entry := range entries {
		said = append(said, entry.meaning())
	}
	out, err := json.Marshal(said)
	if err != nil {
		return raw
	}
	return out
}

// value is the checked value to store for key, nil to remove it.
func (c SettingsChange) value(key string, w workspace) (json.RawMessage, error) {
	value, before := c.Values[key], w.Values[key]
	if c.Source != nil {
		// Only the entry is held to the size limit: the list may already be past it.
		next, _, err := c.Source.apply(before)
		if err != nil {
			return nil, err
		}
		return c.sources(next, before, w.Values[settingSearchRules])
	}
	if !set(value) {
		value = nil
	}
	refuse := func(reason string) (json.RawMessage, error) { return nil, &SettingError{key, reason} }
	if value != nil && !c.Restoring {
		if sameSetting(before, value) {
			return before, nil
		}
		if len(value) > maxSettingBytes {
			return refuse("is too large: at most 64 KiB")
		}
	}
	var err error
	switch key {
	case settingSources:
		return c.sources(value, before, w.Values[settingSearchRules])
	case settingSearchArea:
		if value != nil {
			value, err = checkSearchArea(value, before, c.Restoring)
		}
	case settingSearchRules:
		if value != nil {
			value, err = mergeSearchRules(value, before, w.Values[settingSources], c.Restoring)
		}
	case settingBlockers, settingDropBlockers:
		if value != nil {
			err = checkBlockerSetting(key, value, c.Compile)
		}
	case GateResumePages, GateLetterCap, GateLetterMin, GateSkillsMin, GateSkillsMax:
		if value != nil {
			_, err = whole(value, key, 0)
		}
	case templatePresetKey:
		if value != nil {
			preset, ok := jsonText(value)
			if !ok {
				return refuse("wants text")
			}
			err = CheckTemplatePreset(preset)
		}
	default:
		return refuse("is not a setting a client can write")
	}
	if err != nil {
		return refuse(err.Error())
	}
	return value, nil
}

var errSettingShape = errors.New("does not have the shape SCHEMA.md gives it")

// plainText reports text a Desktop form could hold: trimmed, not blank, on one line and
// without any of the characters that separate one entry from the next there.
func plainText(text, separators string) bool {
	return text != "" && text == strings.TrimSpace(text) && !strings.ContainsAny(text, separators) &&
		!strings.ContainsFunc(text, unicode.IsControl)
}

// checkSearchArea is value as it is stored. A write that leaves preferred_place out keeps
// the one there, while places still names it.
func checkSearchArea(value, before json.RawMessage, restoring bool) (json.RawMessage, error) {
	keys, fields, err := orderedObject(value)
	if err != nil {
		return nil, errSettingShape
	}
	var area struct {
		Places    []string `json:"places"`
		Remote    string   `json:"remote"`
		Preferred *string  `json:"preferred_place"`
	}
	if json.Unmarshal(value, &area) != nil || slices.ContainsFunc(area.Places, func(p string) bool { return strings.TrimSpace(p) == "" }) {
		return nil, errors.New("wants places, a list of names that are not blank, and remote, text")
	}
	if area.Remote != "" && !slices.Contains(RemoteRules, area.Remote) {
		return nil, errors.New("remote must be in-places, in-country, anywhere or no")
	}
	if restoring {
		return value, nil
	}
	if slices.ContainsFunc(keys, func(k string) bool { return k != "places" && k != "remote" && k != "preferred_place" }) {
		return nil, errors.New("takes only places, remote and preferred_place")
	}
	if area.Places == nil || area.Remote == "" {
		return nil, errors.New("wants both places and remote")
	}
	var old struct {
		Places    []string `json:"places"`
		Preferred any      `json:"preferred_place"`
	}
	_ = json.Unmarshal(before, &old)
	for _, p := range area.Places {
		if !slices.Contains(old.Places, p) && !plainText(p, ",") {
			return nil, errors.New("each new place is one name, without commas or surrounding spaces")
		}
	}
	preferred := ""
	if _, given := fields["preferred_place"]; !given {
		preferred, _ = old.Preferred.(string)
	} else if area.Preferred != nil && *area.Preferred != "" {
		preferred = *area.Preferred
		if placeAmong(preferred, area.Places) == "" {
			return nil, errors.New("preferred_place must be one of places")
		}
	}
	return searchAreaValue(area.Places, area.Remote, preferred)
}

// searchRuleKeys are the keys of search_rules.
var searchRuleKeys = []string{RuleMaxPostingAge, RuleExpiryWarning, RuleAmbiguousLabels, RuleMaxApplicants, RuleMaxContract, RuleExcludeTitles}

// mergeSearchRules checks submitted fields against both readers, then updates just
// those fields. A restore puts back the whole saved object.
func mergeSearchRules(value, before, sources json.RawMessage, restoring bool) (json.RawMessage, error) {
	keys, fields, err := orderedObject(value)
	if err != nil {
		return nil, errSettingShape
	}
	if _, err := strictSearchRules(value, sources); err != nil {
		return nil, err
	}
	rules, err := decodeSearchRules(value)
	if err != nil {
		return nil, errSettingShape
	}
	if restoring {
		return value, nil
	}
	if len(keys) == 0 {
		return before, nil
	}
	for name := range rules.MaxApplicants {
		if !plainText(name, ",") {
			return nil, errors.New("each max_applicants name is one Source name, without commas")
		}
	}
	for label := range rules.AmbiguousAgeLabels {
		if !plainText(label, ",=") {
			return nil, errors.New("each ambiguous_age_labels label is one line without commas or =")
		}
	}
	current := map[string]json.RawMessage{}
	if set(before) {
		if _, current, err = orderedObject(before); err != nil {
			return nil, errSettingShape
		}
	}
	for _, key := range keys {
		field := fields[key]
		switch {
		case !slices.Contains(searchRuleKeys, key):
			if !sameSetting(current[key], field) {
				return nil, errors.New("takes only " + strings.Join(searchRuleKeys, ", "))
			}
		case set(field):
			current[key] = field
		default:
			delete(current, key)
		}
	}
	return json.Marshal(current)
}

func checkBlockerSetting(key string, value json.RawMessage, compile BlockerCompiler) error {
	if compile == nil {
		return errors.New("cannot be checked")
	}
	var err error
	if key == settingBlockers {
		var list []any
		if json.Unmarshal(value, &list) != nil {
			return errors.New("wants a list of texts or [pattern, label] pairs")
		}
		_, err = compile(list, nil)
	} else {
		var dropped []string
		if json.Unmarshal(value, &dropped) != nil {
			return errors.New("wants a list of default blocker names")
		}
		_, err = compile(nil, dropped)
	}
	return err // the compiler names the entry and never quotes it
}

// sourceEntry is one Source of either form of `sources`.
type sourceEntry struct {
	name   string
	raw    json.RawMessage
	fields map[string]json.RawMessage
}

// sourceEntries reads sources in either form, the older object one entry per platform. An
// entry that cannot be read is left out.
func sourceEntries(raw json.RawMessage) []sourceEntry {
	if !set(raw) {
		return nil
	}
	list, err := sourceItems(raw)
	if err != nil {
		return nil
	}
	var out []sourceEntry
	for _, item := range list {
		_, fields, err := orderedObject(item)
		if err != nil {
			continue
		}
		name, _ := jsonText(fields["name"])
		out = append(out, sourceEntry{name, item, fields})
	}
	return out
}

// meaning is the entry's fields without those that only spell out a default.
func (e sourceEntry) meaning() map[string]any {
	out := map[string]any{}
	for key, raw := range e.fields {
		d := json.NewDecoder(bytes.NewReader(raw))
		d.UseNumber()
		var v any
		if d.Decode(&v) != nil || v == nil || (key == "enabled" && v == true) || (key == keySourceAccess && v == AccessUnknown) {
			continue
		}
		out[key] = v
	}
	return out
}

// onlyDisables reports that next is was, switched off or as it stood.
func onlyDisables(was, next sourceEntry) bool {
	a, b := was.meaning(), next.meaning()
	if b["enabled"] == false {
		delete(a, "enabled")
		delete(b, "enabled")
	}
	x, errX := json.Marshal(a)
	y, errY := json.Marshal(b)
	return errX == nil && errY == nil && bytes.Equal(x, y)
}

func findEntry(entries []sourceEntry, name string) (sourceEntry, bool) {
	i := slices.IndexFunc(entries, func(e sourceEntry) bool { return e.name == name })
	if i < 0 {
		return sourceEntry{}, false
	}
	return entries[i], true
}

// keepStoredKeys is each entry as it will be stored: one the Owner already has keeps the keys
// this build does not know, and is the stored bytes themselves when nothing else differs.
// It updates entries to match and returns their raw forms in order.
func keepStoredKeys(entries, old []sourceEntry) ([]json.RawMessage, error) {
	list := []json.RawMessage{}
	for i, entry := range entries {
		if was, ok := findEntry(old, entry.name); ok {
			for _, key := range slices.Sorted(maps.Keys(was.fields)) {
				if _, given := entry.fields[key]; !given && !slices.Contains(registryFields, key) {
					next, err := setObjectKey(entry.raw, key, was.fields[key])
					if err != nil {
						return nil, err
					}
					entry.raw, entry.fields[key] = next, was.fields[key]
				}
			}
			if sameSetting(was.raw, entry.raw) {
				entry.raw = was.raw
			}
			entries[i] = entry
		}
		list = append(list, entry.raw)
	}
	return list, nil
}

// sources checks a new value of `sources` and works out, from the value stored, whether it
// adds, changes or enables a Source. Removing the key brings back the default Sources, so
// that needs confirming too. A write is stored as the list, keeping the keys this build
// does not know on the entries it names again.
func (c SettingsChange) sources(value, before, rules json.RawMessage) (json.RawMessage, error) {
	refuse := func(reason string) (json.RawMessage, error) { return nil, &SettingError{settingSources, reason} }
	confirmed := func(out json.RawMessage) (json.RawMessage, error) {
		if c.Confirmed || sameSetting(before, out) {
			return out, nil
		}
		return nil, ErrSourceUnconfirmed
	}
	if value == nil {
		return confirmed(nil)
	}
	var list []json.RawMessage
	if json.Unmarshal(value, &list) != nil {
		if _, err := readPlatformTargets(value); err != nil {
			return refuse(strings.TrimPrefix(err.Error(), "sources: "))
		}
	}
	old, entries := sourceEntries(before), sourceEntries(value)
	if !c.Restoring {
		stored, err := keepStoredKeys(entries, old)
		if err != nil {
			return nil, err
		}
		// An entry that is not an object is left out of entries, so it is refused here.
		var given []json.RawMessage
		if json.Unmarshal(value, &given) == nil && len(given) != len(stored) {
			return refuse("each Source wants a name")
		}
		value = joinList(stored)
	}
	if json.Unmarshal(value, &list) == nil {
		if _, _, err := readRegistry(list); err != nil {
			return refuse(err.Error())
		}
		if len(decodeSources(value)) != len(list) {
			return refuse("a field of a Source has the wrong type")
		}
	}
	if _, err := strictSearchRules(rules, value); err != nil {
		return refuse(err.Error())
	}
	needs := false
	for i, entry := range entries {
		was, ok := findEntry(old, entry.name)
		if ok && onlyDisables(was, entry) {
			continue
		}
		needs = true
		if !c.Restoring {
			if reason := checkNewSource(entry, was); reason != "" {
				return refuse(fmt.Sprintf("sources[%d]: %s", i, reason))
			}
		}
	}
	// An empty list over no key removes the default Sources and adds none.
	if needs {
		return confirmed(value)
	}
	return value, nil
}

// checkNewSource is why an entry a client adds or changes is not one Desktop's form could
// write, or "". A field left as it was is not judged again.
func checkNewSource(entry, was sourceEntry) string {
	changed := func(key string) bool {
		raw, ok := entry.fields[key]
		return ok && set(raw) && !sameSetting(was.fields[key], raw)
	}
	for key := range entry.fields {
		if changed(key) && !slices.Contains(registryFields, key) {
			return "has a field SCHEMA.md does not give a Source"
		}
	}
	if changed(keySourceName) && !plainText(entry.name, "") {
		return "name is one line without surrounding spaces"
	}
	if changed(keySourceKind) {
		kind, _ := jsonText(entry.fields[keySourceKind])
		if !validSourceKind(kind) {
			return "kind must be company or job_board"
		}
	}
	if changed(keySourceURL) {
		address, ok := jsonText(entry.fields[keySourceURL])
		if !ok || address != "" && (!plainText(address, " ") || URLKey(address) == "") {
			return "url must be a full http:// or https:// address"
		}
	}
	if kind, _ := jsonText(entry.fields[keySourceType]); kind != SourceAPI && (changed(keySourcePlatform) || changed(keySourceTargets)) {
		return "only an api Source has a platform and targets"
	}
	if changed(keySourceTargets) {
		targets, ok := targetList(entry.fields[keySourceTargets])
		if !ok || slices.ContainsFunc(targets, func(t string) bool { return !plainText(t, ",") }) {
			return "targets is a list of board names, without commas"
		}
	}
	if changed(keySourceRules) {
		var rules, old map[string]json.RawMessage
		if json.Unmarshal(entry.fields[keySourceRules], &rules) != nil {
			return "rules wants whole numbers"
		}
		_ = json.Unmarshal(was.fields[keySourceRules], &old)
		for key, value := range rules {
			var n int
			switch {
			case sameSetting(old[key], value):
			case !slices.Contains(sourceRuleKeys, key):
				return "rules takes only max_applicants and max_posting_age_days"
			case json.Unmarshal(value, &n) != nil:
				return "rules wants whole numbers"
			}
		}
	}
	return ""
}

// SettingValues is every setting that is set, with the revision of exactly these values.
// ownerOnly preferences are left out: no client reads them here.
func (s *Store) SettingValues() (map[string]json.RawMessage, Revision, error) {
	w, err := s.readWorkspace()
	if err != nil {
		return nil, "", err
	}
	if w.ParseErr != nil {
		return nil, "", &ParseError{Path: w.Path, Reason: w.ParseErr}
	}
	values := maps.Clone(w.Values)
	for _, key := range ownerOnly {
		delete(values, key)
	}
	return values, revisionOf(w.Raw), nil
}
