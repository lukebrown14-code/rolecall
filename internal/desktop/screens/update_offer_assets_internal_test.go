package screens

import (
	"path/filepath"
	"testing"

	configfile "github.com/lukebrown14-code/rolecall/internal/config"
)

func TestUpdateOfferRestoresAssetsFromTheNewestFinishedRelease(t *testing.T) {
	settings := filepath.Join(t.TempDir(), "config.toml")
	data := []byte(`[
		{"tag_name":"v1.1.0","assets":[{"name":"older.deb"}]},
		{"tag_name":"v1.5.0","draft":true,"assets":[{"name":"draft.deb"}]},
		{"tag_name":"v1.3.0","assets":[{"name":"newest.deb","size":24,"state":"uploaded","browser_download_url":"https://example.invalid/newest.deb"}]},
		{"tag_name":"v1.2.0","assets":[{"name":"middle.deb"}]}
	]`)
	if err := configfile.SaveUpdateOffer(settings, data); err != nil {
		t.Fatal(err)
	}
	updates := &updateChecks{version: "v1.0.0"}
	s := &Server{cfg: config{machine: &Machine{Path: settings}}, updates: updates}
	s.restoreUpdateOffer()
	offer := s.updates.available
	asset, ok := offer.asset("newest.deb", 100)
	if offer.Tag != "v1.3.0" || !ok || len(offer.Assets) != 1 || asset.URL != "https://example.invalid/newest.deb" {
		t.Fatalf("restored offer mixes releases: tag %q, assets %+v", offer.Tag, offer.Assets)
	}
}
