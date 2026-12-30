package screens_test

import (
	"encoding/json"
	"net/url"
	"path/filepath"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

func TestDiscovery(t *testing.T) {
	t.Parallel()
	productionWorkspaces(t, func(t *testing.T, root string, upgrade bool) {
		put(t, filepath.Join(root, "workspace.json"), `{"tracks":["Software","Platform","SWE"]}`)
		if upgrade {
			downgradeWorkspace(t, root)
		}
		invoke := preferenceClient(t, root)
		ad := map[string]any{"track": "Software", "company": "Fictional Works", "title": "Tool Builder", "url": "https://example.test/1", "jd_markdown": "Build Go tools", "jd_completeness": "full"}
		assessment := map[string]any{"fit_level": "High", "fit_evidence": "Maintained Go tools", "predicted_interest": "Low"}
		args := map[string]any{"ad": ad, "assessment": assessment}
		discover := func() string { return invoke("discover_lead", args, false) }
		lookup := func() string { return invoke("lookup_discovery", ad, false) }
		says(t, lookup(), "assess")
		body := discover()
		says(t, body, "saved")
		var result struct{ ID string }
		if err := json.Unmarshal([]byte(body), &result); err != nil {
			t.Fatal(err)
		}
		says(t, invoke("get_application", map[string]any{"id": result.ID}, false), "Maintained Go tools", "Low")
		says(t, discover(), "duplicate", result.ID)
		says(t, lookup(), "duplicate", result.ID)
		s := openProduction(t, root)
		next := func(name string) {
			ad["company"] = name
			ad["url"] = "https://example.test/" + name
			ad["jd_markdown"] = "Build software at " + name
		}
		next("Medium")
		assessment["fit_level"] = "Medium"
		says(t, discover(), "saved")
		next("Stretch")
		assessment["fit_level"] = "Low"
		says(t, discover(), "skipped")
		says(t, lookup(), "assess")
		args["one_off"] = map[string]any{"minimum_fit": "Low"}
		says(t, discover(), "saved")
		delete(args, "one_off")
		next("Again")
		before, err := s.Scan()
		if err != nil {
			t.Fatal(err)
		}
		args["remember_skip"] = true
		says(t, discover(), "skipped")
		delete(args, "remember_skip")
		ad["url"] = "https://example.test/Again?utm_source=test"
		invoke = preferenceClient(t, root)
		says(t, lookup(), "skipped", "Minimum Fit")
		says(t, discover(), "previous_skip", "Minimum Fit")
		after, err := s.Scan()
		if err != nil || len(after) != len(before) {
			t.Fatalf("skip created an Application: %v", err)
		}
		says(t, discover(), "skipped")
		m := signedInMover(t, startWithStore(t, s), root)
		desktop := settings{run: m.run, root: root, cookie: m.cookie, token: m.token}
		says(t, desktop.post("/settings/preference", url.Values{"key": {"fit"}, "value": {"High"}}), "Saved · Lowest Fit to keep")
		says(t, desktop.post("/settings/preference", url.Values{"key": {"interest"}, "value": {"Medium"}}), "Saved · Lowest Interest to keep")
		assessment["fit_level"] = "High"
		says(t, discover(), "skipped", "Interest")
		prefs, err := s.SearchPreferences("Software")
		if err != nil {
			t.Fatal(err)
		}
		invoke("save_search_preferences", map[string]any{"confirmed": true, "revision": prefs.Revision, "track": "Software", "values": map[string]any{"thresholds": map[string]any{"minimum_fit": "Medium"}}}, false)
		assessment["fit_level"] = "Medium"
		says(t, discover(), "saved")
		says(t, lookup(), "duplicate")
		next("Manual")
		args["remember_skip"] = true
		assessment["fit_level"] = "Low"
		says(t, discover(), "skipped")
		says(t, lookup(), "skipped")
		invoke("capture_lead", ad, false)
		says(t, lookup(), "duplicate")
		delete(args, "remember_skip")
		assessment["fit_level"] = "Medium"
		next("Platform")
		ad["track"] = "Platform"
		says(t, discover(), "skipped", "Fit")
		ad["closes"] = "2001-01-01"
		says(t, discover(), "excluded", "closed")
		delete(ad, "closes")
		prefs, err = s.SearchPreferences("Platform")
		if err != nil {
			t.Fatal(err)
		}
		invoke("save_search_preferences", map[string]any{"confirmed": true, "revision": prefs.Revision, "track": "Platform", "values": map[string]any{"search": map[string]any{"required": "Paid training", "deal_breaker": "Weekend shifts"}}}, false)
		says(t, discover(), "review", "Paid training")
		prefs, err = s.SearchPreferences("Platform")
		if err != nil {
			t.Fatal(err)
		}
		args["preferences_revision"] = prefs.Revision
		args["deal_breaker"] = "present"
		says(t, discover(), "excluded", "Weekend shifts")
		args["deal_breaker"] = "absent"
		args["required"] = "met"
		says(t, discover(), "skipped", "Fit")
		says(t, invoke("capture_lead", ad, false), "Platform/")
		says(t, discover(), "duplicate")
	})
}

func TestConcurrentDiscovery(t *testing.T) {
	testenv.SkipOnWindows(t, "two clients take turns by the Workspace lock, which Windows lacks (#503)")
	t.Parallel()
	root := restartWorkspace(t)
	args := map[string]any{
		"ad":         map[string]any{"track": "SWE", "company": "Example Foundry", "title": "Tool Builder", "url": "https://example.test/foundry", "jd_markdown": "Maintain the foundry tools", "jd_completeness": "full"},
		"assessment": map[string]any{"fit_level": "Medium", "fit_evidence": "Maintained Go tools"},
	}
	type outcome struct{ Decision, ID string }
	var results [2]outcome
	t.Run("simultaneous requests", func(t *testing.T) {
		for i := range results {
			t.Run("discover", func(t *testing.T) {
				client := preferenceClient(t, root)
				t.Parallel()
				if err := json.Unmarshal([]byte(client("discover_lead", args, false)), &results[i]); err != nil {
					t.Fatal(err)
				}
			})
		}
	})
	a, b := results[0], results[1]
	if a.Decision == "duplicate" {
		a, b = b, a
	}
	if a.Decision != "saved" || b.Decision != "duplicate" || a.ID == "" || a.ID != b.ID {
		t.Fatalf("expected one Lead, got %+v and %+v", a, b)
	}
	says(t, preferenceClient(t, root)("discover_lead", args, false), "duplicate", a.ID)
}
