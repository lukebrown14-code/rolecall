package screens_test

import (
	"path/filepath"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestOnboardingReportsAnExistingProfile(t *testing.T) {
	t.Parallel()
	const contact = "## Contact\n\n| Field | Value |\n| :-- | :-- |\n| Name | Alex Quinn |\n"
	filled := map[string]string{"Name": "Alex Quinn", "Email": "alex.quinn@example.test"}
	for _, tc := range []struct {
		name, profile string
		want          string
	}{
		{"new Workspace template", store.ProfileSkeleton(nil), `"has_profile":false`},
		{"only Contact", store.ProfileSkeleton(filled), `"has_profile":false`},
		{"only Contact, no other sections", contact, `"has_profile":false`},
		{"empty file", "", `"has_profile":false`},
		{"multi-line comment", contact + "\n## Experience\n\n<!--\n### Fern\n-->\n", `"has_profile":false`},
		{"filled section", contact + "\n## Experience\n\n<!-- How -->\n### Engineer, Fern\n", `"has_profile":true`},
		{"free-form without headings", "Engineer at Fern since 2021.\n", `"has_profile":true`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			root := restartWorkspace(t)
			put(t, filepath.Join(root, "profile", "master-profile.md"), tc.profile)
			importWorkspace(t, root)
			status := onboardingCall(t, migratedSettings(t, root), map[string]any{"action": "status"}, false)
			// The interview stays available either way, so the Desktop can fill gaps.
			says(t, status, tc.want, `"step":0`, "employer")
		})
	}
}

func TestOnboardingPageWithAnExistingProfile(t *testing.T) {
	t.Parallel()
	d, s := evidenceWorkspace(t, "")
	says(t, onboardingCall(t, s, map[string]any{"action": "status"}, false), `"has_profile":true`)
	says(t, d.get("/profile?view=onboarding"), "Import a resume", "Start manually or fill gaps", "employer")
	page := signed{d.run, d.cookie}.upload(d.base+"/profile/onboarding/import?revision=0", "original.txt", []byte("Led 17 builds"))
	says(t, page, "Review extracted facts", "Led 17 builds")
}
