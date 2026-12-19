package store

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strings"
)

const discoverySchema = `
CREATE TABLE IF NOT EXISTS skipped_ads (
 track_id INTEGER NOT NULL REFERENCES tracks(id) ON DELETE CASCADE,
 ad_key TEXT NOT NULL,
 reason TEXT NOT NULL CHECK(length(reason)>0),
 PRIMARY KEY(track_id,ad_key)
) STRICT;
CREATE TABLE IF NOT EXISTS discovery_thresholds (
 track_id INTEGER REFERENCES tracks(id) ON DELETE CASCADE,
 minimum_fit TEXT CHECK(minimum_fit IN ('High','Medium','Low')),
 minimum_interest TEXT NOT NULL CHECK(minimum_interest IN ('','High','Medium','Low')),
 revision INTEGER NOT NULL CHECK(revision>0)
) STRICT;
CREATE UNIQUE INDEX IF NOT EXISTS discovery_scope ON discovery_thresholds(coalesce(track_id,0));
`

type DiscoveryThresholds struct {
	MinimumFit      Rating `json:"minimum_fit" jsonschema:"Low, Medium or High"`
	MinimumInterest Rating `json:"minimum_interest,omitempty" jsonschema:"Low, Medium or High. Omit for no minimum."`
}

func (d DiscoveryThresholds) valid() bool {
	return d.MinimumFit != "" && d.MinimumFit.valid() && d.MinimumInterest.valid()
}

// BelowMinimum returns the first unmet threshold, after hard rules have passed.
func (d DiscoveryThresholds) BelowMinimum(a RoleAssessment) (string, error) {
	if !d.valid() || !a.valid() {
		return "", ErrInvalidAssessment
	}
	levels := []Rating{"", RatingLow, RatingMedium, RatingHigh}
	if slices.Index(levels, a.Fit) < slices.Index(levels, d.MinimumFit) {
		return "Minimum Fit is " + d.MinimumFit.String(), nil
	}
	if slices.Index(levels, a.PredictedInterest) < slices.Index(levels, d.MinimumInterest) {
		return "Minimum Interest is " + d.MinimumInterest.String(), nil
	}
	return "", nil
}

// DiscoverySkip returns the prior reason and optionally remembers a new one.
// Keep only an identity digest and the decision, never a synthetic Application.
func (s *Store) DiscoverySkip(track, address, company, title, jd, reason string) (string, error) {
	identity := URLKey(address)
	if identity == "" || IsSearchURL(address) {
		identity = company + "\x00" + title + "\x00" + strings.Join(strings.Fields(jd), " ")
	}
	key := fmt.Sprintf("%x", sha256.Sum256([]byte(identity)))
	var previous string
	err := s.settingsDB.QueryRow(`SELECT reason FROM skipped_ads JOIN tracks ON tracks.id=track_id WHERE name=? AND ad_key=?`, track, key).Scan(&previous)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return "", err
	}
	if reason == "" || reason == previous {
		return previous, nil
	}
	err = s.exclusively(func(s *Store) error {
		_, err := s.settingsDB.Exec(`INSERT INTO skipped_ads(track_id,ad_key,reason)
 VALUES((SELECT id FROM tracks WHERE name=?),?,?) ON CONFLICT(track_id,ad_key) DO UPDATE SET reason=excluded.reason`, track, key, reason)
		return err
	})
	return previous, err
}
