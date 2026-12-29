package store

import (
	"slices"
	"testing"
)

// The Profile text the link check trusts (ADR-0022): every version the Owner saved or
// imported, never the Harness's, and a file's text with no version at all, which predates
// its history.
func TestOwnerProfileTexts(t *testing.T) {
	s, _ := sqliteFern(t)
	const owners = "## Links\n\nhttp://owner.example.test\n"
	saved, err := s.ReplaceProfileDocument(masterProfileName, owners, "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AsHarness().ReplaceProfileDocument(masterProfileName, "## Links\n\nhttp://client.example.test\n", saved.Revision()); err != nil {
		t.Fatal(err)
	}
	texts, versioned, err := s.OwnerProfileTexts()
	if err != nil || !versioned {
		t.Fatalf("OwnerProfileTexts: %v, versioned %v", err, versioned)
	}
	if !slices.Contains(texts, owners) || slices.ContainsFunc(texts, func(text string) bool { return text == "## Links\n\nhttp://client.example.test\n" }) {
		t.Fatalf("texts = %q, want the Owner's version and not the client's", texts)
	}

	if _, err := s.settingsDB.Exec("DELETE FROM profile_versions WHERE record=(SELECT id FROM profile_records WHERE document=?)", masterProfileName); err != nil {
		t.Fatal(err)
	}
	if texts, _, err = s.OwnerProfileTexts(); err != nil || !slices.Contains(texts, "## Links\n\nhttp://client.example.test\n") {
		t.Fatalf("texts = %q, %v; want a file with no history as it is", texts, err)
	}
}
