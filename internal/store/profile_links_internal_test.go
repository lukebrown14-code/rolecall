package store

import (
	"slices"
	"testing"
)

// Which versions of the Profile may add a trusted link (ADR-0022): the Owner's saves and the
// import, never a client's, an undo or a restore; and a file's text with no version at all,
// which predates its history.
func TestProfileLinkVersions(t *testing.T) {
	s, _ := sqliteFern(t)
	adds := func() []bool {
		t.Helper()
		versions, versioned, err := s.ProfileLinkVersions()
		if err != nil || !versioned {
			t.Fatalf("ProfileLinkVersions: %v, versioned %v", err, versioned)
		}
		var out []bool
		for _, v := range versions {
			if v.File == masterProfileName {
				out = append(out, v.Adds)
			}
		}
		return out
	}
	saved, err := s.ReplaceProfileDocument(masterProfileName, "## Links\n\nhttp://owner.example.test\n", "")
	if err != nil {
		t.Fatal(err)
	}
	client, err := s.AsHarness().ReplaceProfileDocument(masterProfileName, "## Links\n\nhttp://client.example.test\n", saved.Revision())
	if err != nil {
		t.Fatal(err)
	}
	before, wrote, err := s.SetProfileSection(0, "removed\n", client.Revision())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.PutMasterProfileBack(before, wrote); err != nil {
		t.Fatal(err)
	}
	history, err := s.ProfileHistory(profileDocument)
	if err != nil {
		t.Fatal(err)
	}
	i := slices.IndexFunc(history, func(v ProfileVersion) bool { return v.Document == masterProfileName })
	if err := s.ChangeProfileRecord(ProfileChange{Action: "restore", Kind: profileDocument, Was: history[i].ID, Restore: history[i+1].ID}); err != nil {
		t.Fatal(err)
	}
	// Owner save, client, Owner save, undo, restore.
	if got, want := adds(), []bool{true, false, true, false, false}; !slices.Equal(got, want) {
		t.Fatalf("Adds = %v, want %v", got, want)
	}

	if _, err := s.settingsDB.Exec("DELETE FROM profile_versions WHERE record=(SELECT id FROM profile_records WHERE document=?)", masterProfileName); err != nil {
		t.Fatal(err)
	}
	if got := adds(); !slices.Equal(got, []bool{true}) {
		t.Fatalf("Adds = %v, want a file with no history as one version that adds", got)
	}
}
