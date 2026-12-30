package store

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
)

// Default Build gates, as the build applies them when workspace.json sets none.
const (
	DefaultResumePageTarget = 2
	DefaultLetterWordCap    = 350
	DefaultLetterWordMin    = 150
	DefaultKeySkillsMin     = 8
	DefaultKeySkillsMax     = 12
)

// WorkspaceSettings is workspace.json as the Settings screen shows it. A missing file or
// key means the default. An unreadable file sets Err and leaves the rest at defaults.
type WorkspaceSettings struct {
	ResumePageTarget int
	TemplatePreset   string
	Path             string
	Err              error // parse or schema error for a workspace.json this build cannot use
	ErrLine          int   // the line Err names, or 0 when unknown
	Tracks           []string
	Places           []string
	Remote           string
	// PreferredPlace is the one of Places whose roles are listed first, or "".
	PreferredPlace string
	LetterWordCap  int
	LetterWordMin  int
	KeySkillsMin   int
	KeySkillsMax   int
	Sources        int // entries in sources
	// Rules are the Search rules; SourceList is the sources registry, a legacy object
	// read as one api Source per platform.
	Rules      SearchRules
	SourceList []Source
	Blockers   int // entries in blockers
	// Visa is the Owner's visa limits; PayFX overrides DefaultPayFX.
	Visa  Visa
	PayFX map[string]float64
	// Schema is the workspace.json schema, 1 when the key is absent. NewerSchema marks a
	// schema above 1, so the screen can say the file is from a newer rolecall.
	Schema      int
	NewerSchema bool
	// Set names the gate keys workspace.json sets itself; the rest are the defaults.
	Set map[string]bool
}

// Settings reads workspace.json without writing it. Invalid JSON is reported in Err, not
// returned, so the screen can show it; only an I/O failure is an error.
func (s *Store) Settings() (WorkspaceSettings, error) {
	ws, _, err := s.SettingsRevision()
	return ws, err
}

// SettingsRevision is Settings together with the revision of the exact workspace.json
// bytes it was read from, so a later write can be refused when the file changed after the
// page was drawn (Expect). The settings and the revision come from one read, so a form can
// never carry a revision that does not match the values it shows.
func (s *Store) SettingsRevision() (WorkspaceSettings, Revision, error) {
	w, err := s.readWorkspace()
	if err != nil {
		return WorkspaceSettings{}, "", err
	}
	return settingsFrom(w), revisionOf(w.Raw), nil
}

// settingsFrom projects the fields the Settings screen shows from one read of
// workspace.json.
func settingsFrom(w workspace) WorkspaceSettings {
	out := WorkspaceSettings{
		Path:             w.Path,
		Schema:           1,
		ResumePageTarget: DefaultResumePageTarget,
		LetterWordCap:    DefaultLetterWordCap, LetterWordMin: DefaultLetterWordMin,
		KeySkillsMin: DefaultKeySkillsMin, KeySkillsMax: DefaultKeySkillsMax,
		Rules: SearchRules{ExpiryWarningDays: DefaultExpiryWarningDays, Set: map[string]bool{}},
	}
	if w.Raw == nil {
		return out
	}
	if w.ParseErr != nil {
		out.Err = w.ParseErr
		out.ErrLine = syntaxLine(w.Raw, w.ParseErr)
		return out
	}
	// A schema this build cannot use stops the screen: it must not offer edits that would
	// be refused, and the Owner needs to see why.
	if version, err := w.schema(); err != nil {
		out.Schema, out.Err, out.NewerSchema = version, err, version > 1
		return out
	} else {
		out.Schema = version
	}
	// decode reads one top-level key; a key present but of the wrong shape is a file error.
	decode := func(key string, dst any) bool {
		raw, ok := w.Values[key]
		if !ok {
			return true
		}
		if err := json.Unmarshal(raw, dst); err != nil {
			out.Err = fmt.Errorf("%s: %w", w.Path, err)
			return false
		}
		return true
	}
	if !decode(settingTracks, &out.Tracks) {
		return out
	}
	var area struct {
		Places []string `json:"places"`
		Remote string   `json:"remote"`
		// Preferred is any so that a value of the wrong shape only names no Place.
		Preferred any `json:"preferred_place"`
	}
	if !decode(settingSearchArea, &area) {
		return out
	}
	out.Places, out.Remote = area.Places, area.Remote
	preferred, _ := area.Preferred.(string)
	out.PreferredPlace = placeAmong(preferred, area.Places)
	out.Set = map[string]bool{}
	if _, ok := w.Values[settingSearchArea]; ok {
		out.Set[settingSearchArea] = true
	}
	for _, g := range []struct {
		key string
		dst *int
	}{
		{GateResumePages, &out.ResumePageTarget},
		{GateLetterCap, &out.LetterWordCap}, {GateLetterMin, &out.LetterWordMin},
		{GateSkillsMin, &out.KeySkillsMin}, {GateSkillsMax, &out.KeySkillsMax},
	} {
		if !decode(g.key, g.dst) {
			return out
		}
		if _, ok := w.Values[g.key]; ok {
			out.Set[g.key] = true
		}
	}
	if err := CheckResumePageTarget(out.ResumePageTarget); err != nil {
		out.Err = fmt.Errorf("%s: %w", w.Path, err)
		return out
	}
	if _, set := w.Values[templatePresetKey]; set {
		if !decode(templatePresetKey, &out.TemplatePreset) {
			return out
		}
		if err := CheckTemplatePreset(out.TemplatePreset); err != nil {
			out.Err = fmt.Errorf("%s: %w", w.Path, err)
			return out
		}
	}
	rules, err := decodeSearchRules(w.Values[settingSearchRules])
	if err != nil {
		out.Err = fmt.Errorf("%s: search_rules: %w", w.Path, err)
		return out
	}
	if out.Visa, err = decodeVisa(w.Values[keyVisa]); err != nil {
		out.Err = fmt.Errorf("%s: visa: %w", w.Path, err)
		return out
	}
	if out.PayFX, err = decodePayFX(w.Values[keyPayFX]); err != nil {
		out.Err = fmt.Errorf("%s: pay_fx: %w", w.Path, err)
		return out
	}
	out.SourceList = decodeSources(w.Values[settingSources])
	out.Rules = rules.WithSources(out.SourceList)
	out.Sources, out.Blockers = entryCount(w.Values[settingSources]), entryCount(w.Values[settingBlockers])
	return out
}

// syntaxLine is the 1-based line a JSON syntax error names, or 0 when the error carries no
// offset (a structural error, such as a top level that is not an object).
func syntaxLine(b []byte, err error) int {
	var syntax *json.SyntaxError
	if !errors.As(err, &syntax) || syntax.Offset <= 0 || syntax.Offset > int64(len(b)) {
		return 0
	}
	return bytes.Count(b[:syntax.Offset-1], []byte{'\n'}) + 1
}

// entryCount counts the elements of a JSON array or the keys of an object; anything else is 0.
func entryCount(raw json.RawMessage) int {
	var list []json.RawMessage
	if json.Unmarshal(raw, &list) == nil {
		return len(list)
	}
	var obj map[string]json.RawMessage
	if json.Unmarshal(raw, &obj) == nil {
		return len(obj)
	}
	return 0
}
