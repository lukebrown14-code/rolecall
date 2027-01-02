package upgrade_test

import (
	dbsql "database/sql"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
	"github.com/lukebrown14-code/rolecall/internal/testenv"
	"github.com/lukebrown14-code/rolecall/internal/testenv/upgrade"
)

// damaged is a copy of the upgraded Workspace for one damage to be done to.
func damaged(t *testing.T, u upgraded) string {
	t.Helper()
	root := filepath.Join(t.TempDir(), "damaged")
	copyFolder(t, u.root, root)
	return root
}

// requireNamed fails unless a difference holds every one of want.
func requireNamed(t *testing.T, differences []string, want ...string) {
	t.Helper()
	for _, d := range differences {
		if !slices.ContainsFunc(want, func(w string) bool { return !strings.Contains(d, w) }) {
			return
		}
	}
	t.Errorf("no difference names %q in:\n%s", want, strings.Join(differences, "\n"))
}

// write runs statements on the Workspace's database as no release would: with its guards off.
func write(t testing.TB, root string, statements ...string) {
	t.Helper()
	db, err := dbsql.Open("sqlite", store.DatabaseURL(filepath.ToSlash(filepath.Join(root, "rolecall.sqlite")), "mode=rw"))
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = db.Close() }()
	db.SetMaxOpenConns(1)
	for _, statement := range append([]string{
		"PRAGMA ignore_check_constraints=ON", "DROP TRIGGER IF EXISTS immutable_update", "DROP TRIGGER IF EXISTS immutable_delete",
	}, statements...) {
		result, err := db.Exec(statement)
		if err != nil {
			t.Fatalf("%s: %v", statement, err)
		}
		if !strings.HasPrefix(statement, "PRAGMA") && !strings.HasPrefix(statement, "DROP") && !strings.HasPrefix(statement, "ALTER") &&
			!strings.HasPrefix(statement, "CREATE") {
			if n, err := result.RowsAffected(); err != nil || n == 0 {
				t.Fatalf("%s changed no row", statement)
			}
		}
	}
}

// alterations is one change to a value in each table.
var alterations = map[string]string{
	"application_assessments":     "gaps='altered'",
	"application_contacts":        "name='altered'",
	"application_event_revisions": "notes='altered'",
	"application_events":          "application_id=application_id+1",
	"application_form_files":      "digest=zeroblob(32)",
	"application_form_items":      "answer='altered'",
	"application_forms":           "filled_at='altered'",
	"application_sent_files":      "digest=zeroblob(32)",
	"applications":                "title='altered'",
	"browser_submissions":         "state='verify'",
	"deleted_items":               "snapshot=x'00'",
	"discovery_thresholds":        "minimum_fit='Low'",
	"document_versions":           "reason='altered'",
	"interview_answers":           "topic='outcome'",
	"interview_preparation":       "practice='[]'",
	"onboarding":                  "draft='altered'",
	"paused_tracks":               "track_id=track_id+1000",
	"preferences":                 `value='"altered"'`,
	"profile_records":             "kind='private'",
	"profile_sections":            "content='altered'",
	"profile_versions":            "content='altered'",
	"resume_sources":              "name='altered'",
	"role_aliases":                "title='altered'",
	"role_catalogue":              `metadata='{"version":2}'`,
	"search_preferences":          `value='"altered"'`,
	"setting_items":               `value='"altered"'`,
	"skipped_ads":                 "reason='altered'",
	"status_history":              "at='2001-01-01T00:00:00Z'",
	"target_roles":                `attributes=json_set(attributes,'$.evidence','altered')`,
	"track_positioning":           "tone='altered'",
	"tracks":                      "name='altered'",
}

// shownAs is what this build no longer shows once a table has lost its row. The other tables
// hold nothing an Owner reads by itself, so only the rows tell.
var shownAs = map[string]string{
	"application_assessments":     "assessment/",
	"application_contacts":        "/contacts",
	"application_event_revisions": "event/",
	"application_form_files":      "form/",
	"application_form_items":      "form/",
	"application_forms":           "form/",
	"deleted_items":               "deleted/",
	"discovery_thresholds":        "preference/",
	"document_versions":           "history/",
	"interview_preparation":       "preparation/",
	"paused_tracks":               "paused/",
	"profile_sections":            "profile/",
	"profile_versions":            "profile",
	"role_aliases":                "roles",
	"search_preferences":          "preference/",
	"setting_items":               "setting/",
	"status_history":              "/statuses",
	"track_positioning":           "positioning/",
}

// oneRow picks the row to damage: the first, but for the tables where only some will do.
func oneRow(table string) string {
	where := map[string]string{
		"preferences":      "name='blockers'",
		"profile_records":  "kind='evidence'",
		"profile_versions": "content IS NOT NULL",
		"setting_items":    "preference='sources'",
		"applications":     "filter_reason IS NULL AND title='Reliability Engineer'",
	}[table]
	if where == "" {
		where = "1"
	}
	first := "min"
	// A Status history with a gap is not read at all, so its last entry is the one damaged.
	if table == "status_history" {
		first = "max"
	}
	return "rowid=(SELECT " + first + "(rowid) FROM " + table + " WHERE " + where + ")"
}

// Every table of the full database loses a row, has one altered and, for a list an Owner
// reads in order, gains one. The tables that began with v0.12 have rows only in its Workspace.
func TestComparisonNamesADamagedRecord(t *testing.T) {
	t.Parallel()
	u := upgradedOnce(t, fullDatabase)
	if got, want := slices.Sorted(maps.Keys(alterations)), slices.Sorted(maps.Keys(upgrade.Compared)); !slices.Equal(got, want) {
		t.Fatalf("damage is done to %v, want every compared table: %v", got, want)
	}
	for _, table := range slices.Sorted(maps.Keys(upgrade.Compared)) {
		u := u
		if strings.HasPrefix(table, "application_form") {
			u = upgradedOnce(t, fullLast)
		}
		t.Run(table+" removed", func(t *testing.T) {
			t.Parallel()
			root := damaged(t, u)
			write(t, root, "DELETE FROM "+table+" WHERE "+oneRow(table))
			differences := upgrade.Differences(u.original, root, u.upgrade)
			requireNamed(t, differences, "table "+table+" [", "row removed")
			if fact := shownAs[table]; fact != "" {
				requireNamed(t, differences, "V1 ", fact)
			}
		})
		t.Run(table+" altered", func(t *testing.T) {
			t.Parallel()
			root := damaged(t, u)
			write(t, root, "UPDATE "+table+" SET "+alterations[table]+" WHERE "+oneRow(table))
			requireNamed(t, upgrade.Differences(u.original, root, u.upgrade), "table "+table+" [")
		})
	}
	for name, damage := range map[string]struct {
		statement, want string
	}{
		"a Status added":    {"INSERT INTO status_history VALUES(1,99,'Offer','2030-01-01T00:00:00Z',0,NULL)", "table status_history [application_id=int64 1 seq=int64 99]: row added"},
		"a second notice":   {`INSERT INTO preferences VALUES('first_open_backup-9','{}')`, `row added`},
		"a column dropped":  {"ALTER TABLE onboarding DROP COLUMN draft", "table onboarding [id=int64 1] draft"},
		"the version moved": {"PRAGMA user_version=2", "schema version 2, was 3"},
		"a form added":      {"INSERT INTO application_forms VALUES(1,1,'https://jobs.example.test','2030-01-01T00:00:00Z','')", "table application_forms: added"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := damaged(t, u)
			write(t, root, damage.statement)
			requireNamed(t, upgrade.Differences(u.original, root, u.upgrade), damage.want)
		})
	}
}

// A Workspace from before the database has no rows to compare with, so what this build shows
// is compared with its files. Each kind of record in those files is damaged.
func TestComparisonNamesADamagedRecordOfFiles(t *testing.T) {
	t.Parallel()
	u := upgradedOnce(t, fullFiles)
	const first = "(SELECT id FROM applications WHERE company='Fernleaf Mills')"
	for name, damage := range map[string]struct {
		statement string
		want      string
	}{
		"Application altered":      {"UPDATE applications SET title='altered' WHERE id=" + first, "/title"},
		"pay removed":              {"UPDATE applications SET pay_max=NULL WHERE id=" + first, "/pay_max"},
		"salary answer altered":    {"UPDATE applications SET salary_stated_as='altered' WHERE id=" + first, "/salary_stated_as"},
		"date altered":             {"UPDATE applications SET followed_up='2001-01-01' WHERE id=" + first, "/followed_up"},
		"next step removed":        {"UPDATE applications SET next_at=NULL,next_what=NULL WHERE id=" + first, "/next_step"},
		"filter note altered":      {"UPDATE applications SET filter_note='altered' WHERE filter_note IS NOT NULL", "/filter_note"},
		"Status removed":           {"DELETE FROM status_history WHERE seq=4 AND application_id=" + first, "/statuses"},
		"Status altered":           {"UPDATE status_history SET approx=0 WHERE approx=1", "/statuses"},
		"contact removed":          {"DELETE FROM application_contacts WHERE position=1", "/contacts"},
		"contact altered":          {"UPDATE application_contacts SET email='altered' WHERE position=0 AND application_id=" + first, "/contacts"},
		"version removed":          {"DELETE FROM document_versions WHERE name='resume.md' AND reason='Imported previous copy'", "history/"},
		"Track altered":            {"UPDATE tracks SET name='altered' WHERE name='Lubrication'", "tracks"},
		"Profile section removed":  {"DELETE FROM profile_sections WHERE heading='Education'", "profile/master-profile.md"},
		"Contact field altered":    {"UPDATE profile_sections SET content=replace(content,'alex.quinn@','altered.alex@')", "contact/Email"},
		"form answer altered":      {"UPDATE profile_sections SET content=replace(content,'Brisbane','Cairns') WHERE document='form-answers.yml'", "profile/form-answers.yml"},
		"Profile history altered":  {"UPDATE profile_versions SET content='altered' WHERE id=1", "profileversion/"},
		"search setting removed":   {"DELETE FROM setting_items WHERE preference='search_rules' AND position=0", "setting/search_rules"},
		"Source altered":           {`UPDATE setting_items SET value='{"name":"altered","type":"manual"}' WHERE preference='sources' AND position=0`, "setting/sources"},
		"gate removed":             {"DELETE FROM preferences WHERE name='letterWordCap'", "setting/letterWordCap"},
		"role removed":             {"DELETE FROM role_aliases WHERE position=1", "roles"},
		"role evidence altered":    {`UPDATE target_roles SET attributes=json_set(attributes,'$.gaps','altered')`, "roles"},
		"catalogue Source removed": {`UPDATE role_catalogue SET metadata='{"version":1}'`, "roles"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := damaged(t, u)
			write(t, root, damage.statement)
			requireNamed(t, upgrade.Differences(u.original, root, u.upgrade), "V1 ", damage.want)
		})
	}
}

// Each kind of file an Owner may have, by a path that finds one in the full database's
// Workspace.
var fileKinds = map[string]string{
	"job ad":                 "jobs/*/fernleaf*/jd.md",
	"notes":                  "jobs/*/fernleaf*/notes.md",
	"resume":                 "jobs/*/fernleaf*/resume.md",
	"cover letter":           "jobs/*/fernleaf*/cover-letter.md",
	"fit":                    "jobs/*/fernleaf*/fit.md",
	"gaps":                   "jobs/*/fernleaf*/gaps.md",
	"follow-up":              "jobs/*/fernleaf*/follow-up.md",
	"interview prep":         "jobs/*/fernleaf*/prep.md",
	"form answers for a job": "jobs/*/fernleaf*/answers.md",
	"built PDF":              "jobs/*/fernleaf*/out/*Resume*.pdf",
	"attached file":          "jobs/*/fernleaf*/attached/cover-letter/*",
	"attached resume":        "jobs/*/fernleaf*/attached/resume/*",
	"Resume Template":        "templates/resume.typ",
	"Cover letter Template":  "templates/cover-letter.typ",
	"sent text":              "jobs/*/fernleaf*/sent/resume.md",
	"sent PDF":               "jobs/*/fernleaf*/sent/out/*Resume*.pdf",
	"sent attachment":        "jobs/*/fernleaf*/sent/attached/cover-letter/*",
	"sent manifest":          "jobs/*/fernleaf*/sent/manifest.yml",
	"prepared submission":    "jobs/*/coolibah*/.submission-*/out/*.pdf",
	"version":                ".versions/*/*",
	"CV":                     "cv/general.md",
	"CV PDF":                 "cv/out/general/*.pdf",
	"attached CV":            "cv/attached/*",
	"resume brought in":      "resume-sources/*",
	"Template":               "templates/brand.typ",
	"Sweep report":           "jobs/sweep-candidates.md",
	"manual search":          "jobs/manual-sweeps/*.json",
	"feedback note":          ".rolecall-feedback.md",
	"activity log":           ".rolecall-activity.log",
	"Git ignore":             ".gitignore",
	"the Owner's own file":   "*scan.txt",
	"the Owner's own folder": "certificates/*.pdf",
}

func TestComparisonNamesADamagedFile(t *testing.T) {
	t.Parallel()
	u := upgradedOnce(t, fullDatabase)
	for kind, pattern := range fileKinds {
		found, err := filepath.Glob(filepath.Join(u.root, filepath.FromSlash(pattern)))
		if err != nil || len(found) == 0 {
			t.Fatalf("%s: no file matches %s: %v", kind, pattern, err)
		}
		rel, err := filepath.Rel(u.root, found[0])
		if err != nil {
			t.Fatal(err)
		}
		name := filepath.ToSlash(rel)
		for how, damage := range map[string]func(string) error{
			"removed": os.Remove,
			"altered": func(path string) error {
				data, err := os.ReadFile(path)
				if err != nil {
					return err
				}
				// The same size, so that only the bytes tell.
				data[len(data)/2] ^= 1
				return os.WriteFile(path, data, 0o600)
			},
		} {
			t.Run(kind+" "+how, func(t *testing.T) {
				t.Parallel()
				root := damaged(t, u)
				if err := damage(filepath.Join(root, rel)); err != nil {
					t.Fatal(err)
				}
				word := map[string]string{"removed": "removed", "altered": "changed"}[how]
				requireNamed(t, upgrade.Differences(u.original, root, u.upgrade), "file "+name+": "+word)
			})
		}
	}
}

func TestComparisonNamesANewTableOrColumn(t *testing.T) {
	t.Parallel()
	root := damaged(t, upgradedOnce(t, fullDatabase))
	write(t, root, "CREATE TABLE later (id INTEGER)", "ALTER TABLE applications ADD COLUMN later TEXT",
		"ALTER TABLE tracks ADD COLUMN shouted TEXT GENERATED ALWAYS AS (upper(name))")
	problems := upgrade.SchemaProblems(t, root)
	for _, column := range []string{"later.id", "applications.later", "tracks.shouted"} {
		requireNamed(t, problems, column+" is neither compared nor left out")
	}
}

// A restored backup is compared without opening it, so that comparison has to name damage too.
func TestComparisonNamesADamagedRestore(t *testing.T) {
	t.Parallel()
	original := upgrade.Read(t, collected()[fullDatabase](t))
	root := collected()[fullDatabase](t)
	nothing(t, "an untouched copy", upgrade.Unopened(t, original, root))
	write(t, root, "UPDATE applications SET title='altered' WHERE "+oneRow("applications"))
	if err := os.Remove(filepath.Join(root, "cv", "general.md")); err != nil {
		t.Fatal(err)
	}
	differences := upgrade.Unopened(t, original, root)
	requireNamed(t, differences, "table applications [")
	requireNamed(t, differences, "file cv/general.md")
	requireNamed(t, differences, "V1 fact cv/general/body")
}

// A dropped old line is named by what the screens read, apart from the file that changed, as
// is a Track or a folder the Owner is no longer told of (#636).
func TestComparisonNamesADroppedOldLine(t *testing.T) {
	t.Parallel()
	u := upgradedOnce(t, allOldDetails)
	for folder, lines := range testenv.OldLines(testenv.OldDetailCases...) {
		for _, line := range lines {
			if strings.TrimSpace(line) == "" {
				continue
			}
			t.Run(path.Base(folder)+" "+line, func(t *testing.T) {
				t.Parallel()
				root := damaged(t, u)
				meta := filepath.Join(root, filepath.FromSlash(folder), "meta.yml")
				data, err := os.ReadFile(meta)
				if err != nil {
					t.Fatal(err)
				}
				dropped := strings.Replace(string(data), line+"\n", "", 1)
				if dropped == string(data) {
					t.Fatalf("no line %q", line)
				}
				if err := os.WriteFile(meta, []byte(dropped), 0o600); err != nil {
					t.Fatal(err)
				}
				requireNamed(t, upgrade.Differences(u.original, root, u.upgrade), "V1 ", "olddetails/"+folder)
			})
		}
	}
	t.Run("the setting that lists the Tracks holds a name", func(t *testing.T) {
		t.Parallel()
		root := damaged(t, u)
		write(t, root, `UPDATE preferences SET value='["Nope"]' WHERE name='tracks'`)
		requireNamed(t, upgrade.Differences(u.original, root, u.upgrade), "table preferences")
	})
	// The notice's record of the import must say exactly what the old files did.
	for name, change := range map[string]string{
		"nothing of what the import did": "json_remove(value,'$.import')",
		"a folder left out":              "json_remove(value,'$.import.folders[0]')",
		"a file with old lines":          "json_remove(value,'$.import.files[0]')",
		"a Track added":                  "json_remove(value,'$.import.tracks[0]')",
		"a folder twice":                 "json_insert(value,'$.import.folders[#]',json_extract(value,'$.import.folders[0]'))",
		"a field nobody knows":           "json_set(value,'$.import.extra',1)",
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			root := damaged(t, u)
			write(t, root, "UPDATE preferences SET value="+change+" WHERE name='first_open_backup'")
			requireNamed(t, upgrade.Differences(u.original, root, u.upgrade), "first-open notice")
		})
	}
}
