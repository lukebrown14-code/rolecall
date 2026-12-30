package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// DefaultExpiryWarningDays is how close to max_posting_age_days a Lead is before it is
// flagged, when search_rules sets no expiry_warning_days.
const DefaultExpiryWarningDays = 5

// The search_rules keys of workspace.json.
const (
	RuleMaxPostingAge   = "max_posting_age_days"
	RuleExpiryWarning   = "expiry_warning_days"
	RuleAmbiguousLabels = "ambiguous_age_labels"
	RuleMaxApplicants   = "max_applicants"
	RuleMaxContract     = "max_contract_months"
)

// What an ambiguous age label does to a Lead that shows it.
const (
	LabelDiscard = "discard"
	LabelKeep    = "keep"
)

// SearchRules are the search_rules of workspace.json: the Search rules the Sweep applies.
// A zero int is an unset rule; ExpiryWarningDays is the effective value, default 5.
type SearchRules struct {
	MaxPostingAgeDays int
	ExpiryWarningDays int
	// AmbiguousAgeLabels maps a label ("1mo ago") to discard or keep.
	AmbiguousAgeLabels map[string]string
	// MaxApplicants maps a Source name to the most applicants a Lead from it may have.
	MaxApplicants     map[string]int
	MaxContractMonths int
	// Set names the keys search_rules sets itself.
	Set map[string]bool
	// SourceAge maps a Source name, lower case, to its own rules.max_posting_age_days,
	// which wins over MaxPostingAgeDays for Leads from it (WithSources fills it).
	SourceAge map[string]int
}

// WithSources is r with each Source's own max_posting_age_days. A value under 1 is not a limit and is left out.
func (r SearchRules) WithSources(sources []Source) SearchRules {
	r.SourceAge = map[string]int{}
	for _, s := range sources {
		if days := s.Rules[RuleMaxPostingAge]; days >= 1 {
			r.SourceAge[sourceKey(s.Name)] = days
		}
	}
	return r
}

// AgeLimit is the max_posting_age_days for a Lead whose meta.yml source is source: its
// Source's own limit, matched by name ignoring case, else the global one. 0 is no limit.
func (r SearchRules) AgeLimit(source string) int {
	if days, ok := r.SourceAge[sourceKey(source)]; ok {
		return days
	}
	return r.MaxPostingAgeDays
}

// sourceKey is the registry name a source string refers to:
// "Greenhouse:canva" is "greenhouse".
func sourceKey(source string) string {
	name, _, _ := strings.Cut(source, ":")
	return strings.ToLower(strings.TrimSpace(name))
}

// The Source types a sources entry can name.
const (
	SourceAPI     = "api"
	SourceBrowser = "browser"
	SourceManual  = "manual"
)

// SourceTypes are the valid Source types, and SourcePlatforms the platforms an api Source reads.
var (
	SourceTypes     = []string{SourceAPI, SourceBrowser, SourceManual}
	SourcePlatforms = []string{"greenhouse", "ashby", "lever", "smartrecruiters", "michaelpage"}
	// SourceAccess is what a Source's last test found: whether the Sweep can read it.
	SourceAccess = []string{"works", "403", "login wall", "cloudflare", "unknown"}
)

// AccessUnknown is the access of a Source never tested.
const AccessUnknown = "unknown"

// Source kinds describe what is listed, independently of how a Source is searched.
const (
	SourceCompany  = "company"
	SourceJobBoard = "job_board"
)

func validSourceKind(kind string) bool {
	return kind == SourceCompany || kind == SourceJobBoard
}

// Source is one entry of the sources registry: where the Sweep looks for Leads.
type Source struct {
	Name             string         `json:"name"`
	Type             string         `json:"type"`
	Kind             string         `json:"kind,omitempty"`
	Platform         string         `json:"platform,omitempty"`
	Targets          []string       `json:"targets,omitempty"`
	URL              string         `json:"url,omitempty"`
	Access           string         `json:"access,omitempty"`
	Enabled          *bool          `json:"enabled,omitempty"`
	AgeFormat        string         `json:"age_format,omitempty"`
	ApplicantsFormat string         `json:"applicants_format,omitempty"`
	Notes            string         `json:"notes,omitempty"`
	Rules            map[string]int `json:"rules,omitempty"`
}

// UnmarshalJSON treats older, unrecognised kind values as unset.
func (s *Source) UnmarshalJSON(data []byte) error {
	type sourceFields Source
	raw := struct {
		*sourceFields
		Kind json.RawMessage `json:"kind"`
	}{sourceFields: (*sourceFields)(s)}
	if err := json.Unmarshal(data, &raw); err != nil {
		return err
	}
	s.Kind = ""
	if kind, _ := jsonText(raw.Kind); validSourceKind(kind) {
		s.Kind = kind
	}
	return nil
}

// EffectiveKind returns the Owner's choice or the default for the Source's Platform.
func (s Source) EffectiveKind() string {
	if validSourceKind(s.Kind) {
		return s.Kind
	}
	switch s.Platform {
	case "greenhouse", "ashby", "lever", "smartrecruiters":
		return SourceCompany
	case "michaelpage":
		return SourceJobBoard
	default:
		return ""
	}
}

// On reports whether the Source is enabled: true unless enabled is false.
func (s Source) On() bool { return s.Enabled == nil || *s.Enabled }

// AccessText is the Source's access, unknown when unset.
func (s Source) AccessText() string {
	if s.Access == "" {
		return AccessUnknown
	}
	return s.Access
}

// decodeSearchRules reads the search_rules object; a missing key is all defaults.
func decodeSearchRules(raw json.RawMessage) (SearchRules, error) {
	out := SearchRules{ExpiryWarningDays: DefaultExpiryWarningDays, Set: map[string]bool{}}
	if raw == nil {
		return out, nil
	}
	var r struct {
		MaxPostingAge   *int              `json:"max_posting_age_days"`
		ExpiryWarning   *int              `json:"expiry_warning_days"`
		AmbiguousLabels map[string]string `json:"ambiguous_age_labels"`
		MaxApplicants   map[string]int    `json:"max_applicants"`
		MaxContract     *int              `json:"max_contract_months"`
	}
	if err := json.Unmarshal(raw, &r); err != nil {
		return out, err
	}
	set := func(key string, src *int, dst *int) {
		if src != nil {
			*dst = *src
			out.Set[key] = true
		}
	}
	set(RuleMaxPostingAge, r.MaxPostingAge, &out.MaxPostingAgeDays)
	set(RuleExpiryWarning, r.ExpiryWarning, &out.ExpiryWarningDays)
	set(RuleMaxContract, r.MaxContract, &out.MaxContractMonths)
	if r.AmbiguousLabels != nil {
		out.AmbiguousAgeLabels, out.Set[RuleAmbiguousLabels] = r.AmbiguousLabels, true
	}
	if r.MaxApplicants != nil {
		out.MaxApplicants, out.Set[RuleMaxApplicants] = r.MaxApplicants, true
	}
	return out, nil
}

// decodeSources reads sources in either form: the legacy object (platform → targets),
// read as one enabled api Source per platform, or the list of entries. An entry that is
// not an object is skipped.
func decodeSources(raw json.RawMessage) []Source {
	if raw == nil {
		return nil
	}
	if keys, values, err := orderedObject(raw); err == nil {
		out := make([]Source, 0, len(keys))
		for _, k := range keys {
			var targets []string
			_ = json.Unmarshal(values[k], &targets)
			out = append(out, Source{Name: k, Type: SourceAPI, Platform: k, Targets: targets})
		}
		return out
	}
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) != nil {
		return nil
	}
	var out []Source
	for _, item := range list {
		var src Source
		if json.Unmarshal(item, &src) == nil && src.Name != "" {
			out = append(out, src)
		}
	}
	return out
}

// SetSearchRule writes one search_rules key from text as the Owner typed it. Empty text
// clears the key. The day and month rules take a whole number (max_posting_age_days and
// max_contract_months above 0, expiry_warning_days 0 or more); max_applicants takes
// "linkedin 100, seek 50" and ambiguous_age_labels "1mo ago = discard, 4w ago = keep".
// Every other key keeps its value and place; a refused value writes nothing.
func (s *Store) SetSearchRule(key, text string) error {
	text = strings.TrimSpace(text)
	var value json.RawMessage
	if text != "" {
		var err error
		if value, err = ruleValue(key, text); err != nil {
			return err
		}
	} else if !slices.Contains(searchRuleKeys, key) {
		return fmt.Errorf("unknown Search rule %q", key)
	}
	return s.setSearchRule(key, value)
}

// SetApplicantCap sets the most applicants a Lead from one Source may have, or lifts the
// limit when most is 0. The other Sources' limits stay.
func (s *Store) SetApplicantCap(source string, most int) error {
	return s.exclusively(func(s *Store) error {
		ws, err := s.Settings()
		if err != nil || ws.Err != nil {
			return errors.Join(err, ws.Err)
		}
		caps := maps.Clone(ws.Rules.MaxApplicants)
		maps.DeleteFunc(caps, func(name string, _ int) bool { return sourceKey(name) == sourceKey(source) })
		if most > 0 {
			if caps == nil {
				caps = map[string]int{}
			}
			caps[source] = most
		}
		return s.setSearchRule(RuleMaxApplicants, mapOrNone(caps))
	})
}

// SetAgeLabel says what to do with an ad whose age a Source gives only as label: LabelKeep,
// LabelDiscard, or "" to forget the label. The other labels stay.
func (s *Store) SetAgeLabel(label, action string) error {
	label = strings.Join(strings.Fields(label), " ")
	if label == "" {
		return errors.New("enter the age as the job board writes it, like 1mo ago")
	}
	if action != "" && action != LabelKeep && action != LabelDiscard {
		return errors.New("choose Keep or Skip")
	}
	return s.exclusively(func(s *Store) error {
		ws, err := s.Settings()
		if err != nil || ws.Err != nil {
			return errors.Join(err, ws.Err)
		}
		labels := maps.Clone(ws.Rules.AmbiguousAgeLabels)
		delete(labels, label)
		if action != "" {
			if labels == nil {
				labels = map[string]string{}
			}
			labels[label] = action
		}
		return s.setSearchRule(RuleAmbiguousLabels, mapOrNone(labels))
	})
}

// mapOrNone is a rule's map as it is saved: an empty one clears the rule.
func mapOrNone[V any](m map[string]V) json.RawMessage {
	if len(m) == 0 {
		return nil
	}
	raw, _ := json.Marshal(m)
	return raw
}

// setSearchRule writes one key of search_rules; nil takes the key away.
func (s *Store) setSearchRule(key string, value json.RawMessage) error {
	return s.exclusively(func(s *Store) error {
		w, err := s.readWorkspace()
		if err != nil {
			return err
		}
		if w.ParseErr != nil {
			return fmt.Errorf("%s is not valid JSON, not writing: %w", w.Path, w.ParseErr)
		}
		obj := []byte("{}")
		if raw, ok := w.Values[settingSearchRules]; ok {
			obj = raw
		}
		next, err := setObjectKey(obj, key, value)
		if err != nil {
			return fmt.Errorf("search_rules: %w", err)
		}
		return s.setWorkspaceKey(settingSearchRules, next)
	})
}

// ruleValue is the JSON a Search rule's typed text stands for, or why it is refused.
func ruleValue(key, text string) (json.RawMessage, error) {
	switch key {
	case RuleMaxPostingAge, RuleMaxContract, RuleExpiryWarning:
		n, err := strconv.Atoi(text)
		if err != nil || n < 0 || (n == 0 && key != RuleExpiryWarning) {
			if key == RuleExpiryWarning {
				return nil, errors.New("enter whole days, 0 or more")
			}
			return nil, errors.New("enter a whole number above 0")
		}
		return json.Marshal(n)
	case RuleMaxApplicants:
		caps, err := ParseApplicantCaps(text)
		if err != nil {
			return nil, err
		}
		return json.Marshal(caps)
	case RuleAmbiguousLabels:
		labels, err := ParseAgeLabels(text)
		if err != nil {
			return nil, err
		}
		return json.Marshal(labels)
	}
	return nil, fmt.Errorf("unknown Search rule %q", key)
}

// ParseApplicantCaps reads "linkedin 100, seek 50": a Source name then a whole number,
// comma-separated.
func ParseApplicantCaps(text string) (map[string]int, error) {
	out := map[string]int{}
	for _, part := range strings.Split(text, ",") {
		if part = strings.TrimSpace(part); part == "" {
			continue
		}
		i := strings.LastIndexAny(part, " \t=:")
		n, err := strconv.Atoi(strings.TrimSpace(part[i+1:]))
		name := strings.TrimSpace(strings.TrimRight(part[:max(i, 0)], " \t=:"))
		if i < 0 || err != nil || n < 0 || name == "" {
			return nil, fmt.Errorf("write each cap as a Source then a number, like linkedin 100, not %q", part)
		}
		out[name] = n
	}
	return out, nil
}

// ParseAgeLabels reads "1mo ago = discard, 4w ago = keep".
func ParseAgeLabels(text string) (map[string]string, error) {
	out := map[string]string{}
	for _, part := range strings.Split(text, ",") {
		if part = strings.TrimSpace(part); part == "" {
			continue
		}
		label, action, ok := strings.Cut(part, "=")
		label, action = strings.Join(strings.Fields(label), " "), strings.ToLower(strings.TrimSpace(action))
		if !ok || label == "" || (action != LabelDiscard && action != LabelKeep) {
			return nil, fmt.Errorf("write each label as label = discard or label = keep, not %q", part)
		}
		out[label] = action
	}
	return out, nil
}

// FormatApplicantCaps is max_applicants as the Owner types it: "linkedin 100, seek 50".
func FormatApplicantCaps(caps map[string]int) string {
	names := slices.Sorted(maps.Keys(caps))
	parts := make([]string, len(names))
	for i, n := range names {
		parts[i] = n + " " + strconv.Itoa(caps[n])
	}
	return strings.Join(parts, ", ")
}

// FormatAgeLabels is ambiguous_age_labels as the Owner types it: "1mo ago = discard".
func FormatAgeLabels(labels map[string]string) string {
	names := slices.Sorted(maps.Keys(labels))
	parts := make([]string, len(names))
	for i, n := range names {
		parts[i] = n + " = " + labels[n]
	}
	return strings.Join(parts, ", ")
}

// SetSourceEnabled turns the named Source on or off. A legacy sources object is
// rewritten as the list, keeping every platform and target.
func (s *Store) SetSourceEnabled(name string, on bool) error {
	return s.changeSources(func(list []json.RawMessage) ([]json.RawMessage, error) {
		for i, item := range list {
			var src Source
			if json.Unmarshal(item, &src) == nil && src.Name == name {
				enabled, _ := json.Marshal(on)
				next, err := setObjectKey(item, "enabled", enabled)
				if err != nil {
					return nil, err
				}
				list[i] = next
				return list, nil
			}
		}
		return nil, fmt.Errorf("no Source named %q", name)
	})
}

// AddSource appends a Source to the registry. The name must be new, the type api,
// browser or manual, and an api Source names one of SourcePlatforms. A legacy sources
// object is rewritten as the list, keeping every platform and target.
func (s *Store) AddSource(src Source) error {
	src, err := checkSource(src)
	if err != nil {
		return err
	}
	return s.changeSources(func(list []json.RawMessage) ([]json.RawMessage, error) {
		if err := nameFree(list, src.Name, ""); err != nil {
			return nil, err
		}
		raw, err := json.Marshal(src)
		if err != nil {
			return nil, err
		}
		return append(list, raw), nil
	})
}

// UpdateSource rewrites the named Source's name, type, kind, platform, targets, URL and access,
// by the rules AddSource checks. Its other keys (enabled, notes, rules and the rest) and
// its place in the list are kept.
func (s *Store) UpdateSource(name string, src Source) error {
	_, err := s.UpdateSourceWithUndo(name, src)
	return err
}

// UpdateSourceWithUndo captures the raw entry during the update so Undo can restore all
// its fields, including legacy values the current form cannot write.
func (s *Store) UpdateSourceWithUndo(name string, src Source) (func(*Store) error, error) {
	src, err := checkSource(src)
	if err != nil {
		return nil, err
	}
	fields, err := sourceFields(src)
	if err != nil {
		return nil, err
	}
	var before, after json.RawMessage
	err = s.replaceSource(name, src.Name, func(item json.RawMessage, old Source) (json.RawMessage, error) {
		before = item
		for _, key := range sourceFormKeys {
			if key == keySourceKind && src.Kind == "" && old.Kind == "" {
				continue
			}
			if item, err = setObjectKey(item, key, fields[key]); err != nil {
				return nil, err
			}
		}
		after = item
		return item, nil
	})
	if err != nil || sameSetting(before, after) {
		return nil, err
	}
	return func(current *Store) error {
		return current.undoSource(src.Name, name, after, func(list []json.RawMessage, i int) []json.RawMessage {
			list[i] = before
			return list
		})
	}, nil
}

// undoSource changes the entry named name, only while it is still as the change being
// undone left it. replacement is the name it will have.
func (s *Store) undoSource(name, replacement string, left json.RawMessage, edit func([]json.RawMessage, int) []json.RawMessage) error {
	return s.changeSources(func(list []json.RawMessage) ([]json.RawMessage, error) {
		i := slices.IndexFunc(list, func(item json.RawMessage) bool { return entryName(item) == name })
		if i < 0 || !sameSetting(list[i], left) {
			return nil, UndoRefused(name + " has changed since, so it was left as it is. Change it on the Job boards page.")
		}
		if err := nameFree(list, replacement, name); err != nil {
			return nil, UndoRefused(err.Error() + ", so nothing was changed. Rename it first, then edit " + name + ".")
		}
		return edit(list, i), nil
	})
}

func entryName(item json.RawMessage) string {
	var src Source
	_ = json.Unmarshal(item, &src)
	return src.Name
}

// AddSourceWithUndo is AddSource with an Undo that removes that entry, unless it has been
// changed since.
func (s *Store) AddSourceWithUndo(src Source) (func(*Store) error, error) {
	src, err := checkSource(src)
	if err != nil {
		return nil, err
	}
	raw, err := json.Marshal(src)
	if err != nil {
		return nil, err
	}
	if err := s.AddSource(src); err != nil {
		return nil, err
	}
	return func(current *Store) error {
		return current.undoSource(src.Name, src.Name, raw, func(list []json.RawMessage, i int) []json.RawMessage {
			return slices.Delete(list, i, i+1)
		})
	}, nil
}

// RemoveSourceWithUndo is RemoveSource with an Undo that puts that entry back, every key it
// had included, and leaves the others as they then are.
func (s *Store) RemoveSourceWithUndo(name string) (func(*Store) error, error) {
	var removed json.RawMessage
	var prev, next string
	var at int
	err := s.changeSources(func(list []json.RawMessage) ([]json.RawMessage, error) {
		names := make([]string, len(list))
		for i, item := range list {
			names[i] = entryName(item)
		}
		if at = slices.Index(names, name); at < 0 {
			return nil, fmt.Errorf("no Source named %q", name)
		}
		removed, prev, next = list[at], neighbour(names, at-1), neighbour(names, at+1)
		return slices.Delete(list, at, at+1), nil
	})
	if err != nil {
		return nil, err
	}
	return func(current *Store) error {
		return current.changeSources(func(list []json.RawMessage) ([]json.RawMessage, error) {
			if err := nameFree(list, name, ""); err != nil {
				return nil, UndoRefused(err.Error() + " again, so nothing was changed. Check it on the Job boards page.")
			}
			names := make([]string, len(list))
			for i, item := range list {
				names[i] = entryName(item)
			}
			return slices.Insert(list, placeAgain(names, at, prev, next), removed), nil
		})
	}, nil
}

func (s *Store) replaceSource(name, replacement string, edit func(json.RawMessage, Source) (json.RawMessage, error)) error {
	return s.changeSources(func(list []json.RawMessage) ([]json.RawMessage, error) {
		if err := nameFree(list, replacement, name); err != nil {
			return nil, err
		}
		for i, item := range list {
			var old Source
			if json.Unmarshal(item, &old) != nil || old.Name != name {
				continue
			}
			updated, err := edit(item, old)
			if err != nil {
				return nil, err
			}
			list[i] = updated
			return list, nil
		}
		return nil, fmt.Errorf("no Source named %q", name)
	})
}

// sourceFormKeys are the keys of a Source its form edits; UpdateSource keeps every other.
var sourceFormKeys = []string{keySourceName, keySourceType, keySourceKind, keySourcePlatform, keySourceTargets, keySourceURL, keySourceAccess}

// The keys of a Source named more than once; keySourceURL is its search page.
const (
	keySourceName     = "name"
	keySourcePlatform = "platform"
	keySourceTargets  = "targets"
	keySourceType     = "type"
	keySourceKind     = "kind"
	keySourceURL      = "url"
	keySourceAccess   = "access"
)

// sourceFields is a Source's JSON keys and values; an empty optional key is absent.
func sourceFields(src Source) (map[string]json.RawMessage, error) {
	raw, err := json.Marshal(src)
	if err != nil {
		return nil, err
	}
	var fields map[string]json.RawMessage
	err = json.Unmarshal(raw, &fields)
	return fields, err
}

// checkSource trims a Source's name and checks it by the registry's rules: a name, a
// known type and access, and a platform for an api Source. Only an api Source keeps a
// platform and targets.
func checkSource(src Source) (Source, error) {
	src.Name = strings.TrimSpace(src.Name)
	switch {
	case src.Name == "":
		return src, errors.New("a Source needs a name")
	case !slices.Contains(SourceTypes, src.Type):
		return src, errors.New("type must be api, browser or manual")
	case src.Type == SourceAPI && !slices.Contains(SourcePlatforms, src.Platform):
		return src, errors.New("an api Source needs a platform: " + strings.Join(SourcePlatforms, ", "))
	case src.Kind != "" && !validSourceKind(src.Kind):
		return src, errors.New("kind must be company or job_board")
	case src.Access != "" && !slices.Contains(SourceAccess, src.Access):
		return src, errors.New("access must be one of " + strings.Join(SourceAccess, ", "))
	}
	if src.Type != SourceAPI {
		src.Platform, src.Targets = "", nil
	}
	return src, nil
}

// nameFree refuses a Source name the list already holds, in any case, other than the
// Source named self (the one being edited).
func nameFree(list []json.RawMessage, name, self string) error {
	for _, item := range list {
		var other Source
		if json.Unmarshal(item, &other) == nil && other.Name != self && strings.EqualFold(other.Name, name) {
			return fmt.Errorf("a Source named %q is already listed", other.Name)
		}
	}
	return nil
}

// RemoveSource takes the named Source off the registry, as the undo of AddSource does.
func (s *Store) RemoveSource(name string) error {
	return s.changeSources(func(list []json.RawMessage) ([]json.RawMessage, error) {
		return slices.DeleteFunc(list, func(item json.RawMessage) bool {
			var src Source
			return json.Unmarshal(item, &src) == nil && src.Name == name
		}), nil
	})
}

// SourcesRaw is the `sources` key of workspace.json as written, or nil when the key is
// absent. It lets a removal be undone with every key an entry had, including the ones this
// build does not know.
func (s *Store) SourcesRaw() (json.RawMessage, error) {
	w, err := s.readWorkspace()
	if err != nil {
		return nil, err
	}
	if w.ParseErr != nil {
		return nil, fmt.Errorf("%s is not valid JSON, not writing: %w", w.Path, w.ParseErr)
	}
	return w.Values[settingSources], nil
}

// SetSourcesRaw replaces the `sources` key with raw, as SourcesRaw read it. An absent raw
// is written as an empty list, so a removal never leaves the key missing.
func (s *Store) SetSourcesRaw(raw json.RawMessage) error {
	if raw == nil {
		raw = json.RawMessage("[]")
	}
	return s.setWorkspaceKey(settingSources, raw)
}

// changeSources rewrites sources as a list through change. The list form keeps every
// entry as written; the legacy object becomes one api entry per platform.
func (s *Store) changeSources(change func([]json.RawMessage) ([]json.RawMessage, error)) error {
	return s.exclusively(func(s *Store) error {
		w, err := s.readWorkspace()
		if err != nil {
			return err
		}
		if w.ParseErr != nil {
			return fmt.Errorf("%s is not valid JSON, not writing: %w", w.Path, w.ParseErr)
		}
		raw := w.Values[settingSources]
		var list []json.RawMessage
		if raw != nil && json.Unmarshal(raw, &list) != nil {
			if _, _, err := orderedObject(raw); err != nil {
				return fmt.Errorf("%s: sources is neither a list nor an object", w.Path)
			}
			for _, src := range decodeSources(raw) {
				item, err := json.Marshal(src)
				if err != nil {
					return err
				}
				list = append(list, item)
			}
		}
		list, err = change(list)
		if err != nil {
			return err
		}
		if list == nil {
			list = []json.RawMessage{}
		}
		value, err := json.Marshal(list)
		if err != nil {
			return err
		}
		return s.setWorkspaceKey(settingSources, value)
	})
}

// setObjectKey sets key in a JSON object, keeping the other keys and their order; a nil
// value removes it.
func setObjectKey(obj json.RawMessage, key string, value json.RawMessage) (json.RawMessage, error) {
	keys, values, err := orderedObject(obj)
	if err != nil {
		return nil, err
	}
	if value == nil {
		keys = slices.DeleteFunc(keys, func(k string) bool { return k == key })
		delete(values, key)
	} else {
		if _, ok := values[key]; !ok {
			keys = append(keys, key)
		}
		values[key] = value
	}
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
	return out.Bytes(), nil
}
