package store

import (
	"encoding/json"
	"fmt"
	"slices"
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
// one of RemoteRules.
func (s *Store) SetSearchArea(places []string, remote string) error {
	if !slices.Contains(RemoteRules, remote) {
		return fmt.Errorf("remote must be in-places, in-country, anywhere or no, not %q", remote)
	}
	if places == nil {
		places = []string{}
	}
	value, err := json.Marshal(struct {
		Places []string `json:"places"`
		Remote string   `json:"remote"`
	}{places, remote})
	if err != nil {
		return err
	}
	return s.setWorkspaceKey("search_area", value)
}
