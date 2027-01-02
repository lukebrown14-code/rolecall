package upgrade

import (
	"database/sql"
	"fmt"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// Table is how one table's rows are compared.
type Table struct {
	// Key names a row, so that a difference says which one.
	Key []string
	// Columns are the columns compared, the key's included.
	Columns []string
}

// Compared is every table and column compared, row by row and value by value. Tables is
// checked against the database this build makes, so a schema change that adds a table or a
// column fails a test until it is listed here or in LeftOut.
var Compared = map[string]Table{
	"application_assessments":     table("application_id", "application_id fit_level fit_evidence transferable_skills gaps uncertainty predicted_interest interest_reasoning owner_interest"),
	"application_contacts":        table("application_id position", "application_id position name role email url"),
	"application_event_revisions": table("event_id revision", "event_id revision kind title at place contacts notes deadline outcome next_step"),
	"application_events":          table("id", "id application_id"),
	"application_form_files":      table("application_id document", "application_id document name digest"),
	"application_form_items":      table("application_id position", "application_id position kind text answer_key sensitive answer blank ticked not_kept needs_answer"),
	"application_forms":           table("application_id", "application_id revision url filled_at blocked"),
	"application_sent_files":      table("path", "application_id path digest"),
	"applications": table("id", "id folder track_id revision title company url aggregator_url closes fit posted posted_label applicants source "+
		"filter_reason filter_note filter_overruled followed_up close_reason resume_only cover_letter_requirement location work_arrangement "+
		"recruiter employment_type term_months extension sponsorship pay_min pay_max pay_unit currency closes_unclear jd_completeness added_by "+
		"search_query listing listing_checked salary_expected salary_basis salary_stated_as next_at next_what offer_pay"),
	"browser_submissions":   table("application_id", "application_id attempt revision state resume letter manifest"),
	"deleted_items":         table("id", "id kind name snapshot actor deleted_at"),
	"discovery_thresholds":  table("track_id", "track_id minimum_fit minimum_interest revision"),
	"document_versions":     table("id", "id application_id name digest actor reason recorded attachment_name source pending"),
	"interview_answers":     table("topic", "topic"),
	"interview_preparation": table("id", "id event_id event_revision saved_at practice employer_questions"),
	"onboarding":            table("id", "id revision pending draft"),
	"paused_tracks":         table("track_id", "track_id"),
	"preferences":           table("name", "name value"),
	"profile_records":       table("id", "id kind document"),
	"profile_sections":      table("document position", "document position heading content"),
	"profile_versions":      table("id", "id record content source actor application reason created"),
	"resume_sources":        table("id", "id name path"),
	"role_aliases":          table("role_id position", "role_id position title"),
	"role_catalogue":        table("id", "id metadata"),
	"search_preferences":    table("track_id category", "track_id category value revision"),
	"setting_items":         table("preference position", "preference position name value"),
	"skipped_ads":           table("track_id ad_key", "track_id ad_key reason "+strings.Join(skipDetails, " ")),
	"status_history":        table("application_id seq", "application_id seq status at approx corrects"),
	"target_roles":          table("id", "id track_id position attributes legacy_id"),
	"track_positioning":     table("track_id", "track_id emphasis tone restrictions revision"),
	"tracks":                table("id", "id name position revision"),
}

// skipDetailsVersion is the schema version that gave skipped_ads its details, skipDetails.
const skipDetailsVersion = 4

// formsVersion is the schema version that added formTables.
const formsVersion = 5

// offerVersion is the schema version that added offerColumns, and the one this build makes.
const offerVersion = 6

// offerColumns are the columns of version 6, by table.
var offerColumns = map[string]string{"applications": "offer_pay", "status_history": "corrects"}

var formTables = []string{"application_form_files", "application_form_items", "application_forms"}

var skipDetails = strings.Fields("title company url skipped_on preferences_revision")

// LeftOut is every table, or "table.column", that is not compared, and why.
var LeftOut = map[string]string{
	"sqlite_sequence": "SQLite's own count of the ids document_versions has used; nothing an Owner typed",
}

func table(key, columns string) Table {
	return Table{Key: strings.Fields(key), Columns: strings.Fields(columns)}
}

// Intended is every change an upgrade makes on purpose, and why. The comparison allows these
// and nothing else.
var Intended = []struct{ Change, Why string }{
	{"schema version 2, 3, 4 or 5 becomes 6", "the upgrade ladder (ADR-0018)"},
	{"the empty table deleted_items is added to a version 2 database", "version 3 keeps what an MCP client deletes (ADR-0023)"},
	{"skipped_ads gains title, company, url, skipped_on and preferences_revision, each empty", "version 4 keeps what a Skipped ad was; an older release kept only its digest and the reason"},
	{"the empty tables application_forms, application_form_items and application_form_files are added to a database before version 5", "version 5 keeps a record of each browser form (ADR-0027)"},
	{"applications gains offer_pay and status_history gains corrects, each empty", "version 6 keeps the pay an employer offered and marks a Status recorded by mistake"},
	{"the database's application_id is set", "it records that this version has opened the Workspace (ADR-0025)"},
	{"one first_open_backup preference is added, numbered by the application_id", "it tells the Owner where the backup before the upgrade is"},
	{"rolecall.sqlite, .rolecall-original/ and .versions/ are added to a Workspace from before the database", "the import makes the database and keeps a copy of the records it read; no file of the Owner's is changed"},
	{".rolecall-original/ is added to a Workspace with a database, legacy records and no such folder", "it marks the records as imported, so that losing the database does not import stale ones. changed-records.json in it notes those records as they are, to tell the Owner of a later change"},
	{"restoring a backup sets an AI guardrail stored as allow to ask", "an old choice cannot return quietly (SCHEMA.md, ai_guardrails)"},
	{"an import adds a Track an Application names and workspace.json does not list", "v0.7.4 showed such an Application; the first-open notice names the Track"},
	{"an import leaves out a folder under jobs/ with no meta.yml and no sent files", "it is no Application (SCHEMA.md); its files stay, and the first-open notice names it unless it is hidden or reserved"},
	{"the first_open_backup preference of an import also says what it added, left out and did not use", "it tells the Owner which, by file"},
	{"a followed_up that is not a date is imported as unset", "it reads as unset (SCHEMA.md); its line stays in meta.yml and is shown with the other old details"},
}

// row is a row's values by column, each written with its type, so that NULL, an empty text
// and zero differ.
type row map[string]string

func readOnly(root string) (*sql.DB, error) {
	return sql.Open("sqlite", store.DatabaseURL(filepath.ToSlash(filepath.Join(root, databaseName)), "mode=ro"))
}

// readRows is the database's version and every row of every table that is not left out.
func readRows(root string) (int, map[string]map[string]row, error) {
	db, err := readOnly(root)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = db.Close() }()
	var version int
	if err := db.QueryRow("PRAGMA user_version").Scan(&version); err != nil {
		return 0, nil, err
	}
	names, err := query(db, "SELECT name FROM sqlite_schema WHERE type='table'")
	if err != nil {
		return 0, nil, err
	}
	tables := map[string]map[string]row{}
	for _, record := range names {
		name := record[0].(string)
		if _, ok := LeftOut[name]; ok {
			continue
		}
		rows, err := tableRows(db, name)
		if err != nil {
			return 0, nil, fmt.Errorf("%s: %w", name, err)
		}
		tables[name] = rows
	}
	return version, tables, nil
}

func tableRows(db *sql.DB, name string) (map[string]row, error) {
	spec := Compared[name]
	result, err := db.Query(`SELECT * FROM "` + name + `"`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = result.Close() }()
	columns, err := result.Columns()
	if err != nil {
		return nil, err
	}
	rows := map[string]row{}
	for result.Next() {
		values, err := scan(result, len(columns))
		if err != nil {
			return nil, err
		}
		found := row{}
		for i, column := range columns {
			if _, ok := LeftOut[name+"."+column]; !ok {
				found[column] = typed(values[i])
			}
		}
		key := make([]string, len(spec.Key))
		for i, column := range spec.Key {
			key[i] = column + "=" + found[column]
		}
		id := strings.Join(key, " ")
		if _, ok := rows[id]; ok || len(key) == 0 {
			// A table that is not listed, or a key that does not tell rows apart.
			id = fmt.Sprint(found)
		}
		rows[id] = found
	}
	return rows, result.Err()
}

func typed(value any) string {
	switch v := value.(type) {
	case nil:
		return "NULL"
	case []byte:
		return fmt.Sprintf("blob %x", v)
	case string:
		return fmt.Sprintf("%q", v)
	}
	return fmt.Sprintf("%T %v", value, value)
}

func scan(rows *sql.Rows, n int) ([]any, error) {
	values, targets := make([]any, n), make([]any, n)
	for i := range values {
		targets[i] = &values[i]
	}
	return values, rows.Scan(targets...)
}

func query(db *sql.DB, statement string, args ...any) ([][]any, error) {
	result, err := db.Query(statement, args...)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", statement, err)
	}
	defer func() { _ = result.Close() }()
	columns, err := result.Columns()
	if err != nil {
		return nil, err
	}
	var found [][]any
	for result.Next() {
		values, err := scan(result, len(columns))
		if err != nil {
			return nil, err
		}
		found = append(found, values)
	}
	return found, result.Err()
}

func rowDifferences(original Original, root string) []string {
	version, now, err := readRows(root)
	if err != nil {
		return []string{"records: " + err.Error()}
	}
	notice, _, err := noticeKey(root)
	if err != nil {
		return []string{"records: " + err.Error()}
	}
	var found []string
	if ladder := original.version >= 2 && original.version < offerVersion && version == offerVersion; version != original.version && !ladder {
		found = append(found, fmt.Sprintf("records: schema version %d, was %d", version, original.version))
	}
	for _, name := range slices.Sorted(maps.Keys(original.rows)) {
		if _, ok := now[name]; !ok {
			found = append(found, "table "+name+": removed")
		}
	}
	for _, name := range slices.Sorted(maps.Keys(now)) {
		was, existed := original.rows[name]
		step := name == "deleted_items" && original.version == 2 || original.version < formsVersion && slices.Contains(formTables, name)
		if !existed && (!step || len(now[name]) != 0) {
			found = append(found, "table "+name+": added")
		}
		for _, id := range slices.Sorted(maps.Keys(was)) {
			got, ok := now[name][id]
			if !ok {
				found = append(found, fmt.Sprintf("table %s [%s]: row removed", name, id))
				continue
			}
			for _, column := range slices.Sorted(maps.Keys(merged(was[id], got))) {
				_, had := was[id][column]
				added := name == "skipped_ads" && original.version < skipDetailsVersion && slices.Contains(skipDetails, column) ||
					original.version < offerVersion && offerColumns[name] == column
				if added && !had && (got[column] == typed("") || got[column] == typed(nil)) {
					continue
				}
				if got[column] != was[id][column] {
					found = append(found, fmt.Sprintf("table %s [%s] %s: %s, was %s", name, id, column, shortened(got[column], was[id][column]), shortened(was[id][column], got[column])))
				}
			}
		}
		for _, id := range slices.Sorted(maps.Keys(now[name])) {
			if _, ok := was[id]; ok {
				continue
			}
			// noticeProblems checks what this one says.
			if name == "preferences" && now[name][id]["name"] == strconv.Quote(notice) {
				continue
			}
			found = append(found, fmt.Sprintf("table %s [%s]: row added", name, id))
		}
	}
	return found
}

func merged[M ~map[string]string](a, b M) M {
	all := maps.Clone(a)
	maps.Copy(all, b)
	return all
}

// SchemaProblems is what the lists above miss or name wrongly for the database at root: each
// table and column it has must be in Compared or LeftOut, and each one listed must be there.
func SchemaProblems(t testing.TB, root string) []string {
	t.Helper()
	db, err := readOnly(root)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	// table_xinfo, unlike table_info, also gives generated and hidden columns.
	found, err := query(db, "SELECT s.name,c.name FROM sqlite_schema s JOIN pragma_table_xinfo(s.name) c WHERE s.type IN ('table','view')")
	if err != nil {
		t.Fatal(err)
	}
	has := map[string]bool{}
	var problems []string
	for _, record := range found {
		name, column := record[0].(string), record[1].(string)
		has[name], has[name+"."+column] = true, true
		if _, ok := LeftOut[name]; ok {
			continue
		}
		if _, ok := LeftOut[name+"."+column]; !ok && !slices.Contains(Compared[name].Columns, column) {
			problems = append(problems, name+"."+column+" is neither compared nor left out")
		}
	}
	for name, spec := range Compared {
		for _, column := range spec.Columns {
			if !has[name+"."+column] {
				problems = append(problems, name+"."+column+" is listed as compared, and is not in the database")
			}
		}
	}
	for name := range LeftOut {
		if !has[name] {
			problems = append(problems, name+" is listed as left out, and is not in the database")
		}
	}
	slices.Sort(problems)
	return problems
}
