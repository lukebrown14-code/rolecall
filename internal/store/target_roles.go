package store

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
)

// TargetRole is one role family in a Track. Titles starts with its primary title.
type TargetRole struct {
	ID          string   `json:"id"`
	Track       string   `json:"track"`
	Category    string   `json:"category"`
	Priority    string   `json:"priority"`
	Titles      []string `json:"titles"`
	SearchTerms []string `json:"search_terms"`
	Evidence    string   `json:"evidence"`
	Gaps        string   `json:"gaps"`
	Revision    Revision `json:"revision,omitempty"`
}

// TargetRoles lists all editable roles, including those on paused Tracks.
func (s *Store) TargetRoles() ([]TargetRole, error) {
	raw, _, err := s.RoleCatalogue()
	if errors.Is(err, os.ErrNotExist) {
		return []TargetRole{}, nil
	}
	if err != nil {
		return nil, err
	}
	var catalogue struct{ Roles []json.RawMessage }
	if err = json.Unmarshal(raw, &catalogue); err != nil {
		return nil, err
	}
	roles := make([]TargetRole, 0, len(catalogue.Roles))
	for _, record := range catalogue.Roles {
		var role TargetRole
		if err := json.Unmarshal(record, &role); err != nil {
			return nil, err
		}
		role.Revision = revisionOf(record)
		roles = append(roles, role)
	}
	return roles, nil
}

// ErrRoleExists reports a new role whose ID is already taken.
var ErrRoleExists = errors.New("a role with this ID already exists; use another Role ID")

// ErrRoleChanged reports an edit at an out-of-date revision.
var ErrRoleChanged = errors.New("role changed since it was read; reopen the editor")

// ErrRoleNotFound reports an edit to a role ID that does not exist.
var ErrRoleNotFound = errors.New("role no longer exists; close the editor and reload the page")

// ErrTargetRoleInvalid reports a role that is missing required discovery fields.
var ErrTargetRoleInvalid = errors.New("invalid role")

// SaveTargetRole adds a role when Revision is empty and updates the same role
// when Revision matches. Unknown catalogue attributes survive edits.
func (s *Store) SaveTargetRole(role TargetRole) error {
	if !s.ManagesTrackDiscovery() {
		return errors.New("editing roles requires migrated settings")
	}
	if err := cleanTargetRole(&role); err != nil {
		return fmt.Errorf("%w: %s", ErrTargetRoleInvalid, err)
	}
	return s.exclusively(func(s *Store) error {
		tx, err := s.settingsDB.Begin()
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()
		if err := saveTargetRole(tx, role); err != nil {
			return err
		}
		return tx.Commit()
	})
}

func cleanTargetRole(role *TargetRole) error {
	for _, field := range []*string{&role.ID, &role.Track, &role.Category, &role.Priority, &role.Evidence, &role.Gaps} {
		*field = strings.TrimSpace(*field)
		if *field == "" {
			return errors.New("Enter a role ID, Track, category, priority, evidence and gaps")
		}
	}
	switch role.Priority {
	case "primary", "secondary", "stretch":
	default:
		return errors.New("Priority must be primary, secondary or stretch")
	}
	role.Titles, role.SearchTerms = slices.Clone(role.Titles), slices.Clone(role.SearchTerms)
	for _, list := range [][]string{role.Titles, role.SearchTerms} {
		if len(list) == 0 {
			return errors.New("Enter at least one title and one search term")
		}
		for i := range list {
			list[i] = strings.TrimSpace(list[i])
			if list[i] == "" {
				return errors.New("Titles and search terms must contain text")
			}
		}
	}
	return nil
}

func saveTargetRole(tx *sql.Tx, role TargetRole) error {
	var trackID int64
	if err := tx.QueryRow("SELECT id FROM tracks WHERE name=?", role.Track).Scan(&trackID); err != nil {
		return fmt.Errorf("find Track %q: %w", role.Track, err)
	}
	attributes, err := json.Marshal(map[string]any{"id": role.ID, "category": role.Category,
		"priority": role.Priority, "evidence": role.Evidence, "gaps": role.Gaps, "search_terms": role.SearchTerms})
	if err != nil {
		return err
	}
	var id int64
	var current []byte
	err = tx.QueryRow(`SELECT r.id, `+storedRoleJSON+` FROM target_roles r
 JOIN tracks t ON t.id=r.track_id WHERE r.legacy_id=?`, role.ID).Scan(&id, &current)
	switch {
	case errors.Is(err, sql.ErrNoRows) && role.Revision == "":
		if _, err := tx.Exec(`INSERT INTO role_catalogue VALUES(1,'{"version":1}') ON CONFLICT DO NOTHING`); err != nil {
			return err
		}
		err = tx.QueryRow(`INSERT INTO target_roles(track_id,position,attributes)
 VALUES(?,(SELECT coalesce(max(position)+1,0) FROM target_roles),?) RETURNING id`,
			trackID, string(attributes)).Scan(&id)
	case err == nil && role.Revision == revisionOf(current):
		if _, err = tx.Exec("UPDATE target_roles SET track_id=?,attributes=json_patch(attributes,?) WHERE id=?", trackID, string(attributes), id); err != nil {
			return err
		}
		_, err = tx.Exec("DELETE FROM role_aliases WHERE role_id=?", id)
	case err == nil && role.Revision == "":
		return ErrRoleExists
	case err == nil:
		return ErrRoleChanged
	case errors.Is(err, sql.ErrNoRows):
		return ErrRoleNotFound
	}
	if err != nil {
		return err
	}
	for i, title := range role.Titles {
		if _, err := tx.Exec("INSERT INTO role_aliases VALUES(?,?,?)", id, i, title); err != nil {
			return err
		}
	}
	return nil
}
