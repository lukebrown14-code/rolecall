package store_test

import (
	"archive/zip"
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestSkippedAdsSurviveTrackRemovalBackupAndExport(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, `{"tracks":["Data","SWE"]}`)
	prefs, err := s.SearchPreferences("Data")
	if err != nil {
		t.Fatal(err)
	}
	ad := store.SkippedAd{Track: "Data", Title: "Analyst", Company: "Cloud Ferry", URL: "https://example.test/data", Reason: "Minimum Fit is Medium", PreferencesRevision: prefs.Revision}
	if _, err = s.DiscoverySkip(ad, "A private ad"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(s.Root(), "jobs", "Data")); !os.IsNotExist(err) {
		t.Fatalf("skip created a Track folder or stat failed: %v", err)
	}
	want, err := s.SkippedAds("Data")
	if err != nil || len(want) != 1 {
		t.Fatalf("skips = %+v, %v", want, err)
	}
	ad.AdKey = want[0].AdKey
	ad.Date = store.Today(time.Now()).Format(time.DateOnly)
	if ad.AdKey == "" || want[0] != ad {
		t.Fatalf("skip = %+v", want)
	}
	if other, err := s.SkippedAds("SWE"); err != nil || len(other) != 0 {
		t.Fatalf("other Track = %+v, %v", other, err)
	}
	rev, err := s.TrackRevision("Data")
	if err != nil {
		t.Fatal(err)
	}
	id, err := s.DeleteTrack("Data", rev)
	if err != nil {
		t.Fatal(err)
	}
	if got, err := s.SkippedAds("Data"); err != nil || len(got) != 0 {
		t.Fatalf("removed Track = %+v, %v", got, err)
	}
	if _, err = s.RestoreDeleted(id, ""); err != nil {
		t.Fatal(err)
	}
	backup, restored := filepath.Join(t.TempDir(), "backup"), filepath.Join(t.TempDir(), "restored")
	if err = s.Backup(backup); err != nil {
		t.Fatal(err)
	}
	if err = store.RestoreBackup(backup, restored); err != nil {
		t.Fatal(err)
	}
	r, err := store.OpenWorkspace(restored)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if got, err := r.SkippedAds("Data"); err != nil || !slices.Equal(got, want) {
		t.Fatalf("restored = %+v, %v", got, err)
	}
	var buf bytes.Buffer
	if err = r.WritePortableExport(t.Context(), &buf); err != nil {
		t.Fatal(err)
	}
	z, err := zip.NewReader(bytes.NewReader(buf.Bytes()), int64(buf.Len()))
	if err != nil {
		t.Fatal(err)
	}
	f, err := z.Open("skipped-ads.json")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	var got []store.SkippedAd
	if err = json.NewDecoder(f).Decode(&got); err != nil || !slices.Equal(got, want) {
		t.Fatalf("export = %+v, %v", got, err)
	}
}

func TestSavingSkippedAdClearsEveryTrack(t *testing.T) {
	t.Parallel()
	for _, address := range []string{"https://example.test/data", ""} {
		t.Run("url="+address, func(t *testing.T) {
			s := settingsStore(t, `{"tracks":["Data","SWE","Design","Research"]}`)
			for _, track := range []string{"Data", "SWE", "Design", "Research"} {
				ad := store.SkippedAd{Track: track, Title: "Analyst", Company: "Cloud Ferry", URL: address, Reason: "Minimum Fit is Medium"}
				if _, err := s.DiscoverySkip(ad, "A private ad"); err != nil {
					t.Fatal(err)
				}
			}
			list := func(track string) []store.SkippedAd {
				t.Helper()
				ads, err := s.SkippedAds(track)
				if err != nil {
					t.Fatal(err)
				}
				return ads
			}
			key := list("Data")[0].AdKey
			const other = "https://example.test/different-opening"
			for _, track := range []string{"Data", "SWE", "Design", "Research"} {
				if _, err := s.DiscoverySkip(store.SkippedAd{Track: track, Company: "Cloud Ferry", Title: "Analyst", URL: other, Reason: "Different opening"}, ""); err != nil {
					t.Fatal(err)
				}
			}
			rev, err := s.TrackRevision("Design")
			if err != nil {
				t.Fatal(err)
			}
			id, err := s.DeleteTrack("Design", rev)
			if err != nil {
				t.Fatal(err)
			}
			undo, err := s.Undoable(func(s *store.Store) error { return s.SetTracks([]string{"Data", "SWE"}) }, "changed", "Research")
			if err != nil {
				t.Fatal(err)
			}
			if err = s.SaveSkippedAd("Data", key, time.Now()); err != nil {
				t.Fatal(err)
			}
			if err = undo(); err != nil {
				t.Fatal(err)
			}
			if _, err = s.RestoreDeleted(id, ""); err != nil {
				t.Fatal(err)
			}
			for _, track := range []string{"Data", "SWE", "Design", "Research"} {
				if ads := list(track); len(ads) != 1 || ads[0].URL != other {
					t.Errorf("%s unexpected skips: %+v", track, ads)
				}
			}
		})
	}
}

func TestSkippedAdsUsePostingIDs(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, `{"tracks":["Data"]}`)
	ad := store.SkippedAd{Track: "Data", Title: "Analyst", Company: "Cloud Ferry", URL: "https://www.linkedin.com/jobs/view/analyst-481148112/", Reason: "Minimum Fit is Medium"}
	if _, err := s.DiscoverySkip(ad, "First ad"); err != nil {
		t.Fatal(err)
	}
	ad.URL = "https://www.linkedin.com/jobs/view/481148112/?trk=public_jobs"
	ad.Reason = "Minimum Fit is High"
	previous, err := s.DiscoverySkip(ad, "Edited ad")
	if err != nil || previous.Reason != "Minimum Fit is Medium" {
		t.Fatalf("alias = %+v, %v", previous, err)
	}
	ad.URL = "https://www.linkedin.com/jobs/view/481148113/"
	if other, err := s.DiscoverySkip(ad, "Second ad"); err != nil || other.Reason != "" {
		t.Fatalf("distinct opening = %+v, %v", other, err)
	}
	ads, err := s.SkippedAds(ad.Track)
	if err != nil || len(ads) != 2 {
		t.Fatalf("skips = %+v, %v", ads, err)
	}
	for _, skip := range ads {
		if err := s.SaveSkippedAd(skip.Track, skip.AdKey, time.Now()); err != nil {
			t.Fatalf("save %s: %v", skip.URL, err)
		}
	}
	apps, err := s.Scan()
	if err != nil || len(apps) != 2 {
		t.Fatalf("saved %d Applications, %v", len(apps), err)
	}
}
