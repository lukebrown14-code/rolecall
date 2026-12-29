package screens_test

import (
	"net/url"
	"strings"
	"testing"
)

func TestSettingsSearchWrites(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	if out := s.post("/settings/search/places", url.Values{"places": {"Sydney, APAC"}}); !strings.Contains(out, "Saved Search area") {
		t.Errorf("saving Places said %q", out)
	}
	if ws := s.file(); !strings.Contains(ws, `"Sydney"`) || !strings.Contains(ws, `"APAC"`) {
		t.Errorf("Places did not land: %s", ws)
	}
	if out := s.post("/settings/search/remote", url.Values{"remote": {"anywhere"}}); !strings.Contains(out, "Saved Remote roles") {
		t.Errorf("saving Remote roles said %q", out)
	}
	if ws := s.file(); !strings.Contains(ws, `"remote": "anywhere"`) {
		t.Errorf("Remote roles did not land: %s", ws)
	}
	says(t, s.get("/settings/search/remote"), `value="in-country"`, "count if in my country")
	says(t, s.post("/settings/search/remote", url.Values{"remote": {"in-country"}}), "Saved Remote roles: count if in my country")
	if ws := s.file(); !strings.Contains(ws, `"remote": "in-country"`) {
		t.Errorf("In my country did not land: %s", ws)
	}
	// A refused Remote rule keeps the typed value and the file.
	before := s.file()
	out := s.post("/settings/search/remote", url.Values{"remote": {"sideways"}})
	if s.file() != before {
		t.Error("a refused Remote rule wrote the file")
	}
	if !strings.Contains(out, "remote must be") {
		t.Errorf("the refusal does not say how to fix it: %s", out)
	}
}

func TestSettingsRuleWritesAndRefusals(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	if out := s.post("/settings/rule", url.Values{"key": {"max_posting_age_days"}, "value": {"45"}}); !strings.Contains(out, "Saved Max posting age: 45 days") {
		t.Errorf("saving a rule said %q", out)
	}
	if ws := s.file(); !strings.Contains(ws, `"max_posting_age_days": 45`) {
		t.Errorf("the rule did not land: %s", ws)
	}
	// A refused number keeps the typed value.
	before := s.file()
	out := s.post("/settings/rule", url.Values{"key": {"max_posting_age_days"}, "value": {"soon"}})
	if s.file() != before {
		t.Error("a refused rule wrote the file")
	}
	if !strings.Contains(out, "whole number above 0") || !strings.Contains(out, `value="soon"`) {
		t.Errorf("the refusal does not keep the typed value and say how to fix it: %s", out)
	}
	// Each map rule refuses a malformed value.
	for _, tc := range []struct{ key, value, want string }{
		{"max_applicants", "linkedin", "Source then a number"},
		{"ambiguous_age_labels", "1mo ago", "label = discard"},
	} {
		before := s.file()
		out := s.post("/settings/rule", url.Values{"key": {tc.key}, "value": {tc.value}})
		if s.file() != before || !strings.Contains(out, tc.want) {
			t.Errorf("%s = %q: refusal %q, file changed %v", tc.key, tc.value, out, s.file() != before)
		}
	}
	// Empty text clears a rule.
	if out := s.post("/settings/rule", url.Values{"key": {"max_posting_age_days"}, "value": {""}}); !strings.Contains(out, "Cleared Max posting age") {
		t.Errorf("clearing a rule said %q", out)
	}
	if ws := s.file(); strings.Contains(ws, "max_posting_age_days") {
		t.Errorf("the cleared rule is still in the file: %s", ws)
	}
	// A visa rule writes.
	if out := s.post("/settings/rule", url.Values{"key": {"needs_sponsorship"}, "value": {"false"}}); !strings.Contains(out, "Saved Needs sponsorship: No") {
		t.Errorf("saving a visa rule said %q", out)
	}
	if ws := s.file(); !strings.Contains(ws, `"needs_sponsorship": false`) {
		t.Errorf("the visa rule did not land: %s", ws)
	}
	// The form opens on the value in effect: No while it is unset or false.
	if form := s.get("/settings/rule?key=needs_sponsorship"); !strings.Contains(form, `value="false" selected`) {
		t.Errorf("the sponsorship form does not show the current value:\n%s", form)
	}
	// An unknown key writes nothing.
	if out := s.post("/settings/rule", url.Values{"key": {"nonsense"}, "value": {"1"}}); !strings.Contains(out, "no such Search rule") {
		t.Errorf("an unknown rule key said %q", out)
	}
}

func TestSettingsPreferredPlace(t *testing.T) {
	t.Parallel()
	s := settingsStart(t)
	s.post("/settings/search/places", url.Values{"places": {"Sydney, Melbourne"}})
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
	form := s.get("/settings/search/preferred")
	for _, want := range []string{">None</option>", ">Melbourne</option>", "only changes the order"} {
		if !strings.Contains(form, want) {
			t.Errorf("the form lacks %q: %s", want, form)
		}
	}
	save("Sydney", "Saved Preferred place: Sydney")
	undo(save("", "Cleared Preferred place"))
	if preferred() != "Sydney" {
		t.Fatalf("undo left %q", preferred())
	}
	// Removing the place clears it, and undoing that brings it back.
	removed := s.post("/settings/search/places", url.Values{"places": {"Melbourne"}})
	if preferred() != "" {
		t.Fatalf("removed place still preferred: %q", preferred())
	}
	undo(removed)
	if preferred() != "Sydney" {
		t.Fatalf("undo of Places left %q", preferred())
	}
	s.post("/settings/search/remote", url.Values{"remote": {"no"}})
	if preferred() != "Sydney" {
		t.Fatalf("changing Remote roles left %q", preferred())
	}
	before := s.file()
	if out := s.post("/settings/search/preferred", url.Values{"preferred_place": {"Perth"}}); !strings.Contains(out, "must be one of your Places") || s.file() != before {
		t.Errorf("a place outside the Places was accepted: %s", out)
	}
}
