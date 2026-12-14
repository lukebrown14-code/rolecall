package mcp_test

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
)

// The fixture Workspace's age limit is 30 days.
func TestCaptureLeadSavesAnywayOnlyWhenTold(t *testing.T) {
	session, root := workspaceCopy(t)
	first := decode[captureOut](t, callTool(t, session, "capture_lead", newLead(nil)))
	// The same ad again, and past the age limit: both refusals apply.
	again := func(changes map[string]any) map[string]any {
		args := newLead(map[string]any{"posted": daysAgo(45)})
		maps.Copy(args, changes)
		return args
	}
	for name, tc := range map[string]struct {
		changes map[string]any
		want    []string
	}{
		"the defaults":             {nil, []string{first.ID, "allow_duplicate", "ask the Owner"}},
		"both false":               {map[string]any{"allow_duplicate": false, "ignore_search_rules": false}, []string{first.ID, "allow_duplicate"}},
		"only ignore_search_rules": {map[string]any{"ignore_search_rules": true}, []string{first.ID, "allow_duplicate"}},
		"only allow_duplicate":     {map[string]any{"allow_duplicate": true}, []string{"Search rule", "expired", "ignore_search_rules", "ask the Owner"}},
	} {
		got := refuses(t, session, root, "capture_lead", again(tc.changes), mcp.Refused)
		for _, part := range tc.want {
			if !strings.Contains(got.Message, part) {
				t.Errorf("%s: %q does not say %q", name, got.Message, part)
			}
		}
	}
	// Validation is not overridden.
	refuses(t, session, root, "capture_lead", again(map[string]any{"allow_duplicate": true, "ignore_search_rules": true, "url": "javascript:alert(1)"}), mcp.Invalid)

	out := decode[captureOut](t, callTool(t, session, "capture_lead", again(map[string]any{"allow_duplicate": true, "ignore_search_rules": true})))
	said := strings.Join(out.Warnings, "\n")
	for _, part := range []string{"allow_duplicate", first.ID, "ignore_search_rules", "expired", "45 days old", "may still dismiss " + out.ID} {
		if !strings.Contains(said, part) {
			t.Errorf("warnings %q do not say %q", said, part)
		}
	}
	// The overrides are not meta.yml keys, and nothing else is set for them.
	meta := read(t, inJobs(root, out.ID, "meta.yml"))
	for _, key := range []string{"allow_duplicate", "ignore_search_rules", "filter_overruled"} {
		if strings.Contains(meta, key) {
			t.Errorf("meta.yml holds %s:\n%s", key, meta)
		}
	}
}

func TestCaptureLeadOverrideAlone(t *testing.T) {
	listing := "https://jobs.example.test/listing/88120"
	for name, tc := range map[string]struct {
		changes map[string]any
		warning []string // none means saved without a word
		listed  bool     // check_rules would dismiss it
	}{
		"a duplicate": {map[string]any{"allow_duplicate": true}, []string{"allow_duplicate", "likely the same role"}, true},
		"the same listing": {map[string]any{"allow_duplicate": true, "title": "Site Reliability Engineer", "company": "Other", "url": "https://example.test/other/5512",
			"aggregator_url": listing, "jd_markdown": "Another ad."}, []string{"allow_duplicate", "same listing"}, false},
		"past the age limit": {map[string]any{"ignore_search_rules": true, "title": "Analyst", "company": "Other", "url": "https://example.test/other/1", "jd_markdown": "Analyse.",
			"posted": daysAgo(45)}, []string{"ignore_search_rules", "expired"}, true},
		"over the applicant cap": {map[string]any{"ignore_search_rules": true, "title": "Analyst", "company": "Other", "url": "https://example.test/other/2", "jd_markdown": "Analyse.",
			"source": "linkedin", "applicants": 250}, []string{"ignore_search_rules", "applicant_cap"}, true},
		"nothing to override": {map[string]any{"allow_duplicate": true, "ignore_search_rules": true, "title": "Analyst", "company": "Other",
			"url": "https://example.test/other/3", "jd_markdown": "Analyse."}, nil, false},
	} {
		t.Run(name, func(t *testing.T) {
			session, root := workspaceCopy(t)
			first := decode[captureOut](t, callTool(t, session, "capture_lead", newLead(map[string]any{"aggregator_url": listing})))
			out := decode[captureOut](t, callTool(t, session, "capture_lead", newLead(tc.changes)))
			read(t, inJobs(root, out.ID, "meta.yml"))
			said := strings.Join(out.Warnings, "\n")
			if tc.warning == nil {
				if said != "" {
					t.Errorf("warnings = %q", said)
				}
				return
			}
			if _, duplicate := tc.changes["allow_duplicate"]; duplicate && !strings.Contains(said, first.ID) {
				t.Errorf("warnings %q do not name %s", said, first.ID)
			}
			for _, part := range append(tc.warning, "may still dismiss") {
				if !strings.Contains(said, part) {
					t.Errorf("warnings %q do not say %q", said, part)
				}
			}
			// What the warning warns of.
			rules := decode[struct {
				WouldDismiss []struct {
					ID string `json:"id"`
				} `json:"would_dismiss"`
			}](t, callTool(t, session, "check_rules", map[string]any{}))
			listed := slices.ContainsFunc(rules.WouldDismiss, func(row struct {
				ID string `json:"id"`
			}) bool {
				return row.ID == out.ID
			})
			if listed != tc.listed {
				t.Errorf("check_rules lists it = %v, want %v", listed, tc.listed)
			}
		})
	}
}

// inputsOf is a tool's input schema, one description per argument.
func inputsOf(t *testing.T, tool string) map[string]string {
	t.Helper()
	listed, err := fixtureSession(t).ListTools(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for _, each := range listed.Tools {
		if each.Name != tool {
			continue
		}
		raw, err := json.Marshal(each.InputSchema)
		if err != nil {
			t.Fatal(err)
		}
		var schema struct {
			Properties map[string]struct {
				Description string `json:"description"`
			} `json:"properties"`
			Required []string `json:"required"`
		}
		if err := json.Unmarshal(raw, &schema); err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for name, property := range schema.Properties {
			out[name] = property.Description
			if (name == "allow_duplicate" || name == "ignore_search_rules") && slices.Contains(schema.Required, name) {
				t.Errorf("%s is required", name)
			}
		}
		return out
	}
	t.Fatalf("no tool %s", tool)
	return nil
}

func TestCaptureLeadOverridesAreTheOwnersCall(t *testing.T) {
	arguments := inputsOf(t, "capture_lead")
	for _, name := range []string{"allow_duplicate", "ignore_search_rules"} {
		if !strings.Contains(arguments[name], "only when the Owner asked for this ad to be saved anyway") {
			t.Errorf("%s: %q", name, arguments[name])
		}
	}
}

// Every meta.yml key a write tool can set comes back from get_application. The keys are
// read from capture_lead's schema and from agentValues, which the Agent row holds
// update_application to, so a new one fails here until get_application returns it.
func TestGetApplicationReturnsEveryWritableKey(t *testing.T) {
	session, root := workspaceCopy(t)
	// No Search rules, and any Track name.
	write(t, root+"/workspace.json", `{"schema": 1}`)
	captured := map[string]any{
		"title": "Backend Engineer", "company": "Acme", "track": "SWE", "url": "https://example.test/acme/4821",
		"aggregator_url": "https://example.test/listing/4821", "jd_completeness": "full", "closes": "2099-12-31", "closes_unclear": true,
		"posted": "2026-12-01", "posted_label": "14d ago", "applicants": 12, "source": "greenhouse", "search_query": "backend",
		"recruiter": "Wattle Talent", "employment_type": "contract", "term_months": 6, "extension": "possible", "sponsorship": "offered",
		"pay_min": 90, "pay_max": 110, "pay_unit": "hour", "currency": "AUD",
	}
	arguments := inputsOf(t, "capture_lead")
	for _, option := range []string{"jd_markdown", "allow_duplicate", "ignore_search_rules"} {
		delete(arguments, option)
	}
	if got, want := slices.Sorted(maps.Keys(captured)), slices.Sorted(maps.Keys(arguments)); !slices.Equal(got, want) {
		t.Fatalf("capture_lead takes %v, this test writes %v", want, got)
	}

	id := decode[captureOut](t, callTool(t, session, "capture_lead", newLead(captured))).ID
	returns := func(written map[string]any) {
		t.Helper()
		meta := decode[struct {
			Meta map[string]any `json:"meta"`
		}](t, callTool(t, session, "get_application", map[string]any{"id": id})).Meta
		for key, value := range written {
			got, _ := json.Marshal(meta[key])
			want, _ := json.Marshal(value)
			if string(got) != string(want) {
				t.Errorf("get_application %s = %s, want %s", key, got, want)
			}
		}
	}
	returns(captured)
	returns(map[string]any{"added_by": "agent"})

	updated := map[string]any{}
	for key, sample := range agentValues {
		updated[key] = sample.value
	}
	callOK(t, session, "update_application", map[string]any{"id": id, "fields": updated})
	returns(updated)

	callOK(t, session, "set_fit", map[string]any{"id": id, "fit": "Good", "reasoning_markdown": "Fine."})
	callOK(t, session, "update_jd", map[string]any{"id": id, "jd_markdown": "A blurb.", "jd_completeness": "blurb"})
	returns(map[string]any{"fit": "Good", "jd_completeness": "blurb"})
}
