package store

import (
	"errors"
	"path/filepath"
	"slices"
	"testing"
)

// The seed of the Owner's trusted links is the Profile text recorded as the Owner's or the
// import's before a file's first Harness version (ADR-0022): never a client's text, nor
// anything the Owner saved after it.
func TestProfileLinkSeed(t *testing.T) {
	t.Parallel()
	s, _ := sqliteFern(t)
	master := func() []string {
		t.Helper()
		texts, versioned, err := s.ProfileLinkSeed()
		if err != nil || !versioned {
			t.Fatalf("ProfileLinkSeed: %v, versioned %v", err, versioned)
		}
		var out []string
		for _, text := range texts {
			if text.File == masterProfileName {
				out = append(out, text.Text)
			}
		}
		return out
	}
	first, err := s.ReplaceProfileDocument(masterProfileName, "owner first\n", "")
	if err != nil {
		t.Fatal(err)
	}
	second, err := s.ReplaceProfileDocument(masterProfileName, "owner second\n", first.Revision())
	if err != nil {
		t.Fatal(err)
	}
	client, err := s.AsHarness().ReplaceProfileDocument(masterProfileName, "client\n", second.Revision())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.ReplaceProfileDocument(masterProfileName, "owner after\n", client.Revision()); err != nil {
		t.Fatal(err)
	}
	if got, want := master(), []string{"owner first\n", "owner second\n"}; !slices.Equal(got, want) {
		t.Fatalf("seed = %q, want %q", got, want)
	}

	if _, err := s.db.Exec("DELETE FROM profile_versions WHERE record=(SELECT id FROM profile_records WHERE document=?)", masterProfileName); err != nil {
		t.Fatal(err)
	}
	if got := master(); !slices.Equal(got, []string{"owner after\n"}) {
		t.Fatalf("seed = %q, want the text of a file with no history", got)
	}
}

// Only the Owner's Store changes the trusted links. The first link trusted keeps the seed,
// and the list is in the Workspace database, so a backup carries it.
func TestTrustLinks(t *testing.T) {
	t.Parallel()
	s, _ := sqliteFern(t)
	for name, client := range map[string]*Store{"AsHarness": s.AsHarness(), "KeepingPrevious": s.KeepingPrevious(nil)} {
		if err := client.TrustLinks(nil, "https://client.example.test/"); !errors.Is(err, ErrTrustNotOwner) {
			t.Errorf("%s TrustLinks = %v, want ErrTrustNotOwner", name, err)
		}
	}
	if _, set, err := s.TrustedLinks(); err != nil || set {
		t.Fatalf("TrustedLinks before any = set %v, %v", set, err)
	}
	if err := s.TrustLinks([]string{"https://seed.example.test/"}, "https://one.example.test/"); err != nil {
		t.Fatal(err)
	}
	if err := s.TrustLinks([]string{"https://ignored.example.test/"}, "https://two.example.test/"); err != nil {
		t.Fatal(err)
	}
	want := []string{"https://one.example.test/", "https://seed.example.test/", "https://two.example.test/"}
	if got, set, err := s.TrustedLinks(); err != nil || !set || !slices.Equal(got, want) {
		t.Fatalf("TrustedLinks = %q, set %v, %v; want %q", got, set, err, want)
	}

	backup := filepath.Join(t.TempDir(), "backup")
	if err := s.Backup(backup); err != nil {
		t.Fatal(err)
	}
	dest := filepath.Join(t.TempDir(), "restored")
	if err := RestoreBackup(backup, dest); err != nil {
		t.Fatal(err)
	}
	restored, err := OpenWorkspace(dest)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = restored.Close() })
	if got, _, err := restored.TrustedLinks(); err != nil || !slices.Equal(got, want) {
		t.Fatalf("restored TrustedLinks = %q, %v; want %q", got, err, want)
	}
}
