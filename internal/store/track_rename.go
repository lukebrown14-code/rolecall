package store

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// RenameImpact is what renaming a Track will touch.
type RenameImpact struct {
	Applications int  // readable Applications on the Track, archived ones included
	Roles        bool // the role catalogue has a role on the Track
}

// TrackRenameImpact counts what RenameTrack would change, without writing.
func (s *Store) TrackRenameImpact(old string) (RenameImpact, error) {
	var impact RenameImpact
	err := s.eachTrack(func(track string, malformed bool) {
		if !malformed && track == old {
			impact.Applications++
		}
	})
	if err != nil {
		return impact, err
	}
	impact.Roles, err = s.roleOnTrack(old)
	return impact, err
}

// TrackUse counts the Applications on a Track, archived and malformed ones included, so
// removing a Track is refused while anything still carries it.
func (s *Store) TrackUse(track string) (int, error) {
	n := 0
	err := s.eachTrack(func(t string, _ bool) {
		if t == track {
			n++
		}
	})
	return n, err
}

// TrackUseAll counts the Applications on every Track in one pass over the Workspace,
// archived and malformed ones included, so a caller showing each Track's use does not
// walk the whole tree once per Track.
func (s *Store) TrackUseAll() (map[string]int, error) {
	counts := map[string]int{}
	err := s.eachTrack(func(track string, _ bool) { counts[track]++ })
	return counts, err
}

// RenameTrack renames a Track across the Workspace, in one transaction: every Application
// on it (archive included), its roles and its settings follow the Track record. Folders
// never move. It returns what the rename touched.
func (s *Store) RenameTrack(old, name string) (RenameImpact, error) {
	return writing(s, func(s *Store) (RenameImpact, error) { return s.renameTrack(old, name) })
}

func (s *Store) renameTrack(old, name string) (RenameImpact, error) {
	name = strings.TrimSpace(name)
	tracks, err := s.Tracks()
	if err != nil {
		return RenameImpact{}, fmt.Errorf("workspace.json: %w", err)
	}
	i := slices.Index(tracks, old)
	if i < 0 {
		return RenameImpact{}, fmt.Errorf("Track %s is not in workspace.json", old)
	}
	if err := ValidTrackName(name, slices.Delete(tracks, i, i+1)); err != nil {
		return RenameImpact{}, err
	}
	return s.renameStoredTrack(old, name)
}

// ValidTrackName applies the rules for a new Track's name, already trimmed: a usable name
// (usableTrackName), unique ignoring case among existing, and not a folder jobs/ uses for
// something else, which doctor and the folder check skip. Every way to add or rename a Track
// uses it, so they cannot disagree about what a Track may be called.
func ValidTrackName(name string, existing []string) error {
	if err := usableTrackName(name); err != nil {
		return err
	}
	if strings.HasPrefix(name, ".") {
		return errors.New("Track name cannot start with .")
	}
	// Ignoring case, as a disk that does so has one folder for both spellings.
	for _, reserved := range nonTrackJobsEntries {
		if strings.EqualFold(name, reserved) {
			return fmt.Errorf("Track name cannot be %s", name)
		}
	}
	for _, t := range existing {
		if strings.EqualFold(t, name) {
			return fmt.Errorf("Track %s already exists", t)
		}
	}
	return nil
}

// usableTrackName is what every listed Track's name must be: non-empty and a safe folder
// name. It is looser than ValidTrackName, so a Workspace that already lists a Track named
// after a reserved folder still opens, and the Owner can rename it.
func usableTrackName(name string) error {
	switch {
	case name == "":
		return errors.New("Track name is empty")
	case strings.ContainsAny(name, `/\`):
		return errors.New("Track name cannot contain /")
	case name == "." || name == ".." || name == archiveDir:
		return fmt.Errorf("Track name cannot be %s", name)
	}
	return nil
}

// eachTrack calls fn with the Track of every Application, archive included, and whether
// its record is malformed. A malformed record's Track is the one it names, as far as that
// can be read.
func (s *Store) eachTrack(fn func(track string, malformed bool)) error {
	records, _, err := s.allApplicationRows()
	if err != nil {
		return err
	}
	for _, r := range records {
		if a := r.application(filepath.Join(s.root, r.folder)); a.Malformed != nil {
			fn(strings.TrimSpace(projectedText(r.track)), true)
		} else {
			fn(a.Track, false)
		}
	}
	return nil
}

// rolesKey is the top-level key holding the roles array in jobs/roles.json.
const rolesKey = "roles"

// roleOnTrack reports whether any role of the catalogue is on the Track. No catalogue is
// fine; one that cannot be read is an error.
func (s *Store) roleOnTrack(track string) (bool, error) {
	raw, path, err := s.RoleCatalogue()
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	var doc struct {
		Roles []struct {
			Track string `json:"track"`
		} `json:"roles"`
	}
	if err := json.Unmarshal(raw, &doc); err != nil {
		return false, fmt.Errorf("%s is not valid JSON: %w", path, err)
	}
	for _, r := range doc.Roles {
		if r.Track == track {
			return true, nil
		}
	}
	return false, nil
}
