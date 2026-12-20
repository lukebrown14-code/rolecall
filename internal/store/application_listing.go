package store

import (
	"fmt"
	"slices"
	"time"
)

// RecordListing writes what a check of the ad at url found: listing and listing_checked,
// and no other key. It reports false, and writes nothing, unless the Application is still a
// Lead with that url, judged on the file as it is written over.
func (s *Store) RecordListing(folder, url, state string, day time.Time) (bool, error) {
	if !slices.Contains(ListingValues, state) {
		return false, fmt.Errorf("invalid listing %q", state)
	}
	same := false
	err := s.update(folder, changeFields(func(was Application) fieldChange {
		same = was.Status == StatusLead && was.URL == url
		if !same {
			return fieldChange{}
		}
		return fieldChange{set: map[string]string{keyListing: state, keyListingChecked: day.Format(time.DateOnly)}}
	}))
	return same && err == nil, err
}
