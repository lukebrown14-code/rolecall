package store

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
)

// guardrailsKey is the preference that holds the mode the Owner gave each Guardrail
// (ADR-0024). Like trustedLinksKey it is the Owner's alone. No MCP tool writes it, and a
// settings tool's allow-list must never include it.
const guardrailsKey = "ai_guardrails"

// Guardrail names one of the six Guardrails, as the preference spells it.
type Guardrail string

const (
	GuardrailProfile      Guardrail = "profile"
	GuardrailFormAnswers  Guardrail = "form_answers"
	GuardrailApplications Guardrail = "applications"
	GuardrailDocuments    Guardrail = "documents"
	GuardrailTracks       Guardrail = "tracks"
	GuardrailSettings     Guardrail = "settings"
)

// Guardrails are the six, in the order they are shown.
var Guardrails = []Guardrail{GuardrailProfile, GuardrailFormAnswers, GuardrailApplications, GuardrailDocuments, GuardrailTracks, GuardrailSettings}

// Name is the Guardrail as the Owner and a client read it.
func (g Guardrail) Name() string {
	switch g {
	case GuardrailProfile:
		return "Profile"
	case GuardrailFormAnswers:
		return "Form answers"
	case GuardrailApplications:
		return "Applications"
	case GuardrailDocuments:
		return "Documents and files"
	case GuardrailTracks:
		return "Tracks"
	case GuardrailSettings:
		return "Search and settings"
	}
	return string(g)
}

// GuardrailMode is what happens when a client tries a change a Guardrail covers.
type GuardrailMode string

const (
	GuardrailBlock GuardrailMode = "block"
	// GuardrailAsk has the client ask the Owner to approve each change.
	GuardrailAsk   GuardrailMode = "ask"
	GuardrailAllow GuardrailMode = "allow"
)

// guardrailModes are the modes, strictest first.
var guardrailModes = []GuardrailMode{GuardrailBlock, GuardrailAsk, GuardrailAllow}

// guardrailUnset is the mode of a Guardrail the Owner has not set (ADR-0024).
const guardrailUnset = GuardrailAsk

// Stricter is whichever of m and other lets a client do less. A mode that is not known is
// Block.
func (m GuardrailMode) Stricter(other GuardrailMode) GuardrailMode {
	if other.freedom() < m.freedom() {
		m = other
	}
	return guardrailModes[m.freedom()]
}

// freedom is m's place in guardrailModes: the higher, the more a client may do. A mode that
// is not known has Block's.
func (m GuardrailMode) freedom() int {
	return max(slices.Index(guardrailModes, m), 0)
}

// ErrGuardrailNotOwner refuses a change to a Guardrail from anyone but the Owner.
var ErrGuardrailNotOwner = errors.New("only the Owner can change an AI guardrail, in Rolecall")

// GuardrailModes is the mode in force for each of the six Guardrails, read afresh. A stored
// mode that is unreadable or not known is Block. With an error every one is Block.
func (s *Store) GuardrailModes() (map[Guardrail]GuardrailMode, error) {
	w, err := s.readWorkspace()
	if err == nil && w.ParseErr != nil {
		err = &ParseError{Path: w.Path, Reason: w.ParseErr}
	}
	return modesInForce(w, err), err
}

// modesInForce is the mode in force for each Guardrail in w, or Block for all when err is set.
func modesInForce(w workspace, err error) map[Guardrail]GuardrailMode {
	stored, readable := storedGuardrails(w)
	modes := make(map[Guardrail]GuardrailMode, len(Guardrails))
	for _, g := range Guardrails {
		switch raw, set := stored[string(g)]; {
		case err != nil || !readable:
			modes[g] = GuardrailBlock
		case !set:
			modes[g] = guardrailUnset
		default:
			modes[g] = storedMode(raw)
		}
	}
	return modes
}

// storedGuardrails is the preference in w by Guardrail, and whether it could be read. One
// that is absent reads as nothing set; null or anything else but an object does not read.
func storedGuardrails(w workspace) (stored map[string]json.RawMessage, readable bool) {
	raw, set := w.Values[guardrailsKey]
	if !set {
		return nil, true
	}
	_, stored, err := orderedObject(raw)
	return stored, err == nil
}

// storedMode is one stored mode, or Block for a value that is not one.
func storedMode(raw json.RawMessage) GuardrailMode {
	var mode GuardrailMode
	if json.Unmarshal(raw, &mode) != nil || !slices.Contains(guardrailModes, mode) {
		return GuardrailBlock
	}
	return mode
}

// SetGuardrailModes sets the Guardrails named in change, all in one transaction, and records
// each one it changes in the activity log. The others keep what they hold: one never set
// stays unset, and when the stored modes cannot be read the others are written as the Block
// they were in force as. Only the Owner's Store may call it: a Store from AsHarness or
// KeepingPrevious, which clients write through, is refused.
func (s *Store) SetGuardrailModes(change map[Guardrail]GuardrailMode) error {
	return s.setGuardrailModes(nil, change)
}

func (s *Store) setGuardrailModes(was, change map[Guardrail]GuardrailMode) error {
	if s.versionActor() != actorOwner {
		return ErrGuardrailNotOwner
	}
	for g, mode := range change {
		if !slices.Contains(Guardrails, g) || !slices.Contains(guardrailModes, mode) {
			return fmt.Errorf("there is no AI guardrail %q with mode %q", g, mode)
		}
	}
	var changed []Guardrail
	err := s.exclusively(func(tx *Store) error {
		w, err := tx.readWorkspace()
		if err != nil {
			return err
		}
		if was != nil {
			if err := guardrailsStillAre(w, was, change); err != nil {
				return err
			}
		}
		stored, readable := storedGuardrails(w)
		next := map[string]json.RawMessage{}
		if readable {
			maps.Copy(next, stored)
		}
		for _, g := range Guardrails {
			mode, asked := change[g]
			if !asked {
				if readable {
					continue
				}
				mode = GuardrailBlock
			}
			value, err := json.Marshal(mode)
			if err != nil {
				return err
			}
			if old, set := next[string(g)]; set && sameSetting(old, value) {
				continue
			}
			next[string(g)] = value
			if asked {
				changed = append(changed, g)
			}
		}
		if len(changed) == 0 {
			return nil
		}
		value, err := json.Marshal(next)
		if err != nil {
			return err
		}
		return tx.changeSetting(guardrailsKey, value)
	})
	if err != nil && !Made(err) {
		return err
	}
	for _, g := range changed {
		s.RecordActivity(Activity{Event: "guardrail", Source: "settings", Guardrail: g.Name(), Mode: change[g], Outcome: "ok"})
	}
	return err
}

// askInsteadOfAllow sets every Guardrail stored as exactly "allow" to "ask" in the staged
// Workspace at stage, so an old choice cannot come back with a restore (ADR-0024). It
// returns the ones it changed. A mode never set, one that is not known and a preference that
// does not read stay as stored. It records nothing: the restored Workspace has no history of
// the choice. The database is closed before it returns.
func askInsteadOfAllow(stage string) (changed []Guardrail, err error) {
	db, err := workspaceDB(stage)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	var raw []byte
	switch err = db.QueryRow("SELECT value FROM preferences WHERE name=?", guardrailsKey).Scan(&raw); {
	case errors.Is(err, sql.ErrNoRows):
		return nil, nil
	case err != nil:
		return nil, err
	}
	keys, stored, err := orderedObject(raw)
	if err != nil {
		return nil, nil
	}
	for _, g := range Guardrails {
		if mode, set := stored[string(g)]; set && storedMode(mode) == GuardrailAllow {
			stored[string(g)] = json.RawMessage(`"ask"`)
			changed = append(changed, g)
		}
	}
	if len(changed) == 0 {
		return nil, nil
	}
	var next bytes.Buffer
	next.WriteByte('{')
	for i, key := range keys {
		name, err := json.Marshal(key)
		if err != nil {
			return nil, err
		}
		if i > 0 {
			next.WriteByte(',')
		}
		next.Write(name)
		next.WriteByte(':')
		next.Write(stored[key])
	}
	next.WriteByte('}')
	_, err = db.Exec("UPDATE preferences SET value=? WHERE name=?", next.String(), guardrailsKey)
	return changed, err
}
