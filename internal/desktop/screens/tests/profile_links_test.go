package screens_test

import (
	"net/url"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// The Links to check view lists each Profile link the Owner has not trusted, as the exact
// address a build would fetch, with hidden characters spelled out. A save grants nothing;
// only Trust this link does, and only for a link the Profile holds (ADR-0022).
func TestTrustThisLink(t *testing.T) {
	t.Parallel()
	const owned, planted = "https://owner.example.test/a", "https://clіent.example.test/a"
	const plantedKey = "https://cl%D1%96ent.example.test/a"
	root := restartWorkspace(t)
	put(t, filepath.Join(root, "profile", "master-profile.md"), "## Experience\nBuilt bridges\n\n"+owned+"\n")
	importWorkspace(t, root)
	s := migratedSettings(t, root)
	m := signedInMover(t, startWithStore(t, s), root)
	d := &settings{run: m.run, root: root, cookie: m.cookie, token: m.token}

	doc, err := s.ReadMasterProfile()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AsHarness().ReplaceProfileDocument("master-profile.md", string(doc.Bytes())+"\nSee "+planted+"\n", doc.Revision()); err != nil {
		t.Fatal(err)
	}
	page := d.get("/profile?view=links")
	says(t, page, "Links to check", plantedKey, "https://cl[U&#43;0456]ent.example.test/a", "Trust this link")
	if strings.Contains(page, owned) {
		t.Fatal("an imported link is listed as untrusted")
	}

	doc, err = s.ReadMasterProfile()
	if err != nil {
		t.Fatal(err)
	}
	says(t, d.post("/profile/section?section=0", url.Values{"was": {doc.Revision()}, "text": {"Built bridges, checked.\n\n" + owned + "\n\nSee " + planted}}), "Experience saved")
	says(t, d.get("/profile?view=links"), plantedKey)

	says(t, d.post("/profile/links", url.Values{"link": {"https://elsewhere.example.test/"}}), "no longer in the Profile")
	says(t, d.post("/profile/links", url.Values{"link": {plantedKey}}), "Link trusted", "Every link in the Profile is trusted")
	links, set, err := migratedSettings(t, root).TrustedLinks()
	if err != nil || !set || !slices.Equal(links, []string{plantedKey, owned}) {
		t.Fatalf("TrustedLinks = %q, set %v, %v; want the planted link and the imported one", links, set, err)
	}
}
