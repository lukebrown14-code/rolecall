package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
)

// A NULL Track identifies Workspace defaults. The stable Track ID retains overrides on rename.
const searchPreferencesSchema = discoverySchema + `
CREATE TABLE IF NOT EXISTS search_preferences (
 track_id INTEGER REFERENCES tracks(id) ON DELETE CASCADE,
 category TEXT NOT NULL CHECK(category IN ('salary','location','arrangement','sources','search')),
 value TEXT CHECK(value IS NULL OR json_valid(value)),
 revision INTEGER NOT NULL CHECK(revision > 0)
) STRICT;
CREATE UNIQUE INDEX IF NOT EXISTS search_preferences_scope
ON search_preferences(coalesce(track_id,0),category);
`

var ErrSearchPreferencesInvalid = errors.New("invalid search preferences")

const (
	PreferenceThresholds  = "thresholds"
	PreferenceSalary      = "salary"
	PreferenceLocation    = "location"
	PreferenceArrangement = "arrangement"
	PreferenceSources     = "sources"
	PreferenceSearch      = "search"
)

// SearchCriteria holds Owner context for each preference strength.
type SearchCriteria struct {
	Required    string `json:"required,omitempty"`
	Prefer      string `json:"prefer,omitempty"`
	Avoid       string `json:"avoid,omitempty"`
	DealBreaker string `json:"deal_breaker,omitempty"`
}

// SearchPreferenceValues is a patch when used as input. An omitted category
// leaves it alone, while a present empty value explicitly clears the category.
type SearchPreferenceValues struct {
	Thresholds  *DiscoveryThresholds `json:"thresholds,omitempty"`
	Salary      *string              `json:"salary,omitempty" jsonschema:"salary constraint including currency and period as relevant"`
	Location    *SearchArea          `json:"location,omitempty"`
	Arrangement *[]string            `json:"arrangement,omitempty"`
	Sources     *[]string            `json:"sources,omitempty" jsonschema:"names from the Source registry"`
	Search      *SearchCriteria      `json:"search,omitempty"`
}

type SearchPreferences struct {
	Track       string                 `json:"track,omitempty"`
	Revision    Revision               `json:"revision"`
	Effective   SearchPreferenceValues `json:"effective"`
	Origins     map[string]string      `json:"origins"`
	SourceNames []string               `json:"source_names"`
	// Saved names the categories this scope holds itself rather than by default, so an undo
	// can tell "written" from "never set". It is left out of the revision and of MCP.
	Saved map[string]bool `json:"-"`
}

// Each entry points to the optional typed value for a persisted category.
func searchPreferenceCategories(values *SearchPreferenceValues) map[string]any {
	return map[string]any{
		PreferenceThresholds: &values.Thresholds, PreferenceSalary: &values.Salary, PreferenceLocation: &values.Location,
		PreferenceArrangement: &values.Arrangement, PreferenceSources: &values.Sources,
		PreferenceSearch: &values.Search,
	}
}

func searchPreferenceError(message string) error {
	return fmt.Errorf("%w: %s", ErrSearchPreferencesInvalid, message)
}

func (s *Store) SearchPreferences(track string) (SearchPreferences, error) {
	if !s.Imported() {
		return SearchPreferences{}, searchPreferenceError("requires migrated settings")
	}
	tx, err := s.db.Begin()
	if err != nil {
		return SearchPreferences{}, err
	}
	defer func() { _ = tx.Rollback() }()
	result, _, err := readSearchPreferences(tx, s.root, track)
	return result, err
}

func readSearchPreferences(tx *sql.Tx, root, track string) (SearchPreferences, sql.NullInt64, error) {
	result := SearchPreferences{Track: track, Origins: map[string]string{}, SourceNames: []string{}, Saved: map[string]bool{}}
	var id sql.NullInt64
	if track != "" {
		id.Valid = true
		if err := tx.QueryRow("SELECT id FROM tracks WHERE name=?", track).Scan(&id.Int64); err != nil {
			return result, id, err
		}
	}
	w, err := sqliteWorkspace(tx, root)
	if err != nil {
		return result, id, err
	}
	ws := settingsFrom(w)
	if ws.Err != nil {
		return result, id, ws.Err
	}
	enabled := []string{}
	for _, source := range ws.SourceList {
		result.SourceNames = append(result.SourceNames, source.Name)
		if source.On() {
			enabled = append(enabled, source.Name)
		}
	}
	empty := ""
	arrangements := []string{}
	remote := ws.Remote
	if !slices.Contains(RemoteRules, remote) {
		remote = RemoteInPlaces
	}
	result.Effective = SearchPreferenceValues{
		Thresholds: &DiscoveryThresholds{MinimumFit: RatingMedium}, Salary: &empty, Location: &SearchArea{Places: ws.Places, Remote: remote},
		Arrangement: &arrangements, Sources: &enabled, Search: &SearchCriteria{},
	}
	defaultOrigin := "global"
	if track != "" {
		defaultOrigin = "inherited"
	}
	fields := searchPreferenceCategories(&result.Effective)
	for category := range fields {
		result.Origins[category] = defaultOrigin
	}
	rows, err := tx.Query(`SELECT track_id, category, value, revision FROM (
 SELECT track_id,category,value,revision FROM search_preferences
 UNION ALL SELECT track_id,'thresholds',CASE WHEN minimum_fit IS NOT NULL THEN
 json_object('minimum_fit',minimum_fit,'minimum_interest',minimum_interest) END, revision FROM discovery_thresholds)
		WHERE track_id IS NULL OR track_id=? ORDER BY track_id NULLS FIRST, category`, id)
	if err != nil {
		return result, id, err
	}
	defer func() { _ = rows.Close() }()
	revisions := []int64{id.Int64}
	for rows.Next() {
		var scope sql.NullInt64
		var category string
		var value sql.NullString
		var revision int64
		if err := rows.Scan(&scope, &category, &value, &revision); err != nil {
			return result, id, err
		}
		revisions = append(revisions, revision)
		if value.Valid {
			if err := json.Unmarshal([]byte(value.String), fields[category]); err != nil {
				return result, id, err
			}
			if scope.Valid {
				result.Origins[category] = "override"
			}
			if scope.Valid == id.Valid {
				result.Saved[category] = true
			}
		}
	}
	if err := rows.Err(); err != nil {
		return result, id, err
	}
	snapshot, err := json.Marshal(result)
	if err != nil {
		return result, id, err
	}
	counters, err := json.Marshal(revisions)
	if err != nil {
		return result, id, err
	}
	result.Revision = revisionOf(append(snapshot, counters...))
	return result, id, nil
}

// SaveSearchPreferences applies selected changes and resets in one transaction.
func (s *Store) SaveSearchPreferences(track string, revision Revision, patch SearchPreferenceValues, reset []string) error {
	if track == "" && len(reset) > 0 {
		return searchPreferenceError(resetNeedsTrack)
	}
	return s.saveSearchPreferences(track, revision, patch, reset)
}

const resetNeedsTrack = "reset requires a Track and a category without a replacement value"

// RestoreSearchPreference puts one category back as was held it, for an undo. A category that
// had only its default goes back to having only its default.
func (s *Store) RestoreSearchPreference(was SearchPreferences, category string) error {
	return s.exclusively(func(s *Store) error {
		now, err := s.SearchPreferences(was.Track)
		if err != nil {
			return err
		}
		if !was.Saved[category] {
			return s.saveSearchPreferences(was.Track, now.Revision, SearchPreferenceValues{}, []string{category})
		}
		all, err := json.Marshal(searchPreferenceCategories(&was.Effective)[category])
		if err != nil {
			return err
		}
		var patch SearchPreferenceValues
		field, ok := searchPreferenceCategories(&patch)[category]
		if !ok {
			return ErrSearchPreferencesInvalid
		}
		if err := json.Unmarshal(all, field); err != nil {
			return err
		}
		return s.saveSearchPreferences(was.Track, now.Revision, patch, nil)
	})
}

// SamePreference reports whether one category is saved alike in both.
func SamePreference(a, b SearchPreferences, category string) bool {
	if a.Saved[category] != b.Saved[category] {
		return false
	}
	if !a.Saved[category] {
		return true // only its default, which other settings decide
	}
	x, errX := json.Marshal(searchPreferenceCategories(&a.Effective)[category])
	y, errY := json.Marshal(searchPreferenceCategories(&b.Effective)[category])
	return errX == nil && errY == nil && sameSettingsJSON(x, y)
}

// UndoSearchPreference puts one category back as was held it, only while it is still as
// left, which is how the change being undone saved it.
func (s *Store) UndoSearchPreference(was, left SearchPreferences, category string) error {
	return s.exclusively(func(s *Store) error {
		now, err := s.SearchPreferences(was.Track)
		if errors.Is(err, sql.ErrNoRows) {
			return UndoRefused(was.Track + " is no longer a Track, so nothing was changed.")
		}
		if err != nil {
			return err
		}
		if !SamePreference(now, left, category) {
			return UndoRefused("That search preference has changed since, so it was left as it is. Change it again if you want the old value.")
		}
		return s.RestoreSearchPreference(was, category)
	})
}

func (s *Store) saveSearchPreferences(track string, revision Revision, patch SearchPreferenceValues, reset []string) error {
	if !s.Imported() {
		return searchPreferenceError("requires migrated settings")
	}
	return s.exclusively(func(s *Store) error {
		tx, err := s.db.Begin()
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()
		current, id, err := readSearchPreferences(tx, s.root, track)
		if err != nil {
			return err
		}
		if revision != current.Revision {
			return ErrWorkspaceChanged
		}
		if err := patch.Validate(current.SourceNames); err != nil {
			return err
		}
		fields := searchPreferenceCategories(&patch)
		changes := map[string]sql.NullString{}
		for category, field := range fields {
			value, err := json.Marshal(field)
			if err != nil {
				return err
			}
			if set(value) {
				changes[category] = sql.NullString{String: string(value), Valid: true}
			}
		}
		for _, category := range reset {
			if _, ok := fields[category]; !ok || changes[category].Valid {
				return searchPreferenceError(resetNeedsTrack)
			}
			changes[category] = sql.NullString{}
		}
		// Global location is the existing Search area, also used by Sweep.
		if track == "" && patch.Location != nil {
			// The location patch holds no preferred place, so carry the Workspace's over.
			w, err := sqliteWorkspace(tx, s.root)
			if err != nil {
				return err
			}
			value, err := searchAreaValue(patch.Location.Places, patch.Location.Remote, settingsFrom(w).PreferredPlace)
			if err != nil {
				return err
			}
			if err := s.replaceSetting(tx, settingSearchArea, w.Values[settingSearchArea], value); err != nil {
				return err
			}
			changes[PreferenceLocation] = sql.NullString{}
		}
		for category, value := range changes {
			if category == PreferenceThresholds {
				var fit sql.NullString
				var interest Rating
				if patch.Thresholds != nil {
					fit = sql.NullString{String: string(patch.Thresholds.MinimumFit), Valid: true}
					interest = patch.Thresholds.MinimumInterest
				}
				if _, err := tx.Exec(`INSERT INTO discovery_thresholds(track_id,minimum_fit,minimum_interest,revision)
 VALUES(?,?,?,1) ON CONFLICT DO UPDATE SET minimum_fit=excluded.minimum_fit,minimum_interest=excluded.minimum_interest,revision=revision+1`, id, fit, interest); err != nil {
					return err
				}
				continue
			}

			if _, err := tx.Exec(`INSERT INTO search_preferences(track_id,category,value,revision)
				VALUES(?,?,?,1) ON CONFLICT DO UPDATE SET value=excluded.value, revision=revision+1`, id, category, value); err != nil {
				return err
			}
		}
		return tx.Commit()
	})
}

// Validate checks settings from either a saved edit or a one-off request.
func (v SearchPreferenceValues) Validate(sources []string) error {
	if v.Thresholds != nil && !v.Thresholds.valid() {
		return searchPreferenceError("choose a minimum Fit and optional minimum Interest from Low, Medium or High")
	}
	if v.Location != nil {
		if !slices.Contains(RemoteRules, v.Location.Remote) {
			return searchPreferenceError("choose a remote policy: in-places, in-country, anywhere or no")
		}
	}
	if v.Arrangement != nil {
		for _, arrangement := range *v.Arrangement {
			if !slices.Contains(WorkArrangements, arrangement) {
				return searchPreferenceError("work arrangement must be on-site, hybrid or remote")
			}
		}
	}
	if v.Sources != nil {
		for _, name := range *v.Sources {
			if !slices.Contains(sources, name) {
				return searchPreferenceError(fmt.Sprintf("unknown Source %q", name))
			}
		}
	}
	for _, list := range []*[]string{v.Arrangement, v.Sources} {
		if list == nil {
			continue
		}
		seen := map[string]bool{}
		for _, item := range *list {
			if seen[item] {
				return searchPreferenceError(fmt.Sprintf("duplicate value %q", item))
			}
			seen[item] = true
		}
	}
	if v.Location != nil && slices.ContainsFunc(v.Location.Places, func(place string) bool {
		return strings.TrimSpace(place) == ""
	}) {
		return searchPreferenceError("location names cannot be blank")
	}
	return nil
}
