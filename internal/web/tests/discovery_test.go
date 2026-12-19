package web_test

import (
	"encoding/json"
	"path/filepath"
	"testing"
)

func TestDiscovery(t *testing.T) {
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
		body := discover()
		says(t, body, "saved")
		var result struct{ ID string }
		if err := json.Unmarshal([]byte(body), &result); err != nil {
			t.Fatal(err)
		}
		says(t, invoke("get_application", map[string]any{"id": result.ID}, false), "Maintained Go tools", "Low")
		says(t, discover(), "duplicate", result.ID)
	})
}
