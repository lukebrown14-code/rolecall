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
