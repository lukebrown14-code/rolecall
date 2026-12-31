package sweep_test

import (
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/sweep"
)

// defaultBlockers and defaultFavourable are what sweep.py's load_blockers returns for a
// Workspace with no blockers of its own.
func defaultBlockers(t *testing.T) []sweep.Blocker {
	t.Helper()
	blockers, err := sweep.BlockersFor(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return blockers
}

func blockerLabels(text string, blockers []sweep.Blocker) []string {
	var out []string
	for _, s := range sweep.Scan(text, blockers, sweep.DefaultFavourable) {
		if s.Kind == sweep.SignalBlocker {
			out = append(out, s.Label)
		}
	}
	return out
}

// plugin/tests/test_sweep.py::blockers_in
func blockersIn(t *testing.T, text string) []string {
	t.Helper()
	return blockerLabels(text, defaultBlockers(t))
}

func TestScanFlagsCitizenshipAndClearance(t *testing.T) {
	t.Parallel()
	got := blockersIn(t, "Must be an Australian citizen with NV1 clearance.")
	want := []string{
		"requires Australian citizenship",
		"requires an AU security clearance (citizens only)",
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("got %v, want %v", got, want)
	}
}

func TestScanLetsFalsePositivesThrough(t *testing.T) {
	t.Parallel()
	for _, text := range []string{
		"Expect PR review and code review as part of the job.",
		"We welcome applications from Australian citizens, permanent residents and visa holders. " +
			"Equal opportunity employer.",
		"Australian citizenship is not required.",
	} {
		if got := blockersIn(t, text); len(got) != 0 {
			t.Errorf("%q: got %v, want none", text, got)
		}
	}
}

func TestScanFavourableOnlyShortTerms(t *testing.T) {
	t.Parallel()
	blockers := defaultBlockers(t)
	hits := sweep.Scan("A 6 month contract.", blockers, sweep.DefaultFavourable)
	if len(hits) != 1 || hits[0].Kind != sweep.SignalFavourable {
		t.Fatalf("hits = %+v", hits)
	}
	if got := sweep.Scan("Contract Recruitment | Permanent Recruitment", blockers, sweep.DefaultFavourable); len(got) != 0 {
		t.Fatalf("got %+v, want none", got)
	}
}

// plugin/tests/test_shared_modules.py::test_signals_own_blockers_add_to_the_defaults
func TestOwnBlockersAddToTheDefaults(t *testing.T) {
	t.Parallel()
	defaults := defaultBlockers(t)
	custom, err := sweep.BlockersFor([]any{[]any{"secret handshake", "custom"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(custom) != len(defaults)+1 {
		t.Fatalf("got %d blockers, want %d", len(custom), len(defaults)+1)
	}
	if got := sweep.BlockerHits("Nothing of the sort here.", custom); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
	if got := sweep.BlockerHits("A secret handshake is required.", custom); len(got) != 1 || got[0] != "custom" {
		t.Fatalf("got %v", got)
	}
}

// plugin/tests/test_shared_modules.py::test_a_plain_text_blocker_matches_whole_words
func TestPlainTextBlockerMatchesWholeWords(t *testing.T) {
	t.Parallel()
	blockers, err := sweep.BlockersFor([]any{".NET", "C#"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		ad   string
		want []string
	}{
		{"We build in .NET and C#.", []string{".NET", "C#"}},
		{"We love the internet and C## style.", nil},
		{"No .NET experience is required.", nil},
	}
	for _, c := range cases {
		if got := sweep.BlockerHits(c.ad, blockers); strings.Join(got, "|") != strings.Join(c.want, "|") {
			t.Errorf("%q: got %v, want %v", c.ad, got, c.want)
		}
	}
	if got := sweep.BlockerHits("You must be an Australian citizen.", blockers); len(got) != 1 ||
		got[0] != "requires Australian citizenship" {
		t.Fatalf("got %v", got)
	}
}

// plugin/tests/test_shared_modules.py::test_a_default_blocker_is_dropped_by_name_or_replaced_by_label
func TestDefaultBlockerDroppedByNameOrReplacedByLabel(t *testing.T) {
	t.Parallel()
	citizen := "You must be an Australian citizen."
	dropped, err := sweep.BlockersFor(nil, []string{"citizenship"})
	if err != nil {
		t.Fatal(err)
	}
	if got := sweep.BlockerHits(citizen, dropped); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
	if len(dropped) != len(sweep.DefaultBlockers)-1 {
		t.Fatalf("got %d blockers", len(dropped))
	}
	replaced, err := sweep.BlockersFor([]any{[]any{"citizens only", "requires Australian citizenship"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(replaced) != len(sweep.DefaultBlockers) {
		t.Fatalf("got %d blockers", len(replaced))
	}
	if got := sweep.BlockerHits(citizen, replaced); len(got) != 0 {
		t.Fatalf("got %v", got)
	}
	if len(sweep.DefaultBlockerNames) != len(sweep.DefaultBlockers) {
		t.Fatalf("names %d, blockers %d", len(sweep.DefaultBlockerNames), len(sweep.DefaultBlockers))
	}
}

// plugin/tests/test_shared_modules.py::test_a_blocker_of_the_wrong_shape_is_named
func TestBlockerOfTheWrongShapeIsNamed(t *testing.T) {
	t.Parallel()
	cases := []struct {
		configured []any
		dropped    []string
		want       string
	}{
		{[]any{3}, nil, "blockers entry 1"},
		{[]any{" "}, nil, "blockers entry 1"},
		{[]any{"fine", []any{"one"}}, nil, "blockers entry 2"},
		{[]any{[]any{"(", "broken"}}, nil, "blockers entry 1 is not valid RE2"},
		{nil, []string{"citizen"}, "drop_default_blockers"},
	}
	for _, c := range cases {
		_, err := sweep.BlockersFor(c.configured, c.dropped)
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Errorf("configured %v dropped %v: err = %v, want %q", c.configured, c.dropped, err, c.want)
		}
	}
}

func TestPlainBlockerIsCaseInsensitive(t *testing.T) {
	t.Parallel()
	blockers, err := sweep.BlockersFor([]any{"COBOL"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := sweep.BlockerHits("We use cobol daily.", blockers); len(got) != 1 {
		t.Fatalf("got %v", got)
	}
}

func TestNegationReachesAcrossAnAbbreviation(t *testing.T) {
	t.Parallel()
	// The ".NET" blocker sits before a "not required" reach; the "." is not a sentence end.
	blockers, err := sweep.BlockersFor([]any{".NET"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if got := sweep.BlockerHits("No .NET is required to start.", blockers); len(got) != 0 {
		t.Fatalf("got %v, want none", got)
	}
}

func TestDefaultBlockersCompiled(t *testing.T) {
	t.Parallel()
	if len(sweep.DefaultBlockers) != 5 {
		t.Fatalf("got %d default blockers", len(sweep.DefaultBlockers))
	}
	if len(sweep.DefaultFavourable) != 2 {
		t.Fatalf("got %d favourable signals", len(sweep.DefaultFavourable))
	}
	for _, b := range sweep.DefaultBlockers {
		if b.Pattern == "" {
			t.Fatalf("empty pattern for %q", b.Label)
		}
	}
}

// A pattern RE2 refuses is named by its entry, counted from 1, and never quoted.
func TestInvalidRE2BlockerNamesTheEntryAndNotThePattern(t *testing.T) {
	t.Parallel()
	for _, pattern := range []string{`ZEBRA(?!ok)`, `(?<!no )ZEBRA`, `(ZEBRA) \1`, `ZEBRA\Z`, `ZEBRA{2000}`} {
		_, err := sweep.BlockersFor([]any{"fine", []any{pattern, "label"}}, nil)
		want := `blockers entry 2 is not valid RE2: no lookahead, lookbehind, backreferences, \Z or repeat count over 1000`
		if err == nil || err.Error() != want {
			t.Errorf("%s: err = %v, want %q", pattern, err, want)
		}
	}
}

func blockerHits(t *testing.T, text string) []string {
	t.Helper()
	blockers, err := sweep.BlockersFor(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	return sweep.BlockerHits(text, blockers)
}

// The 40-unit reach of "no ... needed" counts characters, as Python's does: a dash and
// curly quotes are three bytes each but one unit each.
func TestNegationWindowCountsCharactersNotBytes(t *testing.T) {
	t.Parallel()
	const waived = "No Australian citizenship \u2013 or \u201cPR\u201d \u2013 needed."
	if got := blockerHits(t, waived); len(got) != 0 {
		t.Errorf("hits = %v, want none: the requirement is waived", got)
	}
	// Past 40 characters the "no" no longer reaches "needed".
	const far = "No Australian citizenship \u2013 or \u201cPR\u201d \u2013 or anything of the kind at all, needed."
	if got := blockerHits(t, far); len(got) != 1 {
		t.Errorf("hits = %v, want the citizenship blocker", got)
	}
}

// A ";" ends the reach of "no": the clause after it is a new one.
func TestSemicolonEndsTheNegationWindow(t *testing.T) {
	t.Parallel()
	if got := blockerHits(t, "Australian citizens: no exceptions, required."); len(got) != 0 {
		t.Errorf("with a comma, hits = %v, want none", got)
	}
	if got := blockerHits(t, "Australian citizens: no exceptions; required."); len(got) != 1 {
		t.Errorf("with a semicolon, hits = %v, want the citizenship blocker", got)
	}
}
