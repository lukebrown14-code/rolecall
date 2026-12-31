package upgrade

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// What an upgrade makes of its own, and nothing else: copies of files, rows of an import and
// the first-open notice.

const (
	recoveryName = ".rolecall-original/"
	versionsName = ".versions/"
	// seenRecordsName is the note of the old record files as an upgrade found them.
	seenRecordsName = "changed-records.json"
)

// legacyNames are the parts of a Workspace from before the database that an import copies
// into the recovery folder. A name ending in a slash is a folder.
var legacyNames = []string{"workspace.json", "profile/", "jobs/", "cv/", "templates/", "brand.typ", ".gitignore"}

// emptyContent is the digest of a file with nothing in it.
var emptyContent = sum(nil)

// addedFiles is every file of now that an upgrade may not have added, and every one that it
// had to add and did not. It may add:
//
//   - to a Workspace from before the database, the database; .versions/ with one file per
//     Document version, named by its digest; and .rolecall-original/ with a copy of each file
//     it read, the same versions, and an empty lock;
//   - to a Workspace with a database and legacy records, an empty .rolecall-original/, and in one
//     without copies a note of what those records are now, by their SHA-256.
func addedFiles(original Original, now map[string]string) []string {
	want := map[string]string{}
	_, had := original.files[recoveryName]
	switch {
	case !original.HasDatabase():
		for name, content := range original.files {
			if slices.ContainsFunc(legacyNames, func(legacy string) bool {
				return name == legacy || strings.HasSuffix(legacy, "/") && strings.HasPrefix(name, legacy)
			}) {
				want[recoveryName+name] = content
			}
		}
		want[recoveryName] = ""
		for name, content := range now {
			rest, ok := strings.CutPrefix(name, versionsName)
			if name != versionsName && !ok {
				continue
			}
			if !strings.HasSuffix(name, "/") && path.Base(rest) == content {
				want[name], want[recoveryName+name] = content, content
			} else if strings.HasSuffix(name, "/") {
				want[name], want[recoveryName+name] = "", ""
			}
		}
		if now[recoveryName+lockName] == emptyContent {
			want[recoveryName+lockName] = emptyContent
		}
	case !had && hasLegacyRecords(original):
		want[recoveryName] = ""
		if note, ok := now[recoveryName+seenRecordsName]; ok {
			want[recoveryName+seenRecordsName] = note
		}
	}
	var found []string
	for _, name := range slices.Sorted(maps.Keys(want)) {
		if _, ok := original.files[name]; ok {
			continue // fileDifferences compares it
		}
		if got, ok := now[name]; !ok {
			found = append(found, "file "+name+": missing")
		} else if got != want[name] {
			found = append(found, "file "+name+": not the copy of the Owner's")
		}
	}
	// A file added beside the Owner's can change what is shown.
	for _, name := range slices.Sorted(maps.Keys(now)) {
		_, was := original.files[name]
		if _, ok := want[name]; !was && !ok && name != databaseName {
			found = append(found, "file "+name+": added")
		}
	}
	return found
}

// hasLegacyRecords is whether the Workspace holds what an import reads (SCHEMA.md).
func hasLegacyRecords(o Original) bool {
	for name := range o.files {
		if name == "workspace.json" || name == "profile/master-profile.md" || strings.HasPrefix(name, "jobs/") && path.Base(name) == "meta.yml" {
			return true
		}
	}
	return false
}

// imported is what an import of a Workspace from before the database may put in each table.
// "" is nothing at all. The facts check the values of the rows that are allowed.
var imported = map[string]string{
	"application_assessments":     "",
	"application_contacts":        "the contacts of each meta.yml",
	"application_event_revisions": "",
	"application_events":          "",
	"application_form_files":      "",
	"application_form_items":      "",
	"application_forms":           "",
	"application_sent_files":      "each file of each sent/ folder, under its Application, with its digest",
	"applications":                "one row per meta.yml, at revision 1, with a value only where it gives one",
	"browser_submissions":         "",
	"deleted_items":               "",
	"discovery_thresholds":        "",
	"document_versions":           "one version per Document, previous copy, PDF and attached file, none pending, a PDF naming its draft",
	"interview_answers":           "",
	"interview_preparation":       "",
	"onboarding":                  "one row with no resume and no draft",
	"paused_tracks":               "",
	"preferences":                 "each key of workspace.json, the first-open notice, and what the import added or left out",
	"profile_records":             "one per Profile file but form-answers.yml",
	"profile_sections":            "the Profile files",
	"profile_versions":            "one per Profile record",
	"resume_sources":              "",
	"role_aliases":                "the role catalogue of jobs/roles.json",
	"role_catalogue":              "the role catalogue of jobs/roles.json",
	"search_preferences":          "",
	"setting_items":               "the lists and objects of workspace.json",
	"skipped_ads":                 "",
	"status_history":              "each status_log entry",
	"target_roles":                "the role catalogue of jobs/roles.json",
	"track_positioning":           "",
	"tracks":                      "the tracks of workspace.json, then any an Application names, at revision 1",
}

// importedRows is every row of an imported database that imported does not allow, and every
// one that it requires and is not there.
func importedRows(original Original, root string) []string {
	_, tables, err := readRows(root)
	if err != nil {
		return []string{"records: " + err.Error()}
	}
	var found []string
	for _, name := range slices.Sorted(maps.Keys(tables)) {
		if imported[name] == "" && len(tables[name]) > 0 {
			found = append(found, fmt.Sprintf("table %s: the import made %d rows, and may make none", name, len(tables[name])))
		}
	}
	db, err := readOnly(root)
	if err != nil {
		return []string{"records: " + err.Error()}
	}
	defer func() { _ = db.Close() }()
	// exactly compares what one statement gives, as text, with what it must give.
	exactly := func(what, statement string, want []string) {
		rows, err := query(db, statement)
		if err != nil {
			found = append(found, "records: "+err.Error())
			return
		}
		var got []string
		for _, row := range rows {
			values := make([]any, len(row))
			for i, value := range row {
				values[i] = fmt.Sprint(value)
			}
			got = append(got, entry(values...))
		}
		slices.Sort(got)
		slices.Sort(want)
		for _, line := range got {
			if i, ok := slices.BinarySearch(want, line); ok {
				want = slices.Delete(want, i, i+1)
			} else {
				found = append(found, "table "+what+": the import made "+line)
			}
		}
		for _, line := range want {
			found = append(found, "table "+what+": the import did not make "+line)
		}
	}

	exactly("onboarding", "SELECT id,revision,pending IS NULL,draft FROM onboarding", []string{entry("1", "0", "1", "")})

	preferences := []string{}
	if data, err := os.ReadFile(filepath.Join(root, ".rolecall-original", "workspace.json")); err == nil {
		var keys map[string]json.RawMessage
		if err := json.Unmarshal(data, &keys); err != nil {
			found = append(found, "records: "+err.Error())
		}
		for key := range keys {
			preferences = append(preferences, entry(key))
		}
	}
	// An added Track needs the setting that lists them, which workspace.json may not have had.
	if original.facts["importnote/tracks"] != "" && !slices.Contains(preferences, entry("tracks")) {
		preferences = append(preferences, entry("tracks"))
	}
	notice, _, err := noticeKey(root)
	if err != nil {
		found = append(found, "records: "+err.Error())
	}
	if notice != "" {
		preferences = append(preferences, entry(notice))
	}
	// exactly takes apart the list it is given.
	listsTracks := slices.Contains(preferences, entry("tracks"))
	exactly("preferences", "SELECT name FROM preferences", preferences)
	if listsTracks {
		// The tracks table holds the names; the setting that lists them holds none.
		exactly("preferences", "SELECT value FROM preferences WHERE name='tracks'", []string{entry("[]")})
	}

	var sent, versions, records []string
	for name, content := range original.files {
		parts := strings.Split(name, "/")
		if len(parts) > 4 && parts[0] == "jobs" && parts[3] == "sent" && !strings.HasSuffix(name, "/") {
			sent = append(sent, entry(strings.Join(parts[:3], "/"), name, content))
		}
		if rest, ok := strings.CutPrefix(name, "profile/"); ok && strings.HasSuffix(rest, ".md") {
			records = append(records, entry("document", rest))
		}
	}
	for name, history := range original.facts {
		rel, ok := strings.CutPrefix(name, "history/")
		if !ok {
			continue
		}
		parts := strings.SplitN(rel, "/", 4)
		for line := range strings.Lines(history) {
			var values []string
			if err := json.Unmarshal([]byte(line), &values); err != nil {
				found = append(found, "records: "+err.Error())
				continue
			}
			versions = append(versions, entry(strings.Join(parts[:3], "/"), parts[3], values[len(values)-1]))
		}
	}
	exactly("application_sent_files", "SELECT a.folder,f.path,lower(hex(f.digest)) FROM application_sent_files f LEFT JOIN applications a ON a.id=f.application_id", sent)
	exactly("document_versions", "SELECT a.folder,v.name,lower(hex(v.digest)) FROM document_versions v LEFT JOIN applications a ON a.id=v.application_id", versions)
	exactly("applications", "SELECT DISTINCT revision FROM applications", []string{entry("1")})
	exactly("tracks", "SELECT DISTINCT revision FROM tracks", []string{entry("1")})
	exactly("document_versions", "SELECT DISTINCT pending FROM document_versions", []string{entry("0")})
	var written []string
	for folder, columns := range original.written {
		for _, column := range columns {
			written = append(written, entry(folder, column))
		}
	}
	var statements []string
	for _, column := range Compared["applications"].Columns {
		if !slices.Contains(strings.Fields("id folder track_id revision"), column) {
			statements = append(statements, "SELECT folder,'"+column+"' FROM applications WHERE "+column+" IS NOT NULL")
		}
	}
	exactly("applications", strings.Join(statements, " UNION ALL "), written)
	found = append(found, draftProblems(original, db)...)
	positionProblems(original, root, exactly)
	exactly("profile_records", "SELECT kind,document FROM profile_records", slices.Clone(records))
	exactly("profile_versions", "SELECT r.kind,r.document FROM profile_versions p JOIN profile_records r ON r.id=p.record", slices.Clone(records))
	documents := []string{}
	for name := range original.files {
		if rest, ok := strings.CutPrefix(name, "profile/"); ok && !strings.HasSuffix(name, "/") {
			documents = append(documents, entry(rest))
		}
	}
	exactly("profile_sections", "SELECT DISTINCT document FROM profile_sections", documents)
	return found
}

// draftProblems is each imported version that names the wrong draft, which decides whether a
// PDF still counts as built from the text there is. A built PDF names the draft beside it, and
// an attached PDF too, or nothing that can match when the draft is newer. No other version
// names one.
func draftProblems(original Original, db *sql.DB) []string {
	rows, err := query(db, "SELECT a.folder,v.name,CASE WHEN v.source IS NULL THEN 'none' ELSE lower(hex(v.source)) END,coalesce(v.attachment_name,'') "+
		"FROM document_versions v JOIN applications a ON a.id=v.application_id")
	if err != nil {
		return []string{"records: " + err.Error()}
	}
	var found []string
	for _, row := range rows {
		folder, name, source := fmt.Sprint(row[0]), fmt.Sprint(row[1]), fmt.Sprint(row[2])
		draft := ""
		switch {
		case strings.HasPrefix(name, "attached/"):
			if strings.EqualFold(path.Ext(fmt.Sprint(row[3])), ".pdf") {
				draft = strings.TrimSuffix(path.Base(name), ".pdf") + ".md"
			}
		case strings.HasPrefix(name, "out/") && strings.Contains(name, "Resume"):
			draft = "resume.md"
		case strings.HasPrefix(name, "out/") && strings.Contains(name, "Cover Letter"):
			draft = "cover-letter.md"
		}
		want, has := original.files[folder+"/"+draft]
		if draft == "" || !has {
			want = "none"
		}
		// An attached PDF older than its draft names an empty one, which matches no text.
		if strings.HasPrefix(name, "attached/") && draft != "" && original.draftNewer[folder+"/"+strings.TrimSuffix(draft, ".md")] {
			want = ""
		}
		if source != want {
			found = append(found, "table document_versions: "+folder+"/"+name+" names the wrong draft")
		}
	}
	return found
}

// openedByV1 is the application_id of a database this build has opened, "Rlc0" in ASCII, to
// which the number of the notice's preference is added (SCHEMA.md, the first-open record).
const openedByV1 = 0x526C6330

// noticeKey is the name of the preference the database's mark says holds the first-open
// notice, and the mark's number, which is 0 when it says none.
func noticeKey(root string) (string, int64, error) {
	db, err := readOnly(root)
	if err != nil {
		return "", 0, err
	}
	defer func() { _ = db.Close() }()
	var id int64
	if err := db.QueryRow("PRAGMA application_id").Scan(&id); err != nil {
		return "", 0, err
	}
	switch number := id - openedByV1; {
	case number == 1:
		return "first_open_backup", number, nil
	case number > 1 && number <= 0xFF-openedByV1&0xFF:
		return "first_open_backup-" + strconv.FormatInt(number, 10), number, nil
	}
	return "", 0, nil
}

// noticeProblems is what is wrong with the first-open notice of the Workspace at root: the
// database must be marked, the mark's preference must say where the backup is and nothing
// else, it must be the backup the caller restores, and it must hold every file of original
// as it was.
func noticeProblems(original Original, root, restored string) []string {
	key, _, err := noticeKey(root)
	if err != nil {
		return []string{"first-open notice: " + err.Error()}
	}
	if key == "" {
		return []string{"first-open notice: the database's application_id names none"}
	}
	db, err := readOnly(root)
	if err != nil {
		return []string{"first-open notice: " + err.Error()}
	}
	defer func() { _ = db.Close() }()
	var value string
	if err := db.QueryRow("SELECT value FROM preferences WHERE name=?", key).Scan(&value); err != nil {
		return []string{"first-open notice: no preference " + key + ": " + err.Error()}
	}
	var record map[string]any
	if err := json.Unmarshal([]byte(value), &record); err != nil {
		return []string{"first-open notice: " + err.Error()}
	}
	backup, _ := record["backup"].(string)
	noted, hasNotes := record["import"]
	if wrong := noteProblem(original.facts, noted); wrong != "" {
		return []string{"first-open notice: " + wrong}
	}
	fields := 1
	if hasNotes {
		fields++
	}
	if len(record) != fields || !strings.Contains(filepath.Base(backup), "-backup-") {
		return []string{"first-open notice: it says more, or less, than where the backup is: " + value}
	}
	held, err := readFiles(backup)
	if err != nil {
		return []string{"first-open notice: no backup where it says: " + err.Error()}
	}
	if !sameFolder(backup, restored) {
		return []string{"first-open notice: it names " + backup + ", not the backup that is restored"}
	}
	var found []string
	for _, name := range []string{"rolecall-backup.sha256", "rolecall-backup-files.txt"} {
		if _, ok := held[name]; !ok {
			found = append(found, "first-open notice: the backup has no "+name)
		}
	}
	for _, name := range slices.Sorted(maps.Keys(original.files)) {
		if got, ok := held[name]; !ok || got != original.files[name] {
			found = append(found, "first-open notice: the backup it names does not hold "+name+" as it was")
		}
	}
	return found
}
