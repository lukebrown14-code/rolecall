package store_test

import (
	"database/sql"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// sqliteDB opens the Workspace's database on a second connection, for what the store API
// has no call for: adding a record of a chosen shape, or making one unreadable.
func sqliteDB(t *testing.T, root string) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(root, "rolecall.sqlite")+"?_pragma=busy_timeout(5000)&_pragma=foreign_keys(1)")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

var statusLogEntry = regexp.MustCompile(`^\s*- \{status: (\w+), at: ([^,}]+)\}$`)

// writeLead adds the Application that this flat meta.yml text describes under
// jobs/SWE/<name> and returns its folder; with no status_log it is a Lead of 2026-11-01.
// Only keys that have a column are accepted, and a comment after a value is dropped, as the
// import does.
func writeLead(t *testing.T, s *store.Store, name, meta string) string {
	t.Helper()
	folder := filepath.Join(s.Root(), "jobs", "SWE", name)
	if err := os.MkdirAll(folder, 0o755); err != nil {
		t.Fatal(err)
	}
	db := sqliteDB(t, s.Root())
	types := map[string]string{}
	rows, err := db.Query("SELECT name, type FROM pragma_table_info('applications')")
	if err != nil {
		t.Fatal(err)
	}
	for rows.Next() {
		var col, typ string
		if err := rows.Scan(&col, &typ); err != nil {
			t.Fatal(err)
		}
		types[col] = typ
	}
	_ = rows.Close()
	values := map[string]any{"folder": "jobs/SWE/" + name}
	var log [][2]string
	for _, line := range strings.Split(meta, "\n") {
		if m := statusLogEntry.FindStringSubmatch(line); m != nil {
			log = append(log, [2]string{m[1], m[2]})
			continue
		}
		key, text, ok := strings.Cut(line, ":")
		if !ok || strings.HasPrefix(line, " ") || key == "schema" || key == "status_log" {
			continue
		}
		if i := strings.Index(text, " #"); i >= 0 {
			text = text[:i]
		}
		text = strings.Trim(strings.TrimSpace(text), `"`)
		switch {
		case key == "track":
			var id int64
			if _, err := db.Exec("INSERT OR IGNORE INTO tracks(name, position) SELECT ?, coalesce(max(position)+1, 0) FROM tracks", text); err != nil {
				t.Fatal(err)
			}
			if err := db.QueryRow("SELECT id FROM tracks WHERE name=?", text).Scan(&id); err != nil {
				t.Fatal(err)
			}
			values["track_id"] = id
		case types[key] == "INTEGER" && (text == "true" || text == "false"):
			values[key] = map[bool]int{true: 1, false: 0}[text == "true"]
		case types[key] == "INTEGER":
			n, err := strconv.Atoi(text)
			if err != nil {
				t.Fatalf("%s: %v", key, err)
			}
			values[key] = n
		case types[key] == "REAL":
			f, err := strconv.ParseFloat(text, 64)
			if err != nil {
				t.Fatalf("%s: %v", key, err)
			}
			values[key] = f
		case types[key] == "TEXT":
			values[key] = text
		default:
			t.Fatalf("no column for key %q", key)
		}
	}
	var cols, marks []string
	var args []any
	for col, v := range values {
		cols, marks, args = append(cols, col), append(marks, "?"), append(args, v)
	}
	res, err := db.Exec("INSERT INTO applications("+strings.Join(cols, ",")+") VALUES("+strings.Join(marks, ",")+")", args...)
	if err != nil {
		t.Fatal(err)
	}
	id, _ := res.LastInsertId()
	if len(log) == 0 {
		log = [][2]string{{"Lead", "2026-11-01T00:00:00Z"}}
	}
	for i, e := range log {
		if _, err := db.Exec("INSERT INTO status_history VALUES(?,?,?,?,0,NULL)", id, i+1, e[0], e[1]); err != nil {
			t.Fatal(err)
		}
	}
	return folder
}

// setColumn sets a column of the record in folder directly in the database.
func setColumn(t *testing.T, s *store.Store, folder, column string, value any) error {
	t.Helper()
	_, err := sqliteDB(t, s.Root()).Exec("UPDATE applications SET "+column+"=? WHERE folder=?", value, "jobs/SWE/"+filepath.Base(folder))
	return err
}

// wantMalformed sets a column to a value the database accepts but the store must read as a
// Malformed record, and checks a value the database refuses is refused.
func wantMalformed(t *testing.T, s *store.Store, name, column string, value any) {
	t.Helper()
	folder := writeLead(t, s, name, leadHead)
	if err := setColumn(t, s, folder, column, value); err != nil {
		t.Fatalf("%s=%v refused: %v", column, value, err)
	}
	if a := rescan(t, s, folder); a.Malformed == nil {
		t.Errorf("%s=%v read as valid", column, value)
	}
}

// wantRefused checks the database itself refuses a value no Application may hold.
func wantRefused(t *testing.T, s *store.Store, name, column string, value any) {
	t.Helper()
	folder := writeLead(t, s, name, leadHead)
	if err := setColumn(t, s, folder, column, value); err == nil {
		t.Errorf("%s=%v accepted", column, value)
	}
}

func rescan(t *testing.T, s *store.Store, folder string) store.Application {
	t.Helper()
	a, err := s.ScanFolder(folder)
	if err != nil || a == nil {
		t.Fatalf("rescan: %v", err)
	}
	return *a
}

const leadHead = "schema: 1\ntitle: Engineer\ncompany: Acme\ntrack: SWE\n"

func TestSweepKeysAreRead(t *testing.T) {
	t.Parallel()
	s := fixtureProfileStore(t)
	folder := writeLead(t, s, "swept", leadHead+"posted: 2026-11-01\nposted_label: \"14d ago\"\napplicants: 47\nsource: linkedin\n"+
		"filter_reason: expired\nfilter_note: \"posted 47 days ago; limit 30\"\nstatus_log:\n  - {status: Dismissed, at: 2026-11-02T00:00:00Z}\n")
	a := rescan(t, s, folder)
	if a.Malformed != nil {
		t.Fatal(a.Malformed)
	}
	if a.Posted != "2026-11-01" || a.PostedLabel != "14d ago" || a.Applicants == nil || *a.Applicants != 47 || a.Source != "linkedin" ||
		a.FilterReason != store.FilterExpired || a.FilterNote != "posted 47 days ago; limit 30" || a.FilterOverruled || !a.Filtered() {
		t.Fatalf("app = %+v", a)
	}
}

func TestBadSweepKeysAreMalformed(t *testing.T) {
	t.Parallel()
	s := fixtureProfileStore(t)
	wantMalformed(t, s, "bad-posted", "posted", "2026-13-01")
	wantMalformed(t, s, "bad-reason", "filter_reason", "vibes")
	// The database holds a count of 0 or more and a flag of 0 or 1, as whole numbers.
	wantRefused(t, s, "bad-count", "applicants", -1)
	wantRefused(t, s, "bad-text-count", "applicants", "many")
	wantRefused(t, s, "bad-flag", "filter_overruled", 2)
}

func TestRestoringARuleDismissalOverrulesItAndUndoPutsItBack(t *testing.T) {
	t.Parallel()
	s := fixtureProfileStore(t)
	folder := writeLead(t, s, "expired", leadHead+"filter_reason: expired # by the Sweep\nfilter_note: too old\nstatus_log:\n  - {status: Lead, at: 2026-11-01T00:00:00Z}\n  - {status: Dismissed, at: 2026-11-02T00:00:00Z}\n")
	if _, err := s.AppendStatus(folder, store.StatusLead, time.Date(2026, 11, 3, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	b, err := s.ReadText(folder, "meta.yml")
	if err != nil {
		t.Fatal(err)
	}
	want := "schema: 1\ntrack: \"SWE\"\ntitle: \"Engineer\"\ncompany: \"Acme\"\nfilter_overruled: \"true\"\nstatus_log:\n  - {status: Lead, at: 2026-11-01T00:00:00Z}\n  - {status: Dismissed, at: 2026-11-02T00:00:00Z}\n  - {status: Lead, at: 2026-11-03T00:00:00Z}\n"
	if string(b) != want {
		t.Fatalf("meta.yml =\n%s\nwant\n%s", b, want)
	}
	if a := rescan(t, s, folder); !a.FilterOverruled || a.FilterReason != "" || a.Filtered() {
		t.Fatalf("app = %+v", a)
	}
	if _, err := s.AppendStatus(folder, store.StatusDismissed, time.Date(2026, 11, 4, 0, 0, 0, 0, time.UTC)); err != nil {
		t.Fatal(err)
	}
	if err := s.SetFilter(folder, store.FilterExpired, "too old"); err != nil {
		t.Fatal(err)
	}
	if a := rescan(t, s, folder); a.FilterOverruled || a.FilterReason != store.FilterExpired || a.FilterNote != "too old" || !a.Filtered() {
		t.Fatalf("after undo app = %+v", a)
	}
}

func TestSetSearchRuleKeepsOtherRulesAndClears(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, `{"tracks":["SWE"],"search_rules":{"max_contract_months":6}}`)
	if err := s.SetSearchRule(store.RuleMaxPostingAge, "30"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSearchRule(store.RuleMaxApplicants, "linkedin 100, seek 50"); err != nil {
		t.Fatal(err)
	}
	if err := s.SetSearchRule(store.RuleAmbiguousLabels, "1mo ago = discard, 4w  ago = keep"); err != nil {
		t.Fatal(err)
	}
	ws, _ := s.Settings()
	r := ws.Rules
	if r.MaxPostingAgeDays != 30 || r.MaxContractMonths != 6 || r.ExpiryWarningDays != store.DefaultExpiryWarningDays ||
		!reflect.DeepEqual(r.MaxApplicants, map[string]int{"linkedin": 100, "seek": 50}) ||
		!reflect.DeepEqual(r.AmbiguousAgeLabels, map[string]string{"1mo ago": "discard", "4w ago": "keep"}) {
		t.Fatalf("rules = %+v", r)
	}
	if err := s.SetSearchRule(store.RuleMaxContract, ""); err != nil {
		t.Fatal(err)
	}
	if ws, _ = s.Settings(); ws.Rules.Set[store.RuleMaxContract] {
		t.Fatal("max_contract_months not cleared")
	}
	for key, bad := range map[string]string{store.RuleMaxPostingAge: "0", store.RuleExpiryWarning: "-1", store.RuleMaxApplicants: "linkedin", store.RuleAmbiguousLabels: "1mo = maybe"} {
		if err := s.SetSearchRule(key, bad); err == nil {
			t.Errorf("%s accepted %q", key, bad)
		}
	}
}

func TestSourcesLegacyObjectIsListedAndConvertedOnWrite(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, `{"sources":{"greenhouse":["a","b"],"lever":["c"]}}`)
	ws, _ := s.Settings()
	if len(ws.SourceList) != 2 || ws.Sources != 2 || ws.SourceList[0].Name != "greenhouse" || ws.SourceList[0].Type != store.SourceAPI ||
		!ws.SourceList[0].On() || ws.SourceList[0].AccessText() != store.AccessUnknown || len(ws.SourceList[0].Targets) != 2 {
		t.Fatalf("sources = %+v", ws.SourceList)
	}
	if err := s.SetSourceEnabled("lever", false); err != nil {
		t.Fatal(err)
	}
	if err := s.AddSource(store.Source{Name: "linkedin", Type: store.SourceBrowser, URL: "https://example.test", Access: "login wall"}); err != nil {
		t.Fatal(err)
	}
	ws, _ = s.Settings()
	if len(ws.SourceList) != 3 || ws.SourceList[1].On() || !reflect.DeepEqual(ws.SourceList[0].Targets, []string{"a", "b"}) || ws.SourceList[2].Access != "login wall" {
		t.Fatalf("sources = %+v", ws.SourceList)
	}
	for _, bad := range []store.Source{{Name: "linkedin", Type: store.SourceManual}, {Name: "x", Type: "rss"}, {Name: "y", Type: store.SourceAPI, Platform: "workday"}, {Type: store.SourceManual}} {
		if err := s.AddSource(bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	if err := s.RemoveSource("linkedin"); err != nil {
		t.Fatal(err)
	}
	if ws, _ = s.Settings(); len(ws.SourceList) != 2 {
		t.Fatalf("sources = %+v", ws.SourceList)
	}
}

// UpdateSource rewrites a Source's own fields in place, keeping its other keys and its
// place, and refuses what AddSource refuses.
func TestUpdateSourceKeepsOtherKeysAndPlace(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, `{"sources":[{"name":"gh","type":"api","platform":"greenhouse","targets":["a"],"enabled":false,"notes":"keep me"},{"name":"seek","type":"browser"}]}`)
	if err := s.UpdateSource("gh", store.Source{Name: "boards", Type: store.SourceBrowser, Platform: "greenhouse", Targets: []string{"a"}, URL: "https://example.test", Access: "works"}); err != nil {
		t.Fatal(err)
	}
	ws, _ := s.Settings()
	got := ws.SourceList[0]
	if len(ws.SourceList) != 2 || got.Name != "boards" || got.Type != store.SourceBrowser || got.Platform != "" || got.Targets != nil ||
		got.URL != "https://example.test" || got.Access != "works" || got.On() || got.Notes != "keep me" {
		t.Fatalf("sources = %+v", ws.SourceList)
	}
	for _, bad := range []store.Source{{Name: "SEEK", Type: store.SourceManual}, {Name: "boards", Type: "rss"}, {Name: "", Type: store.SourceManual}} {
		if err := s.UpdateSource("boards", bad); err == nil {
			t.Errorf("accepted %+v", bad)
		}
	}
	if err := s.UpdateSource("nope", store.Source{Name: "nope", Type: store.SourceManual}); err == nil {
		t.Error("updated a Source that is not listed")
	}
}

// A Source's own rules.max_posting_age_days is the limit for Leads from it, matched by
// name ignoring case and before any ":target", as adfacts.age_limit reads it; other
// Sources keep the global limit, and a value under 1 is refused when the Workspace is imported.
func TestSettingsReadsASourceAgeLimit(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, `{"tracks":["SWE"],"search_rules":{"max_posting_age_days":30},
		"sources":[{"name":"LinkedIn","type":"browser","rules":{"max_posting_age_days":20}},
		{"name":"seek","type":"browser"}]}`)
	ws, err := s.Settings()
	if err != nil || ws.Err != nil {
		t.Fatal(err, ws.Err)
	}
	for source, want := range map[string]int{"linkedin": 20, " LINKEDIN:jobs ": 20, "seek": 30, "greenhouse": 30, "": 30} {
		if got := ws.Rules.AgeLimit(source); got != want {
			t.Errorf("AgeLimit(%q) = %d, want %d", source, got, want)
		}
	}
}

func TestImportRefusesASourceAgeLimitUnderOne(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	writeWorkspaceJSON(t, root, `{"sources":[{"name":"seek","type":"browser","rules":{"max_posting_age_days":0}}]}`)
	if s, err := store.OpenWorkspace(root); err == nil {
		_ = s.Close()
		t.Fatal("imported a Source age limit of 0")
	}
}

// exclude_titles is typed as a comma list of words, set and cleared with empty text.
func TestSetSearchRuleExcludeTitles(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, `{"tracks":["SWE"]}`)
	if err := s.SetSearchRule(store.RuleExcludeTitles, "Lead,  Staff ,Principal"); err != nil {
		t.Fatal(err)
	}
	ws, _ := s.Settings()
	if !reflect.DeepEqual(ws.Rules.ExcludeTitles, []string{"Lead", "Staff", "Principal"}) || !ws.Rules.Set[store.RuleExcludeTitles] {
		t.Fatalf("rules = %+v", ws.Rules)
	}
	if err := s.SetSearchRule(store.RuleExcludeTitles, ""); err != nil {
		t.Fatal(err)
	}
	if ws, _ = s.Settings(); ws.Rules.Set[store.RuleExcludeTitles] {
		t.Fatal("exclude_titles not cleared")
	}
}

// One board's limit, or one vague age, changes without touching the others.
func TestSetApplicantCapAndAgeLabelKeepTheRest(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, `{"search_rules":{"max_applicants":{"LinkedIn":100,"seek":50},"ambiguous_age_labels":{"1mo ago":"keep"}}}`)
	if err := s.SetApplicantCap("linkedin", 150); err != nil {
		t.Fatal(err)
	}
	if err := s.SetAgeLabel(" 30+  days ago ", "discard"); err != nil {
		t.Fatal(err)
	}
	ws, _ := s.Settings()
	if got := ws.Rules.MaxApplicants; len(got) != 2 || got["linkedin"] != 150 || got["seek"] != 50 {
		t.Errorf("limits = %v", got)
	}
	if got := ws.Rules.AmbiguousAgeLabels; len(got) != 2 || got["30+ days ago"] != "discard" || got["1mo ago"] != "keep" {
		t.Errorf("ages = %v", got)
	}
	for _, err := range []error{s.SetApplicantCap("linkedin", 0), s.SetApplicantCap("seek", 0), s.SetAgeLabel("1mo ago", ""), s.SetAgeLabel("30+ days ago", "")} {
		if err != nil {
			t.Fatal(err)
		}
	}
	if ws, _ = s.Settings(); ws.Rules.Set["max_applicants"] || ws.Rules.Set["ambiguous_age_labels"] {
		t.Errorf("clearing the last one left %v", ws.Rules.Set)
	}
	if s.SetAgeLabel("", "keep") == nil || s.SetAgeLabel("1mo ago", "maybe") == nil {
		t.Error("a blank age or an unknown choice was accepted")
	}
}

// Every Search rule can be cleared with empty text, and a name that is no rule cannot.
func TestSetSearchRuleClearsEachRuleAndRefusesAnUnknownOne(t *testing.T) {
	t.Parallel()
	s := settingsStore(t, `{"tracks":["SWE"]}`)
	for _, key := range []string{store.RuleMaxPostingAge, store.RuleExpiryWarning, store.RuleAmbiguousLabels, store.RuleMaxApplicants, store.RuleMaxContract, store.RuleExcludeTitles} {
		if err := s.SetSearchRule(key, ""); err != nil {
			t.Errorf("clearing %s: %v", key, err)
		}
	}
	if err := s.SetSearchRule("bogus", ""); err == nil {
		t.Error("clearing a rule that does not exist was accepted")
	}
}
