package store

import (
	"fmt"
	"slices"
	"strings"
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
	err := s.update(folder, recordEdit{lines: func(lines []string) ([]string, error) {
		a := readApplication(folder, []byte(strings.Join(lines, "\n")+"\n"))
		if same = a.Status == StatusLead && a.URL == url; !same {
			return lines, nil
		}
		lines = setScalar(lines, keyListing, state)
		return setScalar(lines, keyListingChecked, day.Format(time.DateOnly)), nil
	}, typed: func(r *applicationColumnsRow, was Application) error {
		if same = was.Status == StatusLead && was.URL == url; !same {
			return nil
		}
		return setKeys(map[string]string{keyListing: state, keyListingChecked: day.Format(time.DateOnly)})(r, was)
	}})
	return same && err == nil, err
}
