package screens_test

import (
	"net/url"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

func TestSettingsPlacesAndRemote(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	places := func(field, value string) string {
		return s.post("/settings/preference", url.Values{"key": {"places"}, field: {value}})
	}
	// One place or several can be added at once; one already there is not added twice.
	out := places("add", "Sydney, APAC")
	says(t, out, "Saved · Places", ">Job search<small>Australia and 2 more</small>")
	places("add", "Sydney")
	says(t, s.file(), "\"places\": [\n      \"Australia\",\n      \"Sydney\",\n      \"APAC\"\n    ]")
	out = places("remove", "Sydney")
	if ws := s.file(); strings.Contains(ws, `"Sydney"`) || !strings.Contains(ws, `"APAC"`) {
		t.Errorf("removing one place left %s", ws)
	}
	says(t, s.post("/undo?n="+undoSeq(t, out), nil), "Undone ·")
	says(t, s.file(), `"Sydney"`)

	remote := func(value string) string {
		return s.post("/settings/preference", url.Values{"key": {"remote"}, "value": {value}})
	}
	if got := pressed(settingRow(t, remote("in-country"), "pref-remote")); got != "In my country" {
		t.Errorf("Remote roles shows %q", got)
	}
	says(t, s.file(), `"remote": "in-country"`, `"Sydney"`)
	before := s.file()
	says(t, remote("sideways"), `innerHTML:#status-pref-remote`, "Choose a remote policy")
	if s.file() != before {
		t.Error("a refused Remote rule was written")
	}
}

func TestSettingsRuleWritesAndRefusals(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	rule := func(key, value string) string {
		return s.post("/settings/rule", url.Values{"key": {key}, "value": {value}})
	}
	const age = "rule-max_posting_age_days"
	says(t, rule(age, "45"), "Saved · Skip ads older than: 45 days")
	says(t, s.file(), `"max_posting_age_days": 45`)
	before := s.file()
	out := rule(age, "soon")
	says(t, out, `innerHTML:#status-`+age, "whole number above 0")
	if s.file() != before || strings.Contains(out, "settings-desk") {
		t.Errorf("a refused rule wrote, or redrew the page over what was typed: %s", out)
	}
	// Empty text clears a rule.
	says(t, rule(age, ""), "Saved · Skip ads older than: no limit", "No age limit")
	if ws := s.file(); strings.Contains(ws, "max_posting_age_days") {
		t.Errorf("the cleared rule is still set: %s", ws)
	}
	// The two contract limits share a key and stay apart.
	rule("visa-max_contract_months", "6")
	if row := settingRow(t, s.get("/settings?page=listing-limits"), "rule-max_contract_months"); strings.Contains(row, `value="6"`) {
		t.Error("the visa contract limit was written to the Listing limit")
	}
	// Sponsorship is a Yes or a No, and neither until it is answered.
	const visa = "visa-needs_sponsorship"
	says(t, rule(visa, "false"), "Saved · I need visa sponsorship: No")
	says(t, s.file(), `"needs_sponsorship": false`)
	if got := pressed(settingRow(t, s.get("/settings?page=job-search"), visa)); got != "No" {
		t.Errorf("sponsorship shows %q, want No", got)
	}
	says(t, rule("nonsense", "1"), "no such setting")
}

// exclude_titles is typed as a list of words and cleared with empty text.
func TestSettingsExcludeTitles(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	const id = "rule-" + store.RuleExcludeTitles
	rule := func(value string) string {
		return s.post("/settings/rule", url.Values{"key": {id}, "value": {value}})
	}
	says(t, rule("Lead, Staff"), "Saved · Skip titles with these words: Lead, Staff")
	if ws := s.file(); !strings.Contains(ws, `"exclude_titles"`) || !strings.Contains(ws, `"Lead"`) || !strings.Contains(ws, `"Staff"`) {
		t.Errorf("the saved rule is not in the settings: %s", ws)
	}
	for _, invalid := range []string{",", "Lead\nEngineer"} {
		before := s.file()
		if got := rule(invalid); !strings.Contains(got, `class="error-text" role="alert"`) || s.file() != before {
			t.Errorf("invalid title input %q was not refused with the old list intact", invalid)
		}
	}
	says(t, rule(""), "Saved · Skip titles with these words: no limit")
	if ws := s.file(); strings.Contains(ws, `"exclude_titles"`) {
		t.Errorf("the cleared rule is still set: %s", ws)
	}
	// The Listing limits page offers the rule.
	if row := settingRow(t, s.get("/settings?page=listing-limits"), id); !strings.Contains(row, "Skip titles with these words") {
		t.Errorf("the Listing limits page lacks the title rule: %s", row)
	}
}

func TestListingLimitPlaceholders(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	for _, key := range []string{store.RuleMaxPostingAge, store.RuleMaxContract} {
		s.post("/settings/rule", url.Values{"key": {"rule-" + key}, "value": {""}})
	}
	page := s.get("/settings?page=listing-limits")
	const placeholder = `placeholder="Lead, Staff, Principal"`
	says(t, settingRow(t, page, "rule-"+store.RuleExcludeTitles), placeholder)
	for _, key := range []string{store.RuleMaxPostingAge, store.RuleMaxContract} {
		if row := settingRow(t, page, "rule-"+key); strings.Contains(row, placeholder) {
			t.Errorf("numeric rule %s has the title placeholder", key)
		}
	}
}

// Each vague age is kept, skipped or forgotten by itself.
func TestSettingsUnclearAges(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	before := s.file()
	says(t, s.post("/settings/age", url.Values{"label": {"ages ago"}}), "Choose Keep or Skip")
	says(t, s.post("/settings/age", url.Values{"label": {" "}, "value": {"keep"}}), "innerHTML:#status-ages")
	if s.file() != before {
		t.Error("a refused age was written")
	}
	out := s.post("/settings/age", url.Values{"label": {"a  while ago"}, "value": {"keep"}})
	says(t, out, "“a while ago”")
	says(t, s.file(), `"a while ago": "keep"`)
	says(t, s.post("/settings/age", url.Values{"label": {"a while ago"}, "value": {"discard"}}), "Saved “a while ago”")
	says(t, s.file(), `"a while ago": "discard"`)
	out = s.post("/settings/age?remove=1", url.Values{"label": {"a while ago"}})
	if s.file() != before {
		t.Errorf("removing an age left %s", s.file())
	}
	s.post("/undo?n="+undoSeq(t, out), nil)
	says(t, s.file(), `"a while ago": "discard"`)
}

func TestSettingsPreferredPlace(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	place := func(field, value string) string {
		return s.post("/settings/preference", url.Values{"key": {"places"}, field: {value}})
	}
	place("add", "Sydney, Melbourne")
	preferred := func() string {
		t.Helper()
		_, after, found := strings.Cut(s.file(), `"preferred_place": "`)
		if !found {
			return ""
		}
		value, _, _ := strings.Cut(after, `"`)
		return value
	}
	undo := func(out string) {
		t.Helper()
		if got := s.post("/undo?n="+undoSeq(t, out), nil); !strings.Contains(got, "Undone ·") {
			t.Fatalf("undo said %q", got)
		}
	}
	save := func(place, want string) (out string) {
		t.Helper()
		if out = s.post("/settings/search/preferred", url.Values{"preferred_place": {place}}); !strings.Contains(out, want) {
			t.Fatalf("saving %q said %q", place, out)
		}
		if got := preferred(); got != place {
			t.Fatalf("preferred place = %q, want %q", got, place)
		}
		return out
	}
	says(t, settingRow(t, s.get("/settings?page=job-search"), "preferred"), ">None</button>", ">Melbourne</button>", "It never hides a role")
	save("Sydney", "Saved · Preferred place: Sydney")
	undo(save("", "Saved · Preferred place: None"))
	if preferred() != "Sydney" {
		t.Fatalf("undo left %q", preferred())
	}
	// Removing the place clears it, and undoing that brings it back.
	removed := place("remove", "Sydney")
	if preferred() != "" {
		t.Fatalf("removed place still preferred: %q", preferred())
	}
	undo(removed)
	if preferred() != "Sydney" {
		t.Fatalf("undo of Places left %q", preferred())
	}
	s.post("/settings/preference", url.Values{"key": {"remote"}, "value": {"no"}})
	if preferred() != "Sydney" {
		t.Fatalf("changing Remote roles left %q", preferred())
	}
	before := s.file()
	if out := s.post("/settings/search/preferred", url.Values{"preferred_place": {"Perth"}}); !strings.Contains(out, "one of your Places") || s.file() != before {
		t.Errorf("a place outside the Places was accepted: %s", out)
	}
}
