package mcp_test

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	sdk "github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/lukebrown14-code/rolecall/internal/mcp"
)

// The fixture Workspace's age limit is 30 days.
func TestCaptureLeadSavesAnywayOnlyWhenTold(t *testing.T) {
	t.Parallel()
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
	for _, part := range []string{"allow_duplicate", first.ID, "ignore_search_rules", "expired", "45 days old", "no Search rule will dismiss " + out.ID} {
		if !strings.Contains(said, part) {
			t.Errorf("warnings %q do not say %q", said, part)
		}
	}
	// The overrides are not meta.yml keys: what they leave behind is filter_overruled.
	meta := recordText(t, root, out.ID)
	for _, key := range []string{"allow_duplicate", "ignore_search_rules"} {
		if strings.Contains(meta, key) {
			t.Errorf("meta.yml holds %s:\n%s", key, meta)
		}
	}
	if !strings.Contains(meta, overruledLine) {
		t.Errorf("meta.yml does not hold %s:\n%s", overruledLine, meta)
	}
}

func TestCaptureLeadOverrideAlone(t *testing.T) {
	t.Parallel()
	listing := "https://jobs.example.test/listing/88120"
	for name, tc := range map[string]struct {
		changes map[string]any
		warning []string // none means nothing was overridden: no word, no filter_overruled
	}{
		"a duplicate": {map[string]any{"allow_duplicate": true}, []string{"allow_duplicate", "likely the same role"}},
		"the same listing": {map[string]any{"allow_duplicate": true, "title": "Site Reliability Engineer", "company": "Other", "url": "https://example.test/other/5512",
			"aggregator_url": listing, "jd_markdown": "Another ad."}, []string{"allow_duplicate", "same listing"}},
		"past the age limit": {map[string]any{"ignore_search_rules": true, "title": "Analyst", "company": "Other", "url": "https://example.test/other/1", "jd_markdown": "Analyse.",
			"posted": daysAgo(45)}, []string{"ignore_search_rules", "expired"}},
		"over the applicant cap": {map[string]any{"ignore_search_rules": true, "title": "Analyst", "company": "Other", "url": "https://example.test/other/2", "jd_markdown": "Analyse.",
			"source": "linkedin", "applicants": 250}, []string{"ignore_search_rules", "applicant_cap"}},
		"nothing to override": {map[string]any{"allow_duplicate": true, "ignore_search_rules": true, "title": "Analyst", "company": "Other",
			"url": "https://example.test/other/3", "jd_markdown": "Analyse."}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			session, root := workspaceCopy(t)
			first := decode[captureOut](t, callTool(t, session, "capture_lead", newLead(map[string]any{"aggregator_url": listing})))
			out := decode[captureOut](t, callTool(t, session, "capture_lead", newLead(tc.changes)))
			meta := recordText(t, root, out.ID)
			said := strings.Join(out.Warnings, "\n")
			if tc.warning == nil {
				if said != "" {
					t.Errorf("warnings = %q", said)
				}
				if strings.Contains(meta, "filter_overruled") {
					t.Errorf("nothing was overridden, but meta.yml says so:\n%s", meta)
				}
				return
			}
			if _, duplicate := tc.changes["allow_duplicate"]; duplicate && !strings.Contains(said, first.ID) {
				t.Errorf("warnings %q do not name %s", said, first.ID)
			}
			for _, part := range append(tc.warning, "no Search rule will dismiss "+out.ID) {
				if !strings.Contains(said, part) {
					t.Errorf("warnings %q do not say %q", said, part)
				}
			}
			if !strings.Contains(meta, overruledLine) {
				t.Errorf("meta.yml does not hold %s:\n%s", overruledLine, meta)
			}
			// Neither it nor, in its place, the one it was saved over.
			for _, id := range []string{first.ID, out.ID} {
				if reasons := ruleReasons(t, session, id); len(reasons) != 0 {
					t.Errorf("check_rules lists %s: %v", id, reasons)
				}
			}
		})
	}
}

// A title an exclude_titles pattern rules out refuses a Lead the same way an age past the
// limit does, and ignore_search_rules saves it anyway, as when the Owner asks for it.
func TestCaptureLeadTitleExclusionCanBeOverridden(t *testing.T) {
	t.Parallel()
	session, root := workspaceCopyWith(t, `{"tracks":["SWE","Platform"],"search_rules":{"exclude_titles":["Lead"]},
		"sources":[{"name":"greenhouse","type":"api","platform":"greenhouse","targets":["cultureamp"]}]}`)
	got := refuses(t, session, root, "capture_lead", newLead(map[string]any{"title": "Lead Engineer"}), mcp.Refused)
	for _, part := range []string{"Search rule", "title contains Lead", "ignore_search_rules", "ask the Owner"} {
		if !strings.Contains(got.Message, part) {
			t.Errorf("refusal %q does not say %q", got.Message, part)
		}
	}
	// A title the pattern does not match is saved without one.
	callOK(t, session, "capture_lead", newLead(map[string]any{"title": "Backend Engineer", "url": "https://example.test/acme/4822"}))
	// The Owner asked for a matching ad to be saved anyway.
	out := decode[captureOut](t, callTool(t, session, "capture_lead", newLead(map[string]any{
		"title": "Lead Engineer", "ignore_search_rules": true, "url": "https://example.test/acme/4823",
	})))
	said := strings.Join(out.Warnings, "\n")
	for _, part := range []string{"ignore_search_rules", "title contains Lead", "no Search rule will dismiss " + out.ID} {
		if !strings.Contains(said, part) {
			t.Errorf("warnings %q do not say %q", said, part)
		}
	}
	if meta := recordText(t, root, out.ID); !strings.Contains(meta, overruledLine) {
		t.Errorf("meta.yml does not hold %s:\n%s", overruledLine, meta)
	}
}

func TestLookupDiscoveryExcludesMatchingTitles(t *testing.T) {
	t.Parallel()
	session, _ := blankWorkspace(t, `{"tracks":["SWE"],"search_rules":{"exclude_titles":["Lead"]}}`)
	type decision struct{ Decision, Reason, ID string }
	check := func(ad map[string]any, want string) decision {
		t.Helper()
		got := decode[decision](t, callTool(t, session, "lookup_discovery", ad))
		if got.Decision != want {
			t.Fatalf("lookup = %+v, want %s", got, want)
		}
		return got
	}
	ad := newLead(map[string]any{"title": "Lead Engineer", "ignore_search_rules": true})
	if got := check(ad, "excluded"); !strings.Contains(got.Reason, "title contains Lead") {
		t.Errorf("exclusion reason = %q", got.Reason)
	}
	saved := decode[captureOut](t, callTool(t, session, "capture_lead", ad))
	if got := check(ad, "duplicate"); got.ID != saved.ID {
		t.Errorf("duplicate id = %q, want %q", got.ID, saved.ID)
	}
	check(newLead(map[string]any{
		"title": "Backend Engineer", "jd_markdown": "Work alongside the Lead Engineer.",
		"url": "https://example.test/backend",
	}), "assess")
}

// overruledLine is how a new folder's meta.yml says no Search rule may dismiss it.
const overruledLine = `filter_overruled: "true"` + "\n"

// ruleReasons is every filter_reason check_rules holds against id, in any of its lists.
func ruleReasons(t *testing.T, session *sdk.ClientSession, id string) []string {
	t.Helper()
	out := decode[checkRulesOut](t, callTool(t, session, "check_rules", map[string]any{}))
	var reasons []string
	for _, row := range slices.Concat(out.WouldDismiss, out.Drafts, out.Borderline) {
		if row.ID == id {
			for _, r := range row.Reasons {
				reasons = append(reasons, r.Reason)
			}
		}
	}
	return reasons
}

// One Lead that breaks every rule check_rules has a filter_reason for. Taking the key away
// again shows that only it holds them back.
func TestNoRuleDismissesAnAdSavedAnyway(t *testing.T) {
	t.Parallel()
	session, root := workspaceCopy(t)
	first := decode[captureOut](t, callTool(t, session, "capture_lead", newLead(nil)))
	saved := decode[captureOut](t, callTool(t, session, "capture_lead", newLead(map[string]any{
		"allow_duplicate": true, "ignore_search_rules": true, "jd_markdown": "Australian citizens only.",
		"closes": daysAgo(1), "posted": daysAgo(45), "source": "linkedin", "applicants": 250,
	})))
	// listing is what a later check of the ad records.
	sqlExec(t, root, "UPDATE applications SET listing='gone' WHERE folder='jobs/"+saved.ID+"'")

	for _, id := range []string{first.ID, saved.ID} {
		if reasons := ruleReasons(t, session, id); len(reasons) != 0 {
			t.Errorf("check_rules lists %s: %v", id, reasons)
		}
	}
	before := tree(t, root)
	applied := decode[applyRulesOut](t, callTool(t, session, "apply_rules", map[string]any{"ids": []string{saved.ID, first.ID}}))
	if len(applied.Dismissed) != 0 || len(applied.Results) != 2 || applied.Results[0].Code != mcp.Refused ||
		!strings.Contains(applied.Results[0].Message, "asked for it to be saved") {
		t.Errorf("apply_rules = %+v", applied)
	}
	if !maps.Equal(before, tree(t, root)) {
		t.Error("apply_rules wrote")
	}

	sqlExec(t, root, "UPDATE applications SET filter_overruled=NULL WHERE folder='jobs/"+saved.ID+"'")
	want := []string{"closed", "pulled", "expired", "applicant_cap", "blocker", "duplicate"}
	if got := ruleReasons(t, session, saved.ID); !slices.Equal(got, want) {
		t.Errorf("without filter_overruled check_rules says %v, want %v", got, want)
	}
}

// filter_overruled follows from an override that was used; no client writes it itself.
func TestClientsCannotSetFilterOverruled(t *testing.T) {
	t.Parallel()
	session, root := workspaceCopy(t)
	if _, taken := inputsOf(t, "capture_lead")["filter_overruled"]; taken {
		t.Error("capture_lead takes filter_overruled")
	}
	before := tree(t, root)
	if got := callTool(t, session, "capture_lead", newLead(map[string]any{"filter_overruled": true})); !got.IsError {
		t.Error("capture_lead saved a filter_overruled from the client")
	}
	if !maps.Equal(before, tree(t, root)) {
		t.Error("the refused capture_lead changed the Workspace")
	}
	refuses(t, session, root, "update_application", map[string]any{"id": "SWE/fern", "fields": map[string]any{"filter_overruled": true}}, mcp.Refused)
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
	t.Parallel()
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
	t.Parallel()
	session, root := workspaceCopy(t)
	// No Search rules, and any Track name.
	write(t, root+"/workspace.json", `{"schema": 1}`)
	captured := map[string]any{
		"title": "Backend Engineer", "company": "Acme", "track": "SWE", "url": "https://example.test/acme/4821",
		"aggregator_url": "https://example.test/listing/4821", "jd_completeness": "full", "closes": "2099-12-31", "closes_unclear": true,
		"posted": time.Now().AddDate(0, 0, -14).Format(time.DateOnly), "posted_label": "14d ago", "applicants": 12, "source": "greenhouse", "search_query": "backend",
		"location": "Melbourne, VIC", "work_arrangement": "hybrid", "cover_letter_requirement": "required",
		"recruiter": "Wattle Talent", "employment_type": "contract", "term_months": 6, "extension": "possible", "sponsorship": "offered",
		"pay_min": 90, "pay_max": 110, "pay_unit": "hour", "currency": "AUD",
	}
	arguments := inputsOf(t, "capture_lead")
	for _, option := range []string{"jd_markdown", "ad_ref", "allow_duplicate", "ignore_search_rules"} {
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
