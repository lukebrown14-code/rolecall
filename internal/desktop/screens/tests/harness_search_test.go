package screens_test

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestHarnessSearchScreensSyntheticResults(t *testing.T) {
	t.Parallel()
	productionWorkspaces(t, func(t *testing.T, root string, upgrade bool) {
		put(t, filepath.Join(root, "workspace.json"), `{"tracks":["SWE"]}`)
		if upgrade {
			downgradeWorkspace(t, root)
		}
		invoke := preferenceClient(t, root)
		initial, err := openProduction(t, root).Scan()
		if err != nil {
			t.Fatal(err)
		}
		ad := map[string]any{
			"track": "SWE", "company": "Example Tools", "title": "Developer Experience Engineer",
			"url": "https://employer.example.test/jobs/42", "aggregator_url": "https://board.example.test/job/42",
			"source": "Synthetic Board", "search_query": "developer tooling Melbourne",
			"jd_markdown": "Build internal developer tools and improve CI.", "jd_completeness": "full",
			"pay_min": 120000, "pay_unit": "year", "currency": "AUD", "work_arrangement": "hybrid",
			"closes": "2099-01-01",
		}
		args := map[string]any{"ad": ad, "assessment": map[string]any{"fit_level": "Medium", "fit_evidence": "Maintained internal CI tooling", "predicted_interest": "Low"}}
		for _, tc := range []struct{ status, decision string }{
			{"expired", "excluded"}, {"inaccessible", "review"}, {"unverified", "review"}, {"incomplete", "review"},
		} {
			args["listing_status"] = tc.status
			var result struct{ Decision, ID string }
			body := invoke("discover_lead", args, false)
			if err := json.Unmarshal([]byte(body), &result); err != nil {
				t.Fatal(err)
			}
			if result.Decision != tc.decision || result.ID != "" {
				t.Fatalf("%s: %s", tc.status, body)
			}
			says(t, body, `"listing_status":"`+tc.status+`"`)
		}

		args["listing_status"] = "live"
		posting := ad["url"]
		ad["url"] = "https://employer.example.test/search?q=tooling"
		says(t, invoke("discover_lead", args, false), "review", "unverified")
		ad["url"] = posting
		ad["jd_completeness"] = "blurb"
		says(t, invoke("discover_lead", args, false), "review", "incomplete")
		ad["jd_completeness"] = "full"

		var saved struct{ Decision, ID string }
		body := invoke("discover_lead", args, false)
		if err := json.Unmarshal([]byte(body), &saved); err != nil || saved.Decision != "saved" || saved.ID == "" {
			t.Fatalf("live adjacent opportunity: %s (%v)", body, err)
		}
		says(t, invoke("get_application", map[string]any{"id": saved.ID}, false),
			"Example Tools", "Developer Experience Engineer", "https://employer.example.test/jobs/42",
			"https://board.example.test/job/42", "Synthetic Board", "developer tooling Melbourne",
			"120000", "year", "AUD", "hybrid", "2099-01-01")

		ad["url"] = "https://board.example.test/job/42?utm_source=search"
		delete(ad, "aggregator_url")
		ad["title"] = "Internal Tools Engineer"
		says(t, invoke("discover_lead", args, false), "duplicate", saved.ID)

		apps, err := openProduction(t, root).Scan()
		if err != nil || len(apps) != len(initial)+1 {
			t.Fatalf("expected one additional qualifying Lead, got %d additional Applications (%v)", len(apps)-len(initial), err)
		}

		ad["url"] = "https://board.example.test/job/manual"
		ad["title"] = "Build Engineer"
		ad["jd_markdown"] = "Build systems specialist"
		ad["jd_completeness"] = "blurb"
		args["listing_status"] = "incomplete"
		says(t, invoke("discover_lead", args, false), "review")
		var manual struct{ ID string }
		body = invoke("capture_lead", ad, false)
		if err := json.Unmarshal([]byte(body), &manual); err != nil || manual.ID == "" {
			t.Fatalf("manual capture: %s (%v)", body, err)
		}

		ad["aggregator_url"] = ad["url"]
		ad["url"] = "https://employer.example.test/jobs/manual"
		ad["title"] = "Build Systems Specialist"
		ad["jd_completeness"] = "full"
		args["listing_status"] = "live"
		says(t, invoke("discover_lead", args, false), "duplicate", manual.ID)
	})
}
