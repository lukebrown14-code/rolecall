package store_test

// The cases the Plugin's Python rules check carried, ported to the Go check and kept
// here now that the script is gone.

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/sweep"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
)

// checkDay is the day the Python tests run the rules on.
var checkDay = time.Date(2026, 11, 16, 12, 0, 0, 0, time.UTC)

const (
	limit30 = `{"search_rules":{"max_posting_age_days":30}}`
	// limit1 puts every age of a day or more past the limit, so the note shows the days
	// a label reads as.
	limit1 = `{"search_rules":{"max_posting_age_days":1}}`
)

func sweepBlockers(configured []any, dropped []string) (store.BlockerMatcher, error) {
	blockers, err := sweep.BlockersFor(configured, dropped)
	return func(text string) []string { return sweep.BlockerHits(text, blockers) }, err
}

// rulesStore is an empty Workspace holding workspace.json as given.
func settingsStore(t *testing.T, config string) *store.Store {
	t.Helper()
	root := testenv.ImportedWorkspace(t, "settings:"+config, func(dir string) error {
		return os.WriteFile(filepath.Join(dir, "workspace.json"), []byte(config), 0o600)
	})
	s, err := store.OpenWorkspace(root)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Close() })
	return s
}

// savedMeta is a meta.yml with extra keys and a status_log of "Status at" entries, a new
// Lead when none is given.
func savedMeta(company, keys string, log ...string) string {
	if len(log) == 0 {
		log = []string{"Lead 2026-11-01"}
	}
	meta := "schema: 1\ntitle: Engineer\ncompany: " + company + "\ntrack: SWE\n" + keys + "status_log:\n"
	for _, entry := range log {
		status, at, _ := strings.Cut(entry, " ")
		meta += "  - {status: " + status + ", at: " + at + "}\n"
	}
	return meta
}

// verdictLines is each verdict as "folder: reason certain|borderline: note; …".
func verdictLines(t *testing.T, s *store.Store) []string {
	t.Helper()
	verdicts, err := s.CheckRules(sweepBlockers, checkDay)
	if err != nil {
		t.Fatal(err)
	}
	var lines []string
	for _, v := range verdicts {
		var findings []string
		for _, f := range v.Findings {
			certainty := "certain"
			if !f.Certain {
				certainty = "borderline"
			}
			findings = append(findings, f.Reason+" "+certainty+": "+f.Note)
		}
		lines = append(lines, filepath.Base(v.Application.Folder)+": "+strings.Join(findings, "; "))
	}
	return lines
}

// snapshot is every file of the Workspace and its bytes.
func snapshot(t *testing.T, root string) map[string]string {
	t.Helper()
	files := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(path)
		files[path] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestCheckRulesOnOneLead(t *testing.T) {
	t.Parallel()
	label := func(l string) string { return "posted_label: " + strconv.Quote(l) + "\n" }
	expired := func(days, l string) []string {
		return []string{`lead: expired certain: ` + days + ` ("` + l + `"); limit 1 days`}
	}
	borderline := []string{`lead: expired borderline: 28-61 days old ("1mo ago"), borderline; limit 30 days`}
	const caps = `{"search_rules":{"max_applicants":{"LinkedIn":100}},` +
		`"sources":[{"name":"seek","type":"browser","rules":{"max_applicants":50}}]}`

	for _, c := range []struct {
		name, config, keys, jd string
		want                   []string
	}{
		// Age labels read as day ranges.
		{"days", limit1, label("14d ago"), "", expired("14 days old", "14d ago")},
		{"thirty plus", limit1, label("Posted 30+ Days Ago"), "", expired("30+ days old", "Posted 30+ Days Ago")},
		{"a month", limit1, label("1mo ago"), "", expired("28-61 days old", "1mo ago")},
		{"weeks", limit1, label("2w ago"), "", expired("14-20 days old", "2w ago")},
		{"hours", limit1, label("3 hours ago"), "", nil},
		{"just posted", limit1, label("Just posted"), "", nil},
		{"yesterday", limit1, label("yesterday"), "", expired("1 days old", "yesterday")},
		{"unreadable is unknown, not fresh or old", limit1, label("Featured"), "", nil},
		// At or past the limit, and a range across it.
		{"past the limit", limit30, label("Posted 30+ Days Ago"), "",
			[]string{`lead: expired certain: 30+ days old ("Posted 30+ Days Ago"); limit 30 days`}},
		{"across the limit", limit30, label("1mo ago"), "", borderline},
		{"under the limit", limit30, label("14d ago"), "", nil},
		{"a label decided discard", `{"search_rules":{"max_posting_age_days":30,"ambiguous_age_labels":{"1MO  ago":"discard"}}}`,
			label("1mo ago"), "", []string{`lead: expired certain: 28-61 days old ("1mo ago"), borderline; limit 30 days`}},
		{"a label decided keep", `{"search_rules":{"max_posting_age_days":30,"ambiguous_age_labels":{"1mo ago":"keep"}}}`,
			label("1mo ago"), "", nil},
		{"the posted date wins over the label", limit1, "posted: 2026-11-10\n" + label("1mo ago"), "",
			expired("6 days old", "1mo ago")},
		// Applicant caps are per Source, and the registry adds to them.
		{"over the cap", caps, "source: linkedin\napplicants: 140\n", "",
			[]string{"lead: applicant_cap certain: 140 applicants; linkedin cap 100"}},
		{"over a registry cap", caps, "source: seek\napplicants: 51\n", "",
			[]string{"lead: applicant_cap certain: 51 applicants; seek cap 50"}},
		{"at the cap", caps, "source: linkedin\napplicants: 100\n", "", nil},
		{"a source with no cap", caps, "source: \"greenhouse:acme\"\napplicants: 500\n", "", nil},
		{"a source's own age limit", `{"sources":[{"name":"Jora","type":"manual","rules":{"max_posting_age_days":3}}]}`,
			"source: jora\nposted: 2026-11-10\n", "",
			[]string{"lead: expired certain: 6 days old; limit 3 days"}},
		// The contract length rule is a preference: it lists nothing.
		{"contract length is advisory", `{"search_rules":{"max_contract_months":6}}`, "",
			"This is a 12 month contract role.\n", nil},
		// What `check` adds beyond the label gate.
		{"a blocker in the ad", `{}`, "", "Applicants must hold Australian citizenship.\n",
			[]string{"lead: blocker certain: requires Australian citizenship"}},
		{"a negated blocker", `{}`, "", "Australian citizenship is not required.\n", nil},
		// Scraped ads carry non-breaking spaces, which Python reads as spaces.
		{"a negation across a non-breaking space", `{}`, "", "Australian citizenship is not\u00a0required.\n", nil},
		{"a blocker across non-breaking spaces", `{}`, "", "We are unable to offer\u00a0visa\u00a0sponsorship.\n",
			[]string{"lead: blocker certain: states sponsorship is not available"}},
		{"an owner's blocker, the defaults off",
			`{"blockers":["COBOL"],"drop_default_blockers":["citizenship","clearance","residency","sponsorship","work_rights"]}`, "",
			"COBOL. Australian citizenship required.\n", []string{"lead: blocker certain: COBOL"}},
		{"past its closing date", `{}`, "closes: 2026-11-10\n", "", []string{"lead: closed certain: closed 2026-11-10"}},
		{"closing today", `{}`, "closes: 2026-11-16\n", "", nil},
		{"the ad is gone", `{}`, "listing: gone\n", "", []string{"lead: pulled certain: the ad is gone"}},
		{"the ad says closed", `{}`, "listing: closed\n", "", []string{"lead: pulled certain: the ad says it is closed"}},
		{"restored by the Owner", limit30, label("Posted 30+ Days Ago") + "filter_overruled: true\n", "", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := settingsStore(t, c.config)
			folder := writeLead(t, s, "lead", savedMeta("Acme", c.keys))
			if c.jd != "" {
				mustWrite(t, filepath.Join(folder, "jd.md"), c.jd)
			}
			if got := verdictLines(t, s); !slices.Equal(got, c.want) {
				t.Fatalf("verdicts = %q, want %q", got, c.want)
			}
		})
	}
}

func TestCheckRulesIsADryRunOverLeadsAndDrafts(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, limit30)
	writeLead(t, s, "accenture", savedMeta("Accenture", "posted_label: \"Posted 30+ Days Ago\"\n"))
	writeLead(t, s, "heart", savedMeta("Heart Foundation", "posted_label: \"1mo ago\"\n"))
	writeLead(t, s, "leaders", savedMeta("Leaders IT", "posted_label: \"Posted 30+ Days Ago\"\n",
		"Lead 2026-11-01", "Draft 2026-11-02"))
	writeLead(t, s, "fresh", savedMeta("Fresh Co", "posted: 2026-11-10\n"))
	writeLead(t, s, "applied", savedMeta("Sent Co", "posted_label: \"Posted 30+ Days Ago\"\n",
		"Lead 2026-11-01", "Applied 2026-11-02"))
	// A record that does not read is left out.
	if err := setColumn(t, s, writeLead(t, s, "broken", leadHead), "fit", "nonsense"); err != nil {
		t.Fatal(err)
	}
	before := snapshot(t, s.Root())

	verdicts, err := s.CheckRules(sweepBlockers, checkDay)
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, v := range verdicts {
		_, decided := v.Deciding()
		got = append(got, filepath.Base(v.Application.Folder)+" "+v.Application.Status+" "+strconv.FormatBool(decided))
	}
	want := []string{"accenture Lead true", "heart Lead false", "leaders Draft true"}
	if !slices.Equal(got, want) {
		t.Fatalf("verdicts = %q, want %q", got, want)
	}
	if !equalTree(before, snapshot(t, s.Root())) {
		t.Fatal("the dry run wrote")
	}
}

// exclude_titles rules a role out by its title alone, as a whole word, ignoring case. A
// word in the ad body never counts, and a pattern is not found inside a longer word.
func TestCheckRulesExcludesByTitle(t *testing.T) {
	t.Parallel()
	const config = `{"search_rules":{"exclude_titles":["Lead","Staff Engineer","C++"]}}`
	title := func(t *testing.T, title string) []string {
		t.Helper()
		s := settingsStore(t, config)
		writeLead(t, s, "lead", savedMeta("Paper Kite", "title: "+strconv.Quote(title)+"\n"))
		return verdictLines(t, s)
	}
	for name, c := range map[string]struct {
		title string
		want  []string
	}{
		"a whole word in the title": {"Lead Engineer", []string{"lead: title certain: title contains Lead"}},
		"a phrase":                  {"Senior Staff Engineer", []string{"lead: title certain: title contains Staff Engineer"}},
		"literal plus signs":        {"C++ Engineer", []string{"lead: title certain: title contains C++"}},
		"longer plus sequence":      {"C+++ Engineer", nil},
		"unicode suffix":            {"Leadé Engineer", nil},
		"unicode prefix":            {"ÉLead Engineer", nil},
		"combining mark":            {"Lead\u0301 Engineer", nil},
		"leading hash":              {"#Lead Engineer", nil},
		"trailing hash":             {"Lead# Engineer", nil},
		"leading plus":              {"+Lead Engineer", nil},
		"trailing plus":             {"Lead+ Engineer", nil},
		"ordinary punctuation":      {"(Lead) Engineer", []string{"lead: title certain: title contains Lead"}},
		"case is ignored":           {"lead developer", []string{"lead: title certain: title contains Lead"}},
		"not inside a longer word":  {"Leadership Coordinator", nil},
		"no pattern in the title":   {"Software Engineer", nil},
	} {
		t.Run(name, func(t *testing.T) {
			if got := title(t, c.title); !slices.Equal(got, c.want) {
				t.Fatalf("title %q: verdicts = %q, want %q", c.title, got, c.want)
			}
		})
	}
	// A word in the ad body alone never rules a role out.
	s := settingsStore(t, config)
	folder := writeLead(t, s, "lead", savedMeta("Acme", "title: Backend Engineer\n"))
	mustWrite(t, filepath.Join(folder, "jd.md"), "Work alongside Lead and Staff engineers every day.\n")
	if got := verdictLines(t, s); len(got) != 0 {
		t.Fatalf("an ad body word ruled the role out: %q", got)
	}
}

func TestCheckRulesListsOnlyTheLaterOfTwoDuplicateLeads(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, `{}`)
	older := writeLead(t, s, "z-older", savedMeta("Hassett", "", "Lead 2026-11-01"))
	writeLead(t, s, "a-newer", savedMeta("Hassett", "", "Lead 2026-11-05"))
	// Dismissed ones are no original, and a Draft is never a duplicate.
	writeLead(t, s, "gone", savedMeta("Gone Co", "", "Dismissed 2026-10-01"))
	writeLead(t, s, "gone-again", savedMeta("Gone Co", "", "Lead 2026-11-05"))
	writeLead(t, s, "draft", savedMeta("Hassett", "", "Lead 2026-11-09", "Draft 2026-11-10"))

	want := []string{"a-newer: duplicate certain: same employer and title as " + older}
	if got := verdictLines(t, s); !slices.Equal(got, want) {
		t.Fatalf("verdicts = %q, want %q", got, want)
	}
}

// Saved in the same second, the one the Owner asked to have saved anyway came second,
// whatever its folder is called, so the other is not its duplicate.
func TestCheckRulesNeverTakesAnAdSavedAnywayForTheOriginal(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, `{}`)
	writeLead(t, s, "z-original", savedMeta("Hassett", ""))
	writeLead(t, s, "a-saved-anyway", savedMeta("Hassett", "filter_overruled: true\n"))
	if got := verdictLines(t, s); len(got) != 0 {
		t.Fatalf("verdicts = %q, want none", got)
	}
}

// Search rules the import cannot read stop it, naming the key. Blockers are compiled only
// when the rules are checked, so CheckRules reports those as a RulesError that names the
// key and never the value.
func TestCheckRulesRefusesRulesItCannotRead(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, config, key string
		atImport          bool
	}{
		{"age of zero", `{"search_rules":{"max_posting_age_days":0}}`, "max_posting_age_days", true},
		{"a negative cap", `{"search_rules":{"max_applicants":{"linkedin":-1}}}`, "max_applicants", true},
		{"an unknown label action", `{"search_rules":{"ambiguous_age_labels":{"1mo ago":"maybe"}}}`, "ambiguous_age_labels", true},
		{"not an object", `{"search_rules":["30"]}`, "search_rules", true},
		{"a title list that is not a list", `{"search_rules":{"exclude_titles":"Lead"}}`, "exclude_titles", true},
		{"a blank title word", `{"search_rules":{"exclude_titles":["Lead",""]}}`, "exclude_titles", true},
		{"a fraction", `{"search_rules":{"max_contract_months":6.5}}`, "max_contract_months", true},
		{"a text number", `{"search_rules":{"expiry_warning_days":"5"}}`, "expiry_warning_days", true},
		{"a source's own age", `{"sources":[{"name":"x","rules":{"max_posting_age_days":0}}]}`, "max_posting_age_days", true},
		{"a blocker that is no text", `{"blockers":[42424242424242]}`, "blockers", false},
		{"a pattern that does not compile", `{"blockers":[["(zebra","label"]]}`, "blockers", false},
		{"an unknown default", `{"drop_default_blockers":["zebra"]}`, "drop_default_blockers", false},
		{"defaults not a list", `{"drop_default_blockers":"zebra"}`, "drop_default_blockers", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := t.TempDir()
			writeWorkspaceJSON(t, root, c.config)
			s, err := store.OpenWorkspace(root)
			if c.atImport {
				if err == nil {
					_ = s.Close()
					t.Fatal("imported rules it cannot read")
				}
				if !strings.Contains(err.Error(), c.key) || strings.Contains(err.Error(), "zebra") || strings.Contains(err.Error(), "42424242424242") {
					t.Fatalf("err = %v, want it to name %s and not quote the file", err, c.key)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = s.Close() }()
			_, err = s.CheckRules(sweepBlockers, checkDay)
			var bad *store.RulesError
			if !errors.As(err, &bad) {
				t.Fatalf("err = %v, want a RulesError", err)
			}
			if bad.Path != filepath.Join(s.Root(), "rolecall.sqlite") || !strings.Contains(bad.Reason, c.key) {
				t.Fatalf("err = %v, want the path and %s", err, c.key)
			}
			if strings.Contains(bad.Reason, "zebra") || strings.Contains(bad.Reason, "42424242424242") {
				t.Fatalf("the reason quotes the file: %s", bad.Reason)
			}
		})
	}
}

func TestImportRefusesAWorkspaceFileThatIsNotJSON(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeWorkspaceJSON(t, root, "{")
	if s, err := store.OpenWorkspace(root); err == nil {
		_ = s.Close()
		t.Fatal("imported a workspace.json that is not JSON")
	}
}

func TestDismissByRule(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 11, 16, 9, 30, 0, 0, time.UTC)
	const keys = "posted_label: \"Posted 30+ Days Ago\"\n"
	for _, c := range []struct {
		name, meta string
		written    bool
	}{
		{"a Lead", savedMeta("Acme", keys), true},
		{"a Draft", savedMeta("Acme", keys, "Lead 2026-11-01", "Draft 2026-11-02"), true},
		{"one the Owner restored", savedMeta("Acme", "filter_overruled: true\n"), false},
		{"already Dismissed", savedMeta("Acme", "", "Dismissed 2026-11-01"), false},
		{"already sent", savedMeta("Acme", "", "Applied 2026-11-01"), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := settingsStore(t, `{}`)
			folder := writeLead(t, s, "lead", c.meta)
			before := metaText(t, s, folder)
			written, err := s.DismissByRule(folder, store.FilterExpired, "30+ days old; limit 30 days", at)
			if err != nil || written != c.written {
				t.Fatalf("written = %v, %v", written, err)
			}
			got := metaText(t, s, folder)
			if !c.written {
				if got != before {
					t.Fatalf("meta.yml changed:\n%s\nwas\n%s", got, before)
				}
				return
			}
			for _, want := range []string{"filter_reason: \"expired\"\n", "filter_note: \"30+ days old; limit 30 days\"\n",
				"  - {status: Dismissed, at: 2026-11-16T09:30:00Z}\n"} {
				if !strings.Contains(got, want) {
					t.Errorf("meta.yml lacks %q:\n%s", want, got)
				}
			}
		})
	}
}

func TestDismissByRuleRefusesAnUnknownReason(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, `{}`)
	folder := writeLead(t, s, "lead", savedMeta("Acme", ""))
	if written, err := s.DismissByRule(folder, "bored", "x", checkDay); err == nil || written {
		t.Fatalf("written = %v, %v", written, err)
	}
}
