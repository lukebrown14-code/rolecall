package store

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	_ "modernc.org/sqlite"
)

const trackSchema = `CREATE TABLE IF NOT EXISTS tracks (id INTEGER PRIMARY KEY, name TEXT NOT NULL UNIQUE CHECK(trim(name) <> ''), position INTEGER NOT NULL UNIQUE CHECK(position >= 0), revision INTEGER NOT NULL DEFAULT 1 CHECK(revision >= 1)) STRICT;`

const coverLetterRequirementColumn = `cover_letter_requirement TEXT CHECK(cover_letter_requirement IN ('required','requested','omitted','unclear'))`

const applicationSchema = trackSchema + `
CREATE TABLE applications (
 id INTEGER PRIMARY KEY, folder TEXT NOT NULL UNIQUE,
 track_id INTEGER NOT NULL REFERENCES tracks(id),
 revision INTEGER NOT NULL DEFAULT 1 CHECK(revision>=1),
 title TEXT NOT NULL CHECK(trim(title)<>''), company TEXT NOT NULL CHECK(trim(company)<>''),
 url TEXT, aggregator_url TEXT, closes TEXT, fit TEXT, posted TEXT, posted_label TEXT,
 applicants INTEGER CHECK(applicants>=0), source TEXT, filter_reason TEXT, filter_note TEXT,
 filter_overruled INTEGER CHECK(filter_overruled IN (0,1)), followed_up TEXT, close_reason TEXT,
 resume_only INTEGER CHECK(resume_only IN (0,1)),
 ` + coverLetterRequirementColumn + `, location TEXT, work_arrangement TEXT,
 recruiter TEXT, employment_type TEXT, term_months INTEGER CHECK(term_months>0),
 extension TEXT, sponsorship TEXT, pay_min REAL, pay_max REAL, pay_unit TEXT, currency TEXT,
 closes_unclear INTEGER CHECK(closes_unclear IN (0,1)), jd_completeness TEXT, added_by TEXT,
 search_query TEXT, listing TEXT, listing_checked TEXT, salary_expected REAL,
 salary_basis TEXT, salary_stated_as TEXT, next_at TEXT, next_what TEXT
) STRICT;
CREATE TABLE application_sent_files (
 application_id INTEGER NOT NULL REFERENCES applications(id),
 path TEXT PRIMARY KEY, digest BLOB NOT NULL CHECK(length(digest)=32)
) STRICT;
CREATE TABLE application_contacts (
 application_id INTEGER NOT NULL REFERENCES applications(id),
 position INTEGER NOT NULL CHECK(position>=0), name TEXT NOT NULL, role TEXT NOT NULL,
 email TEXT NOT NULL, url TEXT NOT NULL, PRIMARY KEY(application_id,position)
) STRICT;
` + applicationHistorySchema + applicationEventSchema + interviewPreparationSchema + assessmentSchema + documentSchema + submissionSchema + formRecordSchema + offerSchema

// Only these fixed identifiers enter SQL. The existing edit operations work on
// a transient schema 1 projection, never on the retired metadata file.
var applicationColumns = strings.Fields(`title company url aggregator_url closes fit posted posted_label
 applicants source filter_reason filter_note filter_overruled followed_up close_reason resume_only cover_letter_requirement
 location work_arrangement recruiter employment_type term_months extension sponsorship pay_min pay_max
 pay_unit currency closes_unclear jd_completeness added_by search_query listing listing_checked
 salary_expected salary_basis salary_stated_as offer_pay`)

// applicationHistorySchema is the append-only Status history: triggers refuse an update or
// delete of an entry. offerSchema adds its last column, here and to an upgraded database alike.
const applicationHistorySchema = `CREATE TABLE status_history (
 application_id INTEGER NOT NULL REFERENCES applications(id),
 seq INTEGER NOT NULL CHECK(seq>=1),
 status TEXT NOT NULL CHECK(status IN ('Lead','Shortlisted','Draft','Applied','Interviewing','Offer','Accepted','Rejected','Withdrawn','Dismissed')),
 at TEXT NOT NULL CHECK(length(at)>=10),
 approx INTEGER NOT NULL CHECK(approx IN (0,1)),
 PRIMARY KEY(application_id,seq)
) STRICT;
CREATE TRIGGER immutable_update BEFORE UPDATE ON status_history BEGIN SELECT RAISE(ABORT,'immutable history'); END;
CREATE TRIGGER immutable_delete BEFORE DELETE ON status_history BEGIN SELECT RAISE(ABORT,'immutable history'); END;
`

// offerSchema is the step to version 6: the pay an employer offered, and the Status that an entry
// of the history corrects.
const offerSchema = `ALTER TABLE applications ADD COLUMN offer_pay REAL CHECK(offer_pay>0);
ALTER TABLE status_history ADD COLUMN corrects TEXT CHECK(corrects IN ('Lead','Shortlisted','Draft','Applied','Interviewing','Offer','Accepted','Rejected','Withdrawn','Dismissed'));
`

// rollbackJournal is the option that a connection which writes the database has.
const rollbackJournal = "&_pragma=journal_mode(TRUNCATE)"

func workspaceDB(root string) (*sql.DB, error) {
	return openWorkspaceDB(root, rollbackJournal)
}

// createDatabaseFile makes an empty, private rolecall.sqlite in root for an import to fill,
// unless one is there already, as after an import that stopped part way. openWorkspaceDB
// refuses a database that is not a file, so one is made first.
func createDatabaseFile(root string) error {
	file, err := os.OpenFile(filepath.Join(root, databaseName), os.O_CREATE|os.O_EXCL|os.O_WRONLY, privateFileMode)
	if errors.Is(err, os.ErrExist) {
		return nil
	}
	if err != nil {
		return err
	}
	return file.Close()
}

// openWorkspaceDB accepts extra connection options, each starting with &.
func openWorkspaceDB(root, options string) (*sql.DB, error) {
	address, err := workspaceDBAddress(root, options)
	if err != nil {
		return nil, err
	}
	return sql.Open("sqlite", address)
}

func workspaceDBAddress(root, options string) (string, error) {
	path, err := Absolute(filepath.Join(root, databaseName))
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("expected regular rolecall.sqlite")
	}
	// EXTRA syncs the directory after SQLite removes a rollback journal.
	query := "mode=rw&_pragma=foreign_keys(1)&_pragma=recursive_triggers(1)"
	if !strings.Contains(options, "busy_timeout") { // of two, the driver may take either
		query += "&_pragma=busy_timeout(5000)"
	}
	query += options + "&_pragma=synchronous(EXTRA)"
	if runtime.GOOS == "darwin" {
		query += "&_pragma=fullfsync(ON)"
	}
	return DatabaseURL(filepath.ToSlash(path), query), nil
}

// finishStagedDatabase removes only an empty journal after the last connection closes.
func finishStagedDatabase(root string) error {
	path := filepath.Join(root, databaseName+"-journal")
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() != 0 {
		return fmt.Errorf("unfinished staged database has a nonempty or irregular journal at %s", path)
	}
	return os.Remove(path)
}

// DatabaseURL is the SQLite address of the file at an absolute, slash-separated path. A
// Windows path starts with its drive letter, which without a slash before it would be read
// as the name of a server.
func DatabaseURL(path, query string) string {
	if !strings.HasPrefix(path, "/") {
		path = "/" + path
	}
	u := url.URL{Scheme: "file", Path: path, RawQuery: query}
	return u.String()
}

// MigrateApplications imports the caller's disposable Workspace copy once.
// All tables, Tracks and verified records commit together.
func MigrateApplications(root string) error { return migrateApplications(root, nil, nil) }

// migrateApplications is MigrateApplications writing Document versions through files and
// telling report, when not nil, how many Applications are imported.
func migrateApplications(root string, files FileSystem, report func(ImportProgress)) error {
	s, err := openFolder(root, files)
	if err != nil {
		return err
	}
	return s.exclusively(func(s *Store) error {
		if err := s.unlinked(filepath.Join(root, legacyWorkspaceFile)); err != nil {
			return err
		}
		if err := createDatabaseFile(root); err != nil {
			return err
		}
		db, err := workspaceDB(root)
		if err != nil {
			return err
		}
		defer func() { _ = db.Close() }()
		tx, err := db.Begin()
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()
		if _, err = tx.Exec(applicationSchema); err != nil {
			return err
		}
		tracks, err := s.Tracks()
		if err != nil {
			return err
		}
		added, err := s.unlistedTracks(tracks)
		if err != nil {
			return err
		}
		tracks = append(tracks, added...)
		for pos, name := range tracks {
			if _, err = tx.Exec("INSERT INTO tracks(name,position) VALUES(?,?) ON CONFLICT(name) DO NOTHING", name, pos); err != nil {
				return err
			}
			var actual int
			if err = tx.QueryRow("SELECT position FROM tracks WHERE name=?", name).Scan(&actual); err != nil {
				return err
			}
			if actual != pos {
				return errors.New("Workspace Track order changed during migration")
			}
		}
		var count int
		if err = tx.QueryRow("SELECT count(*) FROM tracks").Scan(&count); err != nil {
			return err
		}
		if count != len(tracks) {
			return errors.New("tracks disagree with workspace.json")
		}
		if err = s.importFolders(tx, report, importNotes{Tracks: added}); err != nil {
			return err
		}
		return tx.Commit()
	})
}

func (s *Store) importFolders(tx *sql.Tx, report func(ImportProgress), notes importNotes) error {
	dirs, err := s.legacyFolders()
	if err != nil {
		return err
	}
	for i, dir := range dirs {
		if report != nil {
			report(ImportProgress{Step: ImportApplications, Done: i, Total: len(dirs)})
		}
		if err = s.importFolder(tx, dir, &notes); err != nil {
			return stopImport(filepath.Join(dir, metaFile), err)
		}
	}
	if report != nil {
		report(ImportProgress{Step: ImportApplications, Done: len(dirs), Total: len(dirs)})
	}
	return notes.write(tx)
}

// importFolder imports the record of the Application folder dir. A folder without one is
// left out and noted, unless it has sent files: then its record was most likely lost.
func (s *Store) importFolder(tx *sql.Tx, dir string, notes *importNotes) error {
	data, err := readRegular(filepath.Join(dir, metaFile))
	switch {
	case errors.Is(err, os.ErrNotExist):
		entries, err := os.ReadDir(dir)
		if err != nil {
			return err
		}
		for _, entry := range entries {
			// A sent copy is a folder. A file in the place of sent/ may be damage, so it stops too.
			name := entry.Name()
			if name == sentDir || entry.IsDir() && (isSentFolder(name) || strings.HasPrefix(name, submissionPrefix)) {
				return &advised{err: errors.New("this Application's record is missing"), do: "Put it back, or move the folder out of jobs/"}
			}
		}
		if !hiddenOrReserved(filepath.Base(filepath.Dir(dir)), filepath.Base(dir)) {
			notes.Folders = append(notes.Folders, s.relativePath(dir))
		}
		return nil
	case err != nil:
		return &advised{err: err, do: "Replace it with an ordinary file that can be read"}
	}
	if len(oldDetails(data)) != 0 {
		notes.Files = append(notes.Files, s.relativePath(filepath.Join(dir, metaFile)))
	}
	return s.insertApplication(tx, dir, data)
}

// legacyFolders lists the Application folders under jobs/ an import reads, refusing links.
func (s *Store) legacyFolders() ([]string, error) {
	jobs := filepath.Join(s.root, "jobs")
	if err := s.unlinked(jobs); err != nil {
		return nil, err
	}
	tracks, err := os.ReadDir(jobs)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var dirs []string
	for _, track := range tracks {
		if track.Name() == ManualSweepsDir {
			continue
		}
		if track.Type()&os.ModeSymlink != 0 {
			return nil, stopImport(filepath.Join(jobs, track.Name()), &advised{err: errors.New("linked Track"), do: fixLink})
		}
		if !track.IsDir() {
			continue
		}
		folders, err := os.ReadDir(filepath.Join(jobs, track.Name()))
		if err != nil {
			return nil, err
		}
		for _, folder := range folders {
			dir := filepath.Join(jobs, track.Name(), folder.Name())
			if folder.Type()&os.ModeSymlink != 0 {
				return nil, stopImport(dir, &advised{err: errors.New("linked Application"), do: fixLink})
			}
			if !folder.IsDir() {
				continue
			}
			if strings.ContainsAny(track.Name()+folder.Name(), `\`) {
				return nil, stopImport(dir, &advised{err: errors.New("invalid Application identity"), do: "Rename the folder to take the backslash out"})
			}
			dirs = append(dirs, dir)
		}
	}
	return dirs, nil
}

// upgradeApplicationTx adds what a pre-ladder Application store may lack. Each part looks
// for its own change first, since such a store can have any of them.
func (s *Store) upgradeApplicationTx(tx *sql.Tx) error {
	var historySQL string
	if err := tx.QueryRow("SELECT sql FROM sqlite_schema WHERE name='status_history'").Scan(&historySQL); err != nil {
		return err
	}
	if !strings.Contains(historySQL, "Shortlisted") {
		// SQLite cannot widen a CHECK in place. Copy every sequence and
		// recreate both append-only guards in the same transaction.
		_, err := tx.Exec(`ALTER TABLE status_history RENAME TO previous_history;
DROP TRIGGER immutable_update;
DROP TRIGGER immutable_delete;` + applicationHistorySchema + `
INSERT INTO status_history SELECT * FROM previous_history;
DROP TABLE previous_history;`)
		if err != nil {
			return err
		}
	}
	var hasRequirement bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('applications') WHERE name=?)", KeyCoverLetterRequirement).Scan(&hasRequirement); err != nil {
		return err
	}
	if !hasRequirement {
		// NULL retains the legacy resume_only choice.
		if _, err := tx.Exec("ALTER TABLE applications ADD COLUMN " + coverLetterRequirementColumn); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(applicationEventSchema + interviewPreparationSchema + assessmentSchema + submissionSchema); err != nil {
		return err
	}
	return s.upgradeDocuments(tx)
}

type applicationRecordRow struct {
	id, revision, trackRevision int64
	app                         Application
	row                         *applicationColumnsRow
}

func (s *Store) applicationRow(folder string) (applicationRecordRow, error) {
	if err := s.unlinked(folder); err != nil {
		return applicationRecordRow{}, err
	}
	tx, err := s.db.Begin()
	if err != nil {
		return applicationRecordRow{}, err
	}
	defer func() { _ = tx.Rollback() }()
	row, err := s.loadApplication(tx, folder)
	if err == nil {
		row.app.Revision = row.revisionText()
	}
	return row, err
}

func (r applicationRecordRow) revisionText() string {
	return fmt.Sprintf("%d.%d.%d", r.id, r.revision, r.trackRevision)
}

// applicationSelect reads a record's columns with its Track, assessment and submission
// state. Each joined table holds at most one row per Application.
var applicationSelect = "SELECT a.id,a.folder,a.revision,t.revision,t.name,next_at,next_what," + strings.Join(applicationColumns, ",") + `,
	COALESCE(aa.fit_level,''),COALESCE(aa.fit_evidence,''),COALESCE(aa.transferable_skills,''),
	COALESCE(aa.gaps,''),COALESCE(aa.uncertainty,''),COALESCE(aa.predicted_interest,''),
	COALESCE(aa.interest_reasoning,''),COALESCE(aa.owner_interest,''),COALESCE(bs.state,'')
	FROM applications a JOIN tracks t ON t.id=a.track_id
	LEFT JOIN browser_submissions bs ON bs.application_id=a.id
	LEFT JOIN application_assessments aa ON aa.application_id=a.id`

// applicationColumnsRow is one record as SQLite holds it, before it is checked.
type applicationColumnsRow struct {
	id, revision, trackRevision int64
	folder, track               string
	at, what                    sql.NullString
	values                      []any // in applicationColumns order; nil for NULL
	assessment                  RoleAssessment
	ownerInterest               Rating
	submission                  string
	contacts                    []Contact
	history                     []StatusEntry
	// broken is why status_history does not form a log, or nil.
	broken error
}

// applicationScanCols is the column count of applicationSelect: 7 leading fields,
// len(applicationColumns) scalar columns, and 9 joined assessment/submission columns.
const applicationScanFixedCols = 16

var applicationScanCols = applicationScanFixedCols + len(applicationColumns)

func scanApplicationColumns(rows interface{ Scan(...any) error }) (applicationColumnsRow, error) {
	return scanApplicationColumnsInto(rows, make([]any, 0, applicationScanCols))
}

func scanApplicationColumnsInto(rows interface{ Scan(...any) error }, dst []any) (applicationColumnsRow, error) {
	r := applicationColumnsRow{values: make([]any, len(applicationColumns))}
	dst = append(dst[:0], &r.id, &r.folder, &r.revision, &r.trackRevision, &r.track, &r.at, &r.what)
	for i := range r.values {
		dst = append(dst, &r.values[i])
	}
	dst = append(dst, &r.assessment.Fit, &r.assessment.FitEvidence, &r.assessment.TransferableSkills,
		&r.assessment.Gaps, &r.assessment.Uncertainty, &r.assessment.PredictedInterest, &r.assessment.InterestReasoning,
		&r.ownerInterest, &r.submission)
	return r, rows.Scan(dst...)
}

// addHistory appends one status_history row, which must continue the log.
func (r *applicationColumnsRow) addHistory(seq int, e StatusEntry) {
	if r.broken != nil {
		return
	}
	if seq != len(r.history)+1 {
		r.broken = fmt.Errorf("incomplete %w", errBrokenHistory)
		return
	}
	r.history = append(r.history, e)
}

// columnText is a column as its meta.yml scalar reads.
func columnText(key string, v any) string {
	if applicationFlag(key) {
		return strconv.FormatBool(v == int64(1))
	}
	if f, ok := v.(float64); ok {
		return strconv.FormatFloat(f, 'f', -1, 64)
	}
	return projectedText(fmt.Sprint(v))
}

// projectedText is s as it reads back from the quoted scalar quoteScalar writes: each
// byte that is not UTF-8 becomes U+FFFD.
func projectedText(s string) string {
	if utf8.ValidString(s) {
		return s
	}
	var out strings.Builder
	for _, r := range s {
		out.WriteRune(r)
	}
	return out.String()
}

// lines is the record as schema 1 meta.yml text. The line-based edits and the Owner's raw
// edit view work on it; reads use application.
func (r *applicationColumnsRow) lines() []string {
	lines := []string{"schema: 1", "track: " + quoteScalar(r.track)}
	for i, v := range r.values {
		if v != nil {
			lines = append(lines, applicationColumns[i]+": "+quoteScalar(columnText(applicationColumns[i], v)))
		}
	}
	if r.at.Valid {
		lines = append(lines, "next_step: "+flowEntry("at", r.at.String, "what", r.what.String))
	}
	for i, c := range r.contacts {
		if i == 0 {
			lines = append(lines, "contacts:")
		}
		lines = append(lines, "  - "+flowEntry("name", c.Name, "role", c.Role, "email", c.Email, "url", c.URL))
	}
	lines = append(lines, "status_log:")
	for _, e := range r.history {
		line := "  - {status: " + e.Status + ", at: " + e.At
		if e.Approx {
			line += ", approx: true"
		}
		if e.Corrects != "" {
			line += ", corrects: " + e.Corrects
		}
		lines = append(lines, line+"}")
	}
	return lines
}

// application checks the row by the rules meta.yml text is read by and maps it straight to
// an Application. A row those rules refuse is Malformed with the reason its text
// projection would give, naming the folder since the Owner cannot open the text.
func (r *applicationColumnsRow) application(folder string) Application {
	if r.broken != nil {
		// A history the record cannot be read from is one bad record, not a store failure.
		return Application{Folder: folder, Schema: 1, Status: StatusLead, Malformed: &ParseError{Path: folder, Reason: r.broken}}
	}
	a, err := r.typed(folder)
	if err != nil {
		a.Malformed = &ParseError{Path: folder, Reason: err}
	}
	a.SubmissionState = r.submission
	a.Assessment, a.OwnerInterest = r.assessment, r.ownerInterest
	return a
}

// typed maps the row to an Application by meta.yml's checks, in the order its text
// projection would meet them: track, the scalar columns, next_step, contacts, the Status
// history, then the keys a record must have. The error is the first check that fails,
// with the reason the text reader gives, and the Application as read up to it.
func (r *applicationColumnsRow) typed(folder string) (Application, error) {
	a := Application{Folder: folder, Schema: 1, Status: StatusLead}
	if err := a.readField(keyTrack, projectedText(r.track)); err != nil {
		return a, err
	}
	requirement := false
	for i, v := range r.values {
		if v == nil {
			continue
		}
		key := applicationColumns[i]
		if err := a.readField(key, columnText(key, v)); err != nil {
			return a, err
		}
		requirement = requirement || key == KeyCoverLetterRequirement
	}
	if r.at.Valid {
		if !ValidNextStepAt(r.at.String) {
			return a, errNextStepAt
		}
		a.NextStep = &NextStep{At: r.at.String, What: DisplayText(projectedText(r.what.String))}
	}
	for _, c := range r.contacts {
		c = Contact{Name: DisplayText(projectedText(c.Name)), Role: DisplayText(projectedText(c.Role)),
			Email: DisplayText(projectedText(c.Email)), URL: DisplayText(projectedText(c.URL))}
		if c.Empty() {
			return a, errEmptyContact
		}
		a.Contacts = append(a.Contacts, c)
	}
	for _, e := range r.history {
		if !validStatus(e.Status) || e.Corrects != "" && !validStatus(e.Corrects) {
			return a, errUnknownStatus
		}
		if !validTimestamp(e.At) {
			return a, errStatusTimestamp
		}
		a.appendHistory(e)
	}
	if requirement {
		a.ResumeOnly = a.CoverLetterRequirement == LetterOmitted
	}
	for _, key := range []string{keyTitle, keyCompany} {
		if r.values[slices.Index(applicationColumns, key)] == nil {
			return a, fmt.Errorf("missing %s", key)
		}
	}
	return a, nil
}

func (s *Store) loadApplication(tx *sql.Tx, folder string) (applicationRecordRow, error) {
	var r applicationRecordRow
	row, err := scanApplicationColumns(tx.QueryRow(applicationSelect+" WHERE a.folder=?", s.relativePath(folder)))
	if errors.Is(err, sql.ErrNoRows) {
		return r, os.ErrNotExist
	}
	if err != nil {
		return r, err
	}
	r.id, r.revision, r.trackRevision = row.id, row.revision, row.trackRevision
	if err = row.loadChildren(tx); err != nil {
		return r, err
	}
	r.app, r.row = row.application(folder), &row
	return r, r.app.Malformed
}

// metadata is the record as meta.yml text, for the Owner's raw edit view.
func (r applicationRecordRow) metadata() []byte {
	return []byte(strings.Join(r.row.lines(), "\n") + "\n")
}

// errBrokenHistory marks a record whose status_history rows do not form a log.
var errBrokenHistory = errors.New("Status history")

// errLostHistory marks a record with submitted files and no Status history. Read as a Lead,
// it would look as if nothing had been sent.
var errLostHistory = fmt.Errorf("missing %w, but the Application has submitted files in sent/", errBrokenHistory)

const contactsSelect = "SELECT application_id,name,role,email,url FROM application_contacts"
const historySelect = "SELECT application_id,seq,status,at,approx,COALESCE(corrects,'') FROM status_history"

func (r *applicationColumnsRow) loadChildren(tx *sql.Tx) error {
	if err := loadChildren(tx, " WHERE application_id=?", []any{r.id}, func(int64) *applicationColumnsRow { return r }); err != nil {
		return err
	}
	return r.checkNoHistory(tx)
}

// checkNoHistory marks a record with submitted files and no Status history as broken. A
// browser submission still open has no indexed files, so it is not one of these.
func (r *applicationColumnsRow) checkNoHistory(tx *sql.Tx) error {
	if r.broken != nil || len(r.history) != 0 {
		return nil
	}
	var sent bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM application_sent_files WHERE application_id=?)", r.id).Scan(&sent); err != nil {
		return err
	}
	if sent {
		r.broken = errLostHistory
	}
	return nil
}

// loadChildren reads the contacts and Status history of the rows find returns, in order.
func loadChildren(tx *sql.Tx, where string, args []any, find func(int64) *applicationColumnsRow) error {
	rows, err := tx.Query(contactsSelect+where+" ORDER BY application_id,position", args...)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var c Contact
		if err = rows.Scan(&id, &c.Name, &c.Role, &c.Email, &c.URL); err != nil {
			return err
		}
		if r := find(id); r != nil {
			r.contacts = append(r.contacts, c)
		}
	}
	if err = rows.Err(); err != nil {
		return err
	}
	history, err := tx.Query(historySelect+where+" ORDER BY application_id,seq", args...)
	if err != nil {
		return err
	}
	defer func() { _ = history.Close() }()
	for history.Next() {
		var id int64
		var seq int
		var e StatusEntry
		if err = history.Scan(&id, &seq, &e.Status, &e.At, &e.Approx, &e.Corrects); err != nil {
			return err
		}
		if r := find(id); r != nil {
			r.addHistory(seq, e)
		}
	}
	return history.Err()
}

func applicationFlag(key string) bool {
	return key == keyClosesUnclear || key == keyFilterOverruled || key == "resume_only"
}

func applicationValues(a Application, lines []string) ([]any, error) {
	args := make([]any, len(applicationColumns))
	for n, line := range lines {
		if raw, ok := strings.CutPrefix(line, "  - "); ok && !entryPattern.MatchString(line) {
			if err := checkFlowFields(raw, "name", "role", "email", "url"); err != nil {
				return nil, &advised{err: err, line: n + 1, do: fixNested}
			}
		}
		if blank(line) || strings.HasPrefix(line, "#") || strings.HasPrefix(line, " ") {
			continue
		}
		key, raw, _ := strings.Cut(line, ":")
		if !usedKey(key) {
			continue
		}
		switch key {
		case formSchemaKey, keyTrack, keyContacts, keyLegacyContact, keyStatusLog:
			continue
		case keyNextStep:
			if !blank(raw) {
				if err := checkFlowFields(raw, "at", "what"); err != nil {
					return nil, &advised{err: err, line: n + 1, do: fixNested}
				}
			}
			continue
		}
		i := slices.Index(applicationColumns, key)
		v, err := scalar(raw)
		if err != nil {
			return nil, err
		}
		if v == "" {
			continue
		}
		if key == keyFollowedUp && a.FollowedUp == "" {
			continue // not a date: it reads as unset, and OldDetails shows the line
		}
		if applicationFlag(key) {
			args[i] = v == "true"
		} else {
			args[i] = v
		}
	}
	at, what := a.NextStep.columns()
	return append(args, at, what, a.Track), nil
}

// insertApplication imports the record meta.yml text holds, and checks that it reads back
// from SQLite as the text does.
func (s *Store) insertApplication(tx *sql.Tx, folder string, data []byte) error {
	row, want, err := rowFromText(folder, data)
	if err != nil {
		return err
	}
	var listed bool
	if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM tracks WHERE name=?)", want.Track).Scan(&listed); err != nil {
		return err
	}
	// unlistedTracks added every Track the record may name.
	if !listed {
		return &advised{err: errors.New("its Track is not listed in workspace.json"),
			do: fmt.Sprintf("Add it to \"tracks\" in %s, or change the track: line", filepath.Join(s.root, legacyWorkspaceFile))}
	}
	got, err := s.insertRow(tx, folder, row)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(got, want) {
		return errors.New("Application verification failed")
	}
	if len(want.StatusLog) != 0 {
		return nil
	}
	// The sent files are indexed only now, so read the record again with them.
	_, err = s.loadApplication(tx, folder)
	if errors.Is(err, errBrokenHistory) {
		return &advised{err: errLostHistory, do: fixHistory}
	}
	return err
}

// insertRow adds row as folder's record, with its contacts, Status history, Documents and
// sent files, and returns what it reads as. The record must read back from SQLite as it
// was given.
func (s *Store) insertRow(tx *sql.Tx, folder string, row *applicationColumnsRow) (Application, error) {
	a, err := row.written(folder)
	if err != nil {
		return a, err
	}
	at, what := a.NextStep.columns()
	args := append(slices.Clone(row.values), at, what, a.Track, s.relativePath(folder))
	// Every argument but the last two takes a plain placeholder: the Track name feeds the
	// track_id subquery and the folder takes the closing one.
	const trackAndFolder = 2
	res, err := tx.Exec("INSERT INTO applications("+strings.Join(applicationColumns, ",")+",next_at,next_what,track_id,folder) VALUES("+strings.Repeat("?,", len(args)-trackAndFolder)+"(SELECT id FROM tracks WHERE name=?),?)", args...)
	if err != nil {
		return a, fmt.Errorf("import Track: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return a, err
	}
	if err = saveChildren(tx, id, a, 0); err != nil {
		return a, err
	}
	got, err := s.loadApplication(tx, folder)
	if err != nil {
		return a, err
	}
	if !reflect.DeepEqual(got.app, a) {
		return a, errors.New("Application verification failed")
	}
	if err = s.importDocuments(tx, folder, id); err != nil {
		return a, err
	}
	return a, s.indexSent(tx, folder, id)
}

func saveChildren(tx *sql.Tx, id int64, a Application, previous int) error {
	if _, err := tx.Exec("DELETE FROM application_contacts WHERE application_id=?", id); err != nil {
		return err
	}
	for i, c := range a.Contacts {
		if _, err := tx.Exec("INSERT INTO application_contacts VALUES(?,?,?,?,?,?)", id, i, c.Name, c.Role, c.Email, c.URL); err != nil {
			return err
		}
	}
	for i := previous; i < len(a.StatusLog); i++ {
		e := a.StatusLog[i]
		if _, err := tx.Exec("INSERT INTO status_history VALUES(?,?,?,?,?,NULLIF(?,''))", id, i+1, e.Status, e.At, e.Approx, e.Corrects); err != nil {
			return err
		}
	}
	return nil
}

// ArchivedApplication reports a read-only imported record. Legacy archives
// remain outside the readable Application contract.
func (s *Store) ArchivedApplication(folder string) bool {
	return s.Imported() && filepath.Dir(filepath.Clean(folder)) == filepath.Join(s.root, "jobs", ArchiveDir)
}

func checkFlowFields(raw string, allowed ...string) error {
	fields, _, err := parseFlow(raw)
	if err != nil {
		return err
	}
	for k := range fields {
		if !slices.Contains(allowed, k) {
			return errors.New("unsupported nested field")
		}
	}
	return nil
}

func (s *Store) createApplication(folder string, row *applicationColumnsRow, a *RoleAssessment, skippedKey string) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = s.insertRow(tx, folder, row); err != nil {
		return err
	}
	if skippedKey != "" {
		if _, err = tx.Exec("DELETE FROM skipped_ads WHERE ad_key=?", skippedKey); err != nil {
			return err
		}
	}
	if a != nil {
		if _, err = tx.Exec(`INSERT INTO application_assessments(application_id,fit_level,fit_evidence,transferable_skills,gaps,uncertainty,predicted_interest,interest_reasoning)
SELECT id,?,?,?,?,?,?,? FROM applications WHERE folder=?`, a.Fit, a.FitEvidence, a.TransferableSkills, a.Gaps, a.Uncertainty, a.PredictedInterest, a.InterestReasoning, s.relativePath(folder)); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// Enumerate database identities even if a managed folder is temporarily missing.
func (s *Store) applicationFolders() ([]string, error) {
	rows, err := s.db.Query("SELECT folder FROM applications ORDER BY folder")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var folders []string
	for rows.Next() {
		var path string
		if err = rows.Scan(&path); err != nil {
			return nil, err
		}
		if invalidApplicationPath(path) {
			return nil, fmt.Errorf("invalid Application path %q", path)
		}
		folder := filepath.Join(s.root, path)
		folders = append(folders, folder)
	}
	return folders, rows.Err()
}

func invalidApplicationPath(path string) bool {
	return !filepath.IsLocal(path) || !strings.HasPrefix(path, "jobs/") || strings.Count(path, "/") != applicationIDParts || filepath.ToSlash(filepath.Clean(path)) != path
}
