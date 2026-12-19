package store

import "slices"

const discoverySchema = `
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
