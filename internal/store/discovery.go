package store

import (
	"database/sql"
	"errors"
	"slices"
	"strings"
	"time"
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

const skippedAdsSchema = `
CREATE TABLE skipped_ads (
 track_id INTEGER NOT NULL REFERENCES tracks(id) ON DELETE CASCADE,
 ad_key TEXT NOT NULL,
 reason TEXT NOT NULL CHECK(length(reason)>0),
 title TEXT NOT NULL DEFAULT '',
 company TEXT NOT NULL DEFAULT '',
 url TEXT NOT NULL DEFAULT '',
 skipped_on TEXT NOT NULL DEFAULT '',
 preferences_revision TEXT NOT NULL DEFAULT '',
 PRIMARY KEY(track_id,ad_key)
) STRICT;
`

func (*Store) upgradeSkippedAds(tx *sql.Tx) error {
	_, err := tx.Exec(`ALTER TABLE skipped_ads RENAME TO old_skips;` + skippedAdsSchema + `
 INSERT INTO skipped_ads(track_id,ad_key,reason) SELECT track_id,ad_key,reason FROM old_skips;
 DROP TABLE old_skips;`)
	return err
}

type SkippedAd struct {
	Track               string   `json:"track,omitempty"`
	AdKey               string   `json:"ad_key"`
	Reason              string   `json:"reason"`
	Title               string   `json:"title,omitempty"`
	Company             string   `json:"company,omitempty"`
	URL                 string   `json:"url,omitempty"`
	Date                string   `json:"date,omitempty"`
	PreferencesRevision Revision `json:"preferences_revision,omitempty"`
}

func skipKey(address, company, title, jd string) string {
	identity := URLKey(address)
	if identity == "" || IsSearchURL(address) {
		identity = company + "\x00" + title + "\x00" + strings.Join(strings.Fields(jd), " ")
	}
	return string(revisionOf([]byte(identity)))
}

const skipColumns = "ad_key,reason,title,company,url,skipped_on,preferences_revision"

func (v *SkippedAd) scan(row interface{ Scan(...any) error }) error {
	return row.Scan(&v.AdKey, &v.Reason, &v.Title, &v.Company, &v.URL, &v.Date, &v.PreferencesRevision)
}

func (s *Store) SkippedAds(track string) ([]SkippedAd, error) {
	if !s.Imported() {
		return nil, ErrNotImported
	}
	rows, err := s.db.Query("SELECT "+skipColumns+" FROM skipped_ads JOIN tracks ON tracks.id=track_id WHERE name=? ORDER BY skipped_on DESC,company,title,ad_key", track)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	ads := []SkippedAd{}
	for rows.Next() {
		v := SkippedAd{Track: track}
		if err := v.scan(rows); err != nil {
			return nil, err
		}
		ads = append(ads, v)
	}
	return ads, rows.Err()
}

func (s *Store) skippedAd(track, key string) (SkippedAd, error) {
	v := SkippedAd{Track: track}
	err := v.scan(s.db.QueryRow("SELECT "+skipColumns+" FROM skipped_ads JOIN tracks ON tracks.id=track_id WHERE name=? AND ad_key=?", track, key))
	return v, err
}

// DiscoverySkip reads the prior decision. A nonempty reason replaces it even
// when only the date or preferences have changed. Never persist the ad text.
func (s *Store) DiscoverySkip(ad SkippedAd, jd string) (SkippedAd, error) {
	if !s.Imported() {
		return SkippedAd{}, ErrNotImported
	}
	ad.AdKey = skipKey(ad.URL, ad.Company, ad.Title, jd)
	previous, err := s.skippedAd(ad.Track, ad.AdKey)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return previous, err
	}
	if ad.Reason == "" {
		return previous, nil
	}
	ad.Date = Today(time.Now()).Format(time.DateOnly)
	err = s.exclusively(func(s *Store) error {
		_, err := s.db.Exec(`INSERT INTO skipped_ads(track_id,`+skipColumns+`)
 VALUES((SELECT id FROM tracks WHERE name=?),?,?,?,?,?,?,?)
 ON CONFLICT(track_id,ad_key) DO UPDATE SET reason=excluded.reason,title=excluded.title,
 company=excluded.company,url=excluded.url,skipped_on=excluded.skipped_on,preferences_revision=excluded.preferences_revision`,
			ad.Track, ad.AdKey, ad.Reason, ad.Title, ad.Company, ad.URL, ad.Date, ad.PreferencesRevision)
		return err
	})
	return previous, err
}

func (s *Store) SaveSkippedAd(track, key string, now time.Time) error {
	return s.exclusively(func(s *Store) error {
		ad, err := s.skippedAd(track, key)
		if errors.Is(err, sql.ErrNoRows) {
			return errors.New("this ad is no longer on the list")
		}
		if err != nil {
			return err
		}
		if ad.Title == "" || ad.Company == "" {
			return errors.New("Job details weren’t kept")
		}
		keys := map[string]string{keyTrack: track, keyCompany: ad.Company, keyTitle: ad.Title, keyURL: ad.URL, keyAddedBy: AddedByOwner, keyFilterOverruled: "true"}
		duplicate, err := s.DuplicateCheck().Find(keys, "")
		if err != nil {
			return err
		}
		if duplicate != nil {
			return errors.New("a similar Application is already saved")
		}
		_, err = s.create(keys, nil, now, nil, key)
		return err
	})
}
