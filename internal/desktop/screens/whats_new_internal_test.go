package screens

import "testing"

func TestVersionAfterOpen(t *testing.T) {
	for _, test := range []struct {
		name, previous, current string
		show                    bool
	}{
		{"first open", "", "v1.0.0", false},
		{"same version", "v1.0.0", "v1.0.0", false},
		{"upgrade", "v1.0.0", "v1.1.0", true},
		{"skipped versions", "v1.0.0", "v1.3.0", true},
		{"downgrade", "v1.3.0", "v1.1.0", false},
		{"development build", "v1.0.0", "dev", false},
		{"invalid previous", "garbage", "v1.1.0", false},
	} {
		t.Run(test.name, func(t *testing.T) {
			if got := shouldShowWhatsNew(test.previous, test.current); got != test.show {
				t.Fatalf("shouldShowWhatsNew(%q, %q) = %t, want %t", test.previous, test.current, got, test.show)
			}
		})
	}
}

func TestDraftReleaseNotesAreNotEligibleForWhatsNew(t *testing.T) {
	for _, heading := range []string{"**Draft**", "**DRAFT**", "  **draft**  "} {
		if !hasDraftNote(heading + "\nNotes not approved yet") {
			t.Errorf("draft marker %q was eligible for display", heading)
		}
	}
	if hasDraftNote("Approved notes\n\n**Security update**") {
		t.Fatal("approved release notes were mistaken for a draft")
	}
}

func TestWhatsNewOnlyIncludesPublishedV1VersionsThroughCurrent(t *testing.T) {
	for _, test := range []struct {
		version, current string
		want             bool
	}{
		{"0.10.0", "v1.0.0", false},
		{"1.0.0", "v1.0.0", true},
		{"1.2.0", "v1.2.0", true},
		{"1.3.0", "v1.2.0", false},
		{"1.2.0-beta.1", "v1.2.0", false},
		{"not-a-version", "v1.2.0", false},
	} {
		if got := releaseNoteAvailable(test.version, test.current); got != test.want {
			t.Errorf("releaseNoteAvailable(%q, %q) = %t, want %t", test.version, test.current, got, test.want)
		}
	}
}
