package store

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// The Remote rules of search_area.
const (
	RemoteInPlaces = "in-places"
	// RemoteInCountry also keeps a remote role open to the country of any Place.
	RemoteInCountry = "in-country"
	RemoteAnywhere  = "anywhere"
	RemoteNo        = "no"
)

// RemoteRules are the Remote rules, in the order the Owner is offered them.
var RemoteRules = []string{RemoteInPlaces, RemoteInCountry, RemoteAnywhere, RemoteNo}

// SetSearchArea writes the search_area key of workspace.json: where roles must be. Every
// other key keeps its value and place; an invalid file is never written over. remote is
// one of RemoteRules. The preferred place stays while places still names it.
func (s *Store) SetSearchArea(places []string, remote string) error {
	return s.exclusively(func(s *Store) error {
		ws, err := s.Settings()
		if err != nil {
			return err
		}
		return s.RestoreSearchArea(places, remote, ws.PreferredPlace)
	})
}

// RestoreSearchArea is SetSearchArea with the preferred place given, which is dropped
// unless places names it. It puts an earlier Search area back.
func (s *Store) RestoreSearchArea(places []string, remote, preferred string) error {
	if !slices.Contains(RemoteRules, remote) {
		return fmt.Errorf("remote must be in-places, in-country, anywhere or no, not %q", remote)
	}
	value, err := searchAreaValue(places, remote, preferred)
	if err != nil {
		return err
	}
	return s.setWorkspaceKey(settingSearchArea, value)
}

// SetPreferredPlace writes search_area.preferred_place: one of the Search area's places,
// or "" for none. It changes the order of roles, never which are kept.
func (s *Store) SetPreferredPlace(place string) error {
	return s.exclusively(func(s *Store) error {
		ws, err := s.Settings()
		if err != nil {
			return err
		}
		if ws.Err != nil {
			return ws.Err
		}
		if place != "" && placeAmong(place, ws.Places) == "" {
			return fmt.Errorf("the preferred place must be one of your Places, not %q", place)
		}
		remote := ws.Remote
		if remote == "" {
			remote = RemoteInPlaces
		}
		value, err := searchAreaValue(ws.Places, remote, place)
		if err != nil {
			return err
		}
		return s.setWorkspaceKey(settingSearchArea, value)
	})
}

func searchAreaValue(places []string, remote, preferred string) (json.RawMessage, error) {
	if places == nil {
		places = []string{}
	}
	return json.Marshal(struct {
		Places    []string `json:"places"`
		Remote    string   `json:"remote"`
		Preferred string   `json:"preferred_place,omitempty"`
	}{places, remote, placeAmong(preferred, places)})
}

// placeAmong is the entry of places that preferred names, ignoring case, or "".
func placeAmong(preferred string, places []string) string {
	preferred = strings.TrimSpace(preferred)
	if preferred == "" {
		return ""
	}
	for _, place := range places {
		if strings.EqualFold(strings.TrimSpace(place), preferred) {
			return place
		}
	}
	return ""
}

// PlaceMatcher reports whether a role's location names place as a whole word, ignoring
// case. No place matches nothing.
func PlaceMatcher(place string) func(location string) bool {
	place = strings.TrimSpace(place)
	if place == "" {
		return func(string) bool { return false }
	}
	const edge = `[^\p{L}\p{M}\p{N}]`
	return regexp.MustCompile(`(?i)(?:^|` + edge + `)` + regexp.QuoteMeta(place) + `(?:` + edge + `|$)`).MatchString
}
