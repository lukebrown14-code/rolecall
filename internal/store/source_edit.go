package store

// A client's change to one Source of `sources` (docs/reference/mcp.md → Workspace settings),
// so that it never has to send the others back. Every other entry is written as the bytes it
// was stored as.

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// What a SourceEdit does.
const (
	SourceAdd    = "add"
	SourceUpdate = "update"
	SourceRemove = "remove"
)

// ErrNoSource reports a name no entry of `sources` has.
var ErrNoSource = errors.New("no Source has this name")

// SourceEdit changes the one Source called Name.
type SourceEdit struct {
	// Action is SourceAdd, SourceUpdate or SourceRemove.
	Action string
	Name   string
	// Fields are the whole fields of an added Source, or those an update replaces, where
	// JSON null removes one. The name is not among them: an entry is not renamed this way.
	Fields map[string]json.RawMessage
	// AddTargets and RemoveTargets change single boards of an api Source in an update.
	AddTargets, RemoveTargets []string
}

// keptSource is a removed Source as deleted_items holds it. Entry is a string so that its
// bytes come back as they were.
type keptSource struct {
	Entry    string `json:"entry"`
	Position int    `json:"position"`
}

// apply is `sources` as e leaves it, given as it is stored, and the entry a removal takes.
func (e SourceEdit) apply(before json.RawMessage) (json.RawMessage, *keptSource, error) {
	refuse := func(reason string) (json.RawMessage, *keptSource, error) {
		return nil, nil, &SettingError{settingSources, reason}
	}
	targets := len(e.AddTargets) + len(e.RemoveTargets)
	switch {
	case strings.TrimSpace(e.Name) == "":
		return refuse("name the Source")
	case e.Action != SourceAdd && e.Action != SourceUpdate && e.Action != SourceRemove:
		return refuse("action must be add, update or remove")
	case e.Action == SourceRemove && (len(e.Fields) > 0 || targets > 0):
		return refuse("a removal takes only the name")
	case e.Action == SourceAdd && targets > 0:
		return refuse("an added Source takes its boards in fields.targets")
	case e.Action == SourceUpdate && len(e.Fields) == 0 && targets == 0:
		return refuse("an update changes fields, add_targets or remove_targets")
	}
	for key := range e.Fields {
		if key == keySourceName || !slices.Contains(registryFields, key) {
			return refuse("fields takes the fields SCHEMA.md gives a Source, apart from name")
		}
	}
	// With no key the default Sources are used, and a list of one would replace them all.
	if !set(before) {
		if e.Action == SourceAdd {
			return refuse("there is no Source list yet, so the default Sources apply and one added alone would replace them. Write the whole list with update_settings first")
		}
		return nil, nil, ErrNoSource
	}
	list, err := sourceItems(before)
	if err != nil {
		return refuse("is neither a list nor an object")
	}
	i := slices.IndexFunc(list, func(item json.RawMessage) bool { return sourceName(item) == e.Name })
	var removed *keptSource
	switch {
	case e.Action == SourceAdd:
		if slices.ContainsFunc(list, func(item json.RawMessage) bool { return strings.EqualFold(sourceName(item), e.Name) }) {
			return refuse("a Source with this name is already listed")
		}
		name, err := json.Marshal(e.Name)
		if err != nil {
			return nil, nil, err
		}
		entry, err := e.entry(json.RawMessage(`{"name":` + string(name) + `}`))
		if err != nil {
			return nil, nil, err
		}
		list = append(list, entry)
	case i < 0:
		return nil, nil, ErrNoSource
	case e.Action == SourceRemove:
		removed = &keptSource{Entry: string(list[i]), Position: i}
		list = slices.Delete(list, i, i+1)
	default:
		if list[i], err = e.entry(list[i]); err != nil {
			return nil, nil, err
		}
	}
	return joinList(list), removed, nil
}

// entry is one Source with the fields and boards of e.
func (e SourceEdit) entry(entry json.RawMessage) (json.RawMessage, error) {
	refuse := func(reason string) (json.RawMessage, error) { return nil, &SettingError{settingSources, reason} }
	var err error
	for _, key := range registryFields {
		value, given := e.Fields[key]
		if !given {
			continue
		}
		if !set(value) {
			value = nil
		}
		if key == keySourceRules {
			if value, err = keepUnknownRules(entry, value); err != nil {
				return nil, err
			}
		}
		if entry, err = setObjectKey(entry, key, value); err != nil {
			return nil, err
		}
	}
	if len(e.AddTargets)+len(e.RemoveTargets) > 0 {
		_, fields, err := orderedObject(entry)
		if err != nil {
			return nil, err
		}
		if _, whole := e.Fields[keySourceTargets]; whole {
			return refuse("send either fields.targets or add_targets and remove_targets")
		}
		if kind, _ := jsonText(fields[keySourceType]); kind != SourceAPI {
			return refuse("only an api Source has targets")
		}
		targets, ok := targetList(fields[keySourceTargets])
		if !ok {
			return refuse("wants a list of targets")
		}
		for _, target := range e.RemoveTargets {
			if !slices.Contains(targets, target) {
				return refuse("remove_targets names a board this Source does not have")
			}
			targets = slices.DeleteFunc(targets, func(t string) bool { return t == target })
		}
		for _, target := range e.AddTargets {
			if !slices.Contains(targets, target) {
				targets = append(targets, target)
			}
		}
		value, err := json.Marshal(append([]string{}, targets...))
		if err != nil {
			return nil, err
		}
		if entry, err = setObjectKey(entry, keySourceTargets, value); err != nil {
			return nil, err
		}
	}
	if len(entry) > maxSettingBytes {
		return refuse("is too large: at most 64 KiB a Source")
	}
	return entry, nil
}

// keepUnknownRules is the rules object to store for entry: given, with the keys entry's own
// rules hold that Rolecall does not know. A given of nil removes only the known ones.
func keepUnknownRules(entry, given json.RawMessage) (json.RawMessage, error) {
	_, fields, err := orderedObject(entry)
	if err != nil {
		return nil, err
	}
	merged := fields[keySourceRules]
	if _, _, err := orderedObject(merged); err != nil {
		return given, nil // nothing stored to keep
	}
	var keys []string
	var values map[string]json.RawMessage
	if given != nil {
		if keys, values, err = orderedObject(given); err != nil {
			return given, nil // not an object, so it is refused as it stands
		}
	}
	for _, key := range sourceRuleKeys {
		if !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	for _, key := range keys {
		value := values[key]
		if !set(value) && slices.Contains(sourceRuleKeys, key) {
			value = nil
		}
		if merged, err = setObjectKey(merged, key, value); err != nil {
			return nil, err
		}
	}
	if string(merged) == "{}" {
		return nil, nil
	}
	return merged, nil
}

// sourceItems is the entries of either form of `sources`, the older object as one api entry
// a platform.
func sourceItems(raw json.RawMessage) ([]json.RawMessage, error) {
	list := []json.RawMessage{}
	if json.Unmarshal(raw, &list) == nil {
		return list, nil
	}
	keys, targets, err := orderedObject(raw)
	if err != nil {
		return nil, err
	}
	for _, platform := range keys {
		item, err := json.Marshal(map[string]any{keySourceName: platform, keySourceType: SourceAPI, keySourcePlatform: platform, keySourceTargets: targets[platform]})
		if err != nil {
			return nil, err
		}
		list = append(list, item)
	}
	return list, nil
}

func sourceName(item json.RawMessage) string {
	_, fields, err := orderedObject(item)
	if err != nil {
		return ""
	}
	name, _ := jsonText(fields[keySourceName])
	return name
}

// joinList is list as a JSON array, each element the bytes given: json.Marshal would
// rewrite characters such as the & of a URL.
func joinList(list []json.RawMessage) json.RawMessage {
	parts := make([][]byte, len(list))
	for i, item := range list {
		parts[i] = item
	}
	return slices.Concat([]byte("["), bytes.Join(parts, []byte(",")), []byte("]"))
}

// restoreSource puts a removed Source back where it was, leaving the others.
func (s *Store) restoreSource(name string, kept keptSource) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	w, err := sqliteWorkspace(tx, s.root)
	if err != nil {
		return err
	}
	before := w.Values[settingSources]
	if !set(before) {
		return fmt.Errorf("%w: there is no Source list now, so the default Sources apply and this one would replace them", ErrRestoreBlocked)
	}
	list, err := sourceItems(before)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(list, func(item json.RawMessage) bool { return strings.EqualFold(sourceName(item), name) }) {
		return fmt.Errorf("%w: a Source named %q is listed", ErrRestoreBlocked, name)
	}
	// A Source the Sweep cannot read would stop every Sweep, so it stays a deleted item.
	if _, err := strictSearchRules(nil, joinList([]json.RawMessage{json.RawMessage(kept.Entry)})); err != nil {
		return fmt.Errorf("%w: its %s. Add the Source again with valid rules instead", ErrRestoreBlocked, strings.TrimPrefix(err.Error(), "sources "))
	}
	list = slices.Insert(list, min(kept.Position, len(list)), json.RawMessage(kept.Entry))
	if err := s.replaceSetting(tx, settingSources, before, joinList(list)); err != nil {
		return err
	}
	return tx.Commit()
}
