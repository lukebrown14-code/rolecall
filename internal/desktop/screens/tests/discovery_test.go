package screens_test

import (
	"database/sql"
	"encoding/json"
	"net/url"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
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
		says(t, lookup(), "skipped")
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
		says(t, lookup(), "assess", "Minimum Fit")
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

func TestSkippedAds(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	invoke := preferenceClient(t, root)
	s := openProduction(t, root)
	ad := map[string]any{"track": "SWE", "company": "Cloud Ferry", "title": "Dock Engineer", "url": "https://example.test/dock", "jd_markdown": "Private ad text", "jd_completeness": "full"}
	args := map[string]any{"ad": ad, "assessment": map[string]any{"fit_level": "Low", "fit_evidence": "Missing tools"}}
	discover := func() string { return invoke("discover_lead", args, false) }
	lookup := func() string { return invoke("lookup_discovery", ad, false) }
	list := func() string { return invoke("list_skipped_ads", map[string]any{"track": "SWE"}, false) }
	args["remember_skip"] = false
	says(t, discover(), "skipped")
	says(t, lookup(), "assess")
	delete(args, "remember_skip")
	args["listing_status"] = "incomplete"
	says(t, discover(), "review")
	says(t, list(), `"ads":[]`)
	delete(args, "listing_status")
	args["one_off"] = map[string]any{"minimum_fit": "High"}
	says(t, discover(), "skipped")
	says(t, lookup(), "assess", "Minimum Fit is High")
	delete(args, "one_off")
	says(t, discover(), "skipped")
	says(t, lookup(), "skipped")
	if err := s.SetSearchRule("exclude_titles", "Dock"); err != nil {
		t.Fatal(err)
	}
	says(t, lookup(), "assess", "Minimum Fit")
	says(t, discover(), "excluded")
	body := list()
	says(t, body, "Cloud Ferry", "Dock Engineer", "https://example.test/dock", "title contains Dock", "preferences_revision")
	if strings.Contains(body, "Private ad text") || strings.Count(body, "Cloud Ferry") != 1 {
		t.Fatal(body)
	}
	m := signedInMover(t, startWithStore(t, s), root)
	d := settings{run: m.run, root: root, cookie: m.cookie, token: m.token}
	page := d.get("/settings?page=tracks&track=SWE")
	says(t, page, "Skipped ads", "Cloud Ferry", "Dock Engineer", "title contains Dock", "Save as Lead")
	key := regexp.MustCompile(`name="ad_key" value="([^"]+)"`).FindStringSubmatch(page)
	if key == nil {
		t.Fatal("missing ad key")
	}
	save := func() string { return d.post("/settings/track/save-skipped?track=SWE", url.Values{"ad_key": {key[1]}}) }
	says(t, save(), "Saved as Lead")
	says(t, lookup(), "duplicate")
	says(t, discover(), "duplicate")
	says(t, list(), `"ads":[]`)
	apps, err := s.Scan()
	if err != nil {
		t.Fatal(err)
	}
	for _, app := range apps {
		if app.Company == "Cloud Ferry" && app.Status == "Lead" && app.FilterOverruled {
			return
		}
	}
	t.Fatal("missing protected Lead")
}

func TestOlderSkipRefreshesOnReassessment(t *testing.T) {
	t.Parallel()
	root := restartWorkspace(t)
	invoke := preferenceClient(t, root)
	ad := map[string]any{"track": "SWE", "company": "Ferry Works", "title": "Dock Designer", "jd_markdown": "Draw a dock", "jd_completeness": "full"}
	args := map[string]any{"ad": ad, "assessment": map[string]any{"fit_level": "Low", "fit_evidence": "Missing design experience"}}
	says(t, invoke("discover_lead", args, false), "skipped")
	db, err := sql.Open("sqlite", filepath.Join(root, "rolecall.sqlite")+"?_pragma=busy_timeout(5000)")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err = db.Exec("UPDATE skipped_ads SET title='',company='',url='',skipped_on='',preferences_revision=''"); err != nil {
		t.Fatal(err)
	}
	s := openProduction(t, root)
	m := signedInMover(t, startWithStore(t, s), root)
	d := settings{run: m.run, root: root, cookie: m.cookie, token: m.token}
	page := func() string { return d.get("/settings?page=tracks&track=SWE") }
	old := page()
	says(t, old, "Job details weren’t kept", "Minimum Fit")
	if strings.Contains(old, "Save as Lead") {
		t.Fatal("offered to save an unidentified ad")
	}
	says(t, invoke("lookup_discovery", ad, false), "assess", "Minimum Fit")
	says(t, invoke("discover_lead", args, false), "skipped", "previous_skip")
	says(t, invoke("lookup_discovery", ad, false), "skipped")
	says(t, page(), "Ferry Works", "Dock Designer", "Save as Lead", time.Now().Format(time.DateOnly))
	invoke("capture_lead", ad, false)
	says(t, invoke("list_skipped_ads", map[string]any{"track": "SWE"}, false), `"ads":[]`)
}
