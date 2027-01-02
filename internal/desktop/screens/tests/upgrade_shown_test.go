package screens_test

import (
	"html"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// What an Owner typed with v0.11.2 or v0.12 is on the screens after the upgrade (#524). The
// texts were written into fixtures/old-releases by those releases and are copied here by
// hand, so that nothing of this build's own reading says what to expect.
func TestScreensShowAnUpgradedWorkspace(t *testing.T) {
	t.Parallel()
	for _, release := range []string{"v0.11.2-full", "v0.12-full"} {
		t.Run(release, func(t *testing.T) {
			t.Parallel()
			root := filepath.Join(t.TempDir(), "workspace")
			if err := os.CopyFS(root, os.DirFS("../../../../fixtures/old-releases/"+release)); err != nil {
				t.Fatal(err)
			}
			s := startLists(t, root)
			fernleaf := "/applications?app=" + url.QueryEscape("Reliability/fernleaf-mills-reliability-engineer-2026-11-01")
			for page, want := range map[string][]string{
				fernleaf: {
					"Reliability Engineer", "Fernleaf Mills", "Banksia Talent", "Phone screen, with the hiring manager", "Sam Lee", "Priya Nair", "sam.lee@example.test",
					"My own resume.pdf", "My own letter v2.pdf",
				},
				fernleaf + "&tab=jd":                  {"Keep the fictional mill running."},
				fernleaf + "&tab=notes":               {"Spoke with Sam; they want a pump story. “Quote” — café.", "The last line of the long note.", "Rewritten after the second call."},
				"/profile":                            {"alex.quinn@example.test", "Brisbane QLD", "https://alex.example.test"},
				"/profile?section=Experience+%282%29": {"Cut bearing failures on the fictional mill line."},
				"/profile?section=Education":          {"Bachelor of Mechanical Engineering"},
				"/profile?section=Notes+to+self":      {"Prefer site-based roles."},
				"/settings":                           {"At least AUD 120k base a year", "Brisbane", "Queensland", "Reliability, Lubrication"},
				"/settings?page=job-boards":           {"Example Jobs", "greenhouse"},
			} {
				shown := html.UnescapeString(s.get(page, ""))
				for _, text := range want {
					if !strings.Contains(shown, text) {
						t.Errorf("GET %s does not show %q", page, text)
					}
				}
			}
		})
	}
}
