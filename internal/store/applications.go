package store

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"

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
` + applicationHistorySchema + applicationEventSchema + interviewPreparationSchema + assessmentSchema + documentSchema + submissionSchema

// Only these fixed identifiers enter SQL. The existing edit operations work on
// a transient schema 1 projection, never on the retired metadata file.
var applicationColumns = strings.Fields(`title company url aggregator_url closes fit posted posted_label
 applicants source filter_reason filter_note filter_overruled followed_up close_reason resume_only cover_letter_requirement
 location work_arrangement recruiter employment_type term_months extension sponsorship pay_min pay_max
 pay_unit currency closes_unclear jd_completeness added_by search_query listing listing_checked
 salary_expected salary_basis salary_stated_as`)

// applicationHistorySchema is the append-only Status history: triggers refuse an update or
// delete of an entry.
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

func workspaceDB(root string) (*sql.DB, error) {
	path, err := filepath.Abs(filepath.Join(root, "rolecall.sqlite"))
	if err != nil {
		return nil, err
	}
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, errors.New("expected regular rolecall.sqlite")
	}
	u := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: "mode=rw&_pragma=foreign_keys(1)&_pragma=recursive_triggers(1)&_pragma=busy_timeout(5000)"}
	return sql.Open("sqlite", u.String())
}

// MigrateApplications imports the caller's disposable Workspace copy once.
// All tables, Tracks and verified records commit together.
func MigrateApplications(root string) error {
	s, err := openFolder(root, nil)
	if err != nil {
		return err
	}
	return s.exclusively(func(s *Store) error {
		if err := s.unlinked(filepath.Join(root, "workspace.json")); err != nil {
			return err
		}
		file, err := os.OpenFile(filepath.Join(root, "rolecall.sqlite"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, privateFileMode)
		if err == nil {
			if err = file.Close(); err != nil {
				return err
			}
		} else if !errors.Is(err, os.ErrExist) {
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
		if err = s.importFolders(tx); err != nil {
			return err
		}
		return tx.Commit()
	})
}

func (s *Store) importFolders(tx *sql.Tx) error {
	jobs := filepath.Join(s.root, "jobs")
	if err := s.unlinked(jobs); err != nil {
		return err
	}
	tracks, err := os.ReadDir(jobs)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, track := range tracks {
		if track.Name() == manualSweepsDir {
			continue
		}
		if track.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("linked Track %s", track.Name())
		}
		if !track.IsDir() {
			continue
		}
		folders, err := os.ReadDir(filepath.Join(jobs, track.Name()))
		if err != nil {
			return err
		}
		for _, folder := range folders {
			dir := filepath.Join(jobs, track.Name(), folder.Name())
			if folder.Type()&os.ModeSymlink != 0 {
				return fmt.Errorf("linked Application %s", dir)
			}
			if !folder.IsDir() {
				continue
			}
			if strings.ContainsAny(track.Name()+folder.Name(), `\`) {
				return fmt.Errorf("invalid Application identity %q", dir)
			}
			data, err := readRegular(filepath.Join(dir, metaFile))
			if err != nil {
				return fmt.Errorf("%s: %w", filepath.Join(dir, metaFile), err)
			}
			if err = s.insertApplication(tx, dir, data); err != nil {
				return fmt.Errorf("%s: %w", filepath.Join(dir, metaFile), err)
			}
		}
	}
	return nil
}

// OpenApplications opens a previously committed migration and upgrades its schema.
func OpenApplications(root string) (*Store, func() error, error) {
	s, err := openFolder(root, nil)
	if err != nil {
		return nil, nil, err
	}
	db, err := workspaceDB(root)
	if err != nil {
		return nil, nil, err
	}
	if err = s.attachApplications(db); err != nil {
		_ = db.Close()
		return nil, nil, err
	}
	return s, db.Close, nil
}

// Both Application-only and combined Workspaces need identical upgrades and recovery.
func (s *Store) attachApplications(db *sql.DB) error {
	if err := checkApplicationTables(db); err != nil {
		return err
	}
	s.applications = db
	if err := s.upgradeApplicationTables(); err != nil {
		return err
	}
	if _, err := db.Exec("SELECT application_id FROM application_assessments LIMIT 0"); err != nil {
		return err
	}
	return s.exclusively((*Store).recoverDocuments)
}

// upgradeApplicationTables upgrades previously migrated Application stores.
func (s *Store) upgradeApplicationTables() error {
	var ready bool
	err := s.applications.QueryRow(`SELECT
 EXISTS (SELECT 1 FROM sqlite_schema WHERE type='table' AND name='application_events')
 AND EXISTS (SELECT 1 FROM sqlite_schema WHERE type='table' AND name='application_event_revisions')
 AND EXISTS (SELECT 1 FROM sqlite_schema WHERE type='table' AND name='interview_preparation')
 AND EXISTS (SELECT 1 FROM sqlite_schema WHERE type='table' AND name='application_assessments')
 AND EXISTS (SELECT 1 FROM sqlite_schema WHERE type='table' AND name='browser_submissions')
 AND EXISTS (SELECT 1 FROM sqlite_schema WHERE name='status_history' AND sql LIKE '%Shortlisted%')
 AND EXISTS (SELECT 1 FROM pragma_table_info('document_versions') WHERE name='attachment_name')
 AND EXISTS (SELECT 1 FROM pragma_table_info('applications') WHERE name='cover_letter_requirement')`).Scan(&ready)
	if err != nil || ready {
		return err
	}
	return s.exclusively(func(s *Store) error {
		tx, err := s.applications.Begin()
		if err != nil {
			return err
		}
		defer func() { _ = tx.Rollback() }()
		// Recheck under the Workspace lock in case another opener upgraded first.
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
		if err := s.upgradeDocuments(tx); err != nil {
			return err
		}
		return tx.Commit()
	})
}

func checkApplicationTables(db *sql.DB) error {
	_, err := db.Exec(`SELECT a.id,t.name,h.seq,c.position,f.digest FROM applications a
 JOIN tracks t ON t.id=a.track_id JOIN status_history h ON h.application_id=a.id
 LEFT JOIN application_contacts c ON c.application_id=a.id
 LEFT JOIN application_sent_files f ON f.application_id=a.id LIMIT 0`)
	return err
}

type applicationRecordRow struct {
	id, revision, trackRevision int64
	app                         Application
	lines                       []string
}

func (s *Store) applicationRow(folder string) (applicationRecordRow, error) {
	if err := s.unlinked(folder); err != nil {
		return applicationRecordRow{}, err
	}
	tx, err := s.applications.Begin()
	if err != nil {
		return applicationRecordRow{}, err
	}
	defer func() { _ = tx.Rollback() }()
	row, err := s.loadApplication(tx, folder)
	if err == nil {
		row.app.Revision = fmt.Sprintf("%d.%d.%d", row.id, row.revision, row.trackRevision)
	}
	return row, err
}

func (s *Store) loadApplication(tx *sql.Tx, folder string) (applicationRecordRow, error) {
	var r applicationRecordRow
	var track string
	var at, what sql.NullString
	values := make([]any, len(applicationColumns))
	dst := []any{&r.id, &r.revision, &r.trackRevision, &track, &at, &what}
	for i := range values {
		dst = append(dst, &values[i])
	}
	var assessment RoleAssessment
	var ownerInterest Rating
	var submission string
	dst = append(dst, &assessment.Fit, &assessment.FitEvidence, &assessment.TransferableSkills,
		&assessment.Gaps, &assessment.Uncertainty, &assessment.PredictedInterest, &assessment.InterestReasoning, &ownerInterest, &submission)
	err := tx.QueryRow("SELECT a.id,a.revision,t.revision,t.name,next_at,next_what,"+strings.Join(applicationColumns, ",")+`,
		COALESCE(aa.fit_level,''),COALESCE(aa.fit_evidence,''),COALESCE(aa.transferable_skills,''),
		COALESCE(aa.gaps,''),COALESCE(aa.uncertainty,''),COALESCE(aa.predicted_interest,''),
		COALESCE(aa.interest_reasoning,''),COALESCE(aa.owner_interest,''),COALESCE(bs.state,'')
		FROM applications a JOIN tracks t ON t.id=a.track_id
		LEFT JOIN browser_submissions bs ON bs.application_id=a.id
 LEFT JOIN application_assessments aa ON aa.application_id=a.id WHERE a.folder=?`, s.relativePath(folder)).Scan(dst...)
	if errors.Is(err, sql.ErrNoRows) {
		return r, os.ErrNotExist
	}
	if err != nil {
		return r, err
	}
	r.lines = []string{"schema: 1", "track: " + quoteScalar(track)}
	for i, v := range values {
		if v == nil {
			continue
		}
		key := applicationColumns[i]
		value := fmt.Sprint(v)
		if f, ok := v.(float64); ok {
			value = strconv.FormatFloat(f, 'f', -1, 64)
		}
		if applicationFlag(key) {
			value = strconv.FormatBool(v == int64(1))
		}
		r.lines = append(r.lines, key+": "+quoteScalar(value))
	}
	if at.Valid {
		r.lines = append(r.lines, "next_step: "+flowEntry("at", at.String, "what", what.String))
	}
	if err = r.loadChildren(tx); errors.Is(err, errBrokenHistory) {
		// A history the record cannot be read from is one bad record, not a store failure.
		r.app = Application{Folder: folder, Schema: 1, Status: StatusLead, Malformed: &ParseError{Path: folder, Reason: err}}
		return r, r.app.Malformed
	}
	if err != nil {
		return r, err
	}
	r.app = readApplication(folder, r.metadata())
	if parse, ok := errors.AsType[*ParseError](r.app.Malformed); ok {
		// The record is a row, not a file: name its folder, since the line is of text
		// built for reading and the Owner cannot open it.
		parse.Path, parse.Line = folder, 0
	}
	r.app.SubmissionState = submission
	r.app.Assessment, r.app.OwnerInterest = assessment, ownerInterest
	return r, r.app.Malformed
}

func (r applicationRecordRow) metadata() []byte { return []byte(strings.Join(r.lines, "\n") + "\n") }

// errBrokenHistory marks a record whose status_history rows do not form a log.
var errBrokenHistory = errors.New("Status history")

func (r *applicationRecordRow) loadChildren(tx *sql.Tx) error {
	rows, err := tx.Query("SELECT name,role,email,url FROM application_contacts WHERE application_id=? ORDER BY position", r.id)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	first := true
	for rows.Next() {
		var c Contact
		if err = rows.Scan(&c.Name, &c.Role, &c.Email, &c.URL); err != nil {
			return err
		}
		if first {
			r.lines = append(r.lines, "contacts:")
			first = false
		}
		r.lines = append(r.lines, "  - "+flowEntry("name", c.Name, "role", c.Role, "email", c.Email, "url", c.URL))
	}
	if err = rows.Err(); err != nil {
		return err
	}
	history, err := tx.Query("SELECT seq,status,at,approx FROM status_history WHERE application_id=? ORDER BY seq", r.id)
	if err != nil {
		return err
	}
	defer func() { _ = history.Close() }()
	r.lines = append(r.lines, "status_log:")
	count := 0
	for history.Next() {
		var seq int
		var e StatusEntry
		if err = history.Scan(&seq, &e.Status, &e.At, &e.Approx); err != nil {
			return err
		}
		count++
		if seq != count {
			return fmt.Errorf("incomplete %w", errBrokenHistory)
		}
		line := "  - {status: " + e.Status + ", at: " + e.At
		if e.Approx {
			line += ", approx: true"
		}
		r.lines = append(r.lines, line+"}")
	}
	if err = history.Err(); err != nil {
		return err
	}
	if count == 0 {
		return fmt.Errorf("missing %w", errBrokenHistory)
	}
	return nil
}

func applicationFlag(key string) bool {
	return key == keyClosesUnclear || key == keyFilterOverruled || key == "resume_only"
}

func applicationValues(a Application, lines []string) ([]any, error) {
	args := make([]any, len(applicationColumns))
	for _, line := range lines {
		if raw, ok := strings.CutPrefix(line, "  - "); ok && !entryPattern.MatchString(line) {
			if err := checkFlowFields(raw, "name", "role", "email", "url"); err != nil {
				return nil, err
			}
		}
		if blank(line) || strings.HasPrefix(line, "#") || strings.HasPrefix(line, " ") {
			continue
		}
		key, raw, _ := strings.Cut(line, ":")
		switch key {
		case formSchemaKey, keyTrack, keyContacts, keyLegacyContact, keyStatusLog:
			continue
		case keyNextStep:
			if !blank(raw) {
				if err := checkFlowFields(raw, "at", "what"); err != nil {
					return nil, err
				}
			}
			continue
		}
		i := slices.Index(applicationColumns, key)
		if i < 0 {
			return nil, errors.New("unsupported Application field")
		}
		v, err := scalar(raw)
		if err != nil {
			return nil, err
		}
		if v == "" {
			continue
		}
		if key == keyFollowedUp && a.FollowedUp == "" {
			return nil, errors.New("invalid followed_up date")
		}
		if applicationFlag(key) {
			args[i] = v == "true"
		} else {
			args[i] = v
		}
	}
	var at, what any
	if a.NextStep != nil {
		at, what = a.NextStep.At, a.NextStep.What
	}
	return append(args, at, what, a.Track), nil
}

func (s *Store) insertApplication(tx *sql.Tx, folder string, data []byte) error {
	a := readApplication(folder, data)
	if a.Malformed != nil {
		return a.Malformed
	}
	if len(a.StatusLog) == 0 {
		return fmt.Errorf("missing %w", errBrokenHistory)
	}
	args, err := applicationValues(a, strings.Split(string(data), "\n"))
	if err != nil {
		return err
	}
	res, err := tx.Exec("INSERT INTO applications("+strings.Join(applicationColumns, ",")+",next_at,next_what,track_id,folder) VALUES("+strings.Repeat("?,", len(args)-1)+"(SELECT id FROM tracks WHERE name=?),?)", append(args, s.relativePath(folder))...)
	if err != nil {
		return fmt.Errorf("import Track: %w", err)
	}
	id, err := res.LastInsertId()
	if err != nil {
		return err
	}
	if err = saveChildren(tx, id, a, 0); err != nil {
		return err
	}
	got, err := s.loadApplication(tx, folder)
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(got.app, a) {
		return errors.New("Application verification failed")
	}
	if err = s.importDocuments(tx, folder, id); err != nil {
		return err
	}
	return s.indexSent(tx, folder, id)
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
		if _, err := tx.Exec("INSERT INTO status_history VALUES(?,?,?,?,?)", id, i+1, e.Status, e.At, e.Approx); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) changeApplication(folder string, change func([]string) ([]string, error)) (bool, error) {
	return s.changeWithSubmission(folder, "", change)
}

func (s *Store) changeWithSubmission(folder, attempt string, change func([]string) ([]string, error)) (bool, error) {
	r, err := s.applicationRow(folder)
	if err != nil {
		return false, err
	}
	lines, err := change(slices.Clone(r.lines))
	if err != nil || slices.Equal(lines, r.lines) {
		return false, err
	}
	a := readApplication(folder, []byte(strings.Join(lines, "\n")+"\n"))
	if a.Malformed != nil {
		return false, a.Malformed
	}
	if a.Status != r.app.Status && r.app.SubmissionState != "" && attempt == "" {
		return false, ErrSubmission
	}
	if len(a.StatusLog) < len(r.app.StatusLog) || !slices.Equal(a.StatusLog[:len(r.app.StatusLog)], r.app.StatusLog) {
		return false, errors.New("cannot rewrite Status history")
	}
	args, err := applicationValues(a, lines)
	if err != nil {
		return false, err
	}
	tx, err := s.applications.Begin()
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.Exec("UPDATE applications SET "+strings.Join(applicationColumns, "=?,")+"=?,next_at=?,next_what=?,track_id=(SELECT id FROM tracks WHERE name=?),revision=revision+1 WHERE id=? AND revision=?", append(args, r.id, r.revision)...)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return false, err
	}
	if n != 1 {
		return false, ErrConflict
	}
	if err = saveChildren(tx, r.id, a, len(r.app.StatusLog)); err != nil {
		return false, err
	}
	if a.Status == StatusApplied && r.app.Status != StatusApplied {
		if attempt != "" {
			res, err := tx.Exec("DELETE FROM browser_submissions WHERE application_id=? AND attempt=? AND state='verify'", r.id, attempt)
			if err != nil {
				return false, err
			}
			if n, err := res.RowsAffected(); err != nil || n != 1 {
				return false, ErrSubmission
			}
		}
		var indexed bool
		prefix := s.relativePath(filepath.Join(folder, sentDir)) + "/"
		if err = tx.QueryRow("SELECT EXISTS(SELECT 1 FROM application_sent_files WHERE application_id=? AND instr(path,?)=1)", r.id, prefix).Scan(&indexed); err != nil {
			return false, err
		}
		if !indexed {
			if err = s.indexSent(tx, folder, r.id); err != nil {
				return false, err
			}
		}
	}
	err = tx.Commit()
	return err == nil, err
}

// ArchivedApplication reports a read-only imported record. Legacy archives
// remain outside the readable Application contract.
func (s *Store) ArchivedApplication(folder string) bool {
	return s.applications != nil && filepath.Dir(filepath.Clean(folder)) == filepath.Join(s.root, "jobs", archiveDir)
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

func (s *Store) createApplication(folder, meta string, a *RoleAssessment) error {
	tx, err := s.applications.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()
	if err = s.insertApplication(tx, folder, []byte(meta)); err != nil {
		return err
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
	rows, err := s.applications.Query("SELECT folder FROM applications ORDER BY folder")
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
