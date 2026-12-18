package store

import (
	"database/sql"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// Only the integration test registers the SQLite driver. Open never discovers
// a preview, even if a database happens to be present in a Workspace.
type leadPreview struct {
	db     *sql.DB
	folder string
}

const previewSchema = `
CREATE TABLE applications (
 id INTEGER PRIMARY KEY CHECK(id=1),
 folder TEXT NOT NULL UNIQUE,
 schema_version INTEGER NOT NULL CHECK(schema_version=1),
 title TEXT NOT NULL CHECK(trim(title)<>''),
 company TEXT NOT NULL CHECK(trim(company)<>''),
 track TEXT NOT NULL CHECK(trim(track)<>''),
 url TEXT, source TEXT, posted TEXT, posted_label TEXT,
 applicants INTEGER CHECK(applicants>=0),
 revision INTEGER NOT NULL CHECK(revision>=1)
) STRICT;
CREATE TABLE status_history (
 application_id INTEGER NOT NULL REFERENCES applications(id),
 seq INTEGER NOT NULL CHECK(seq>=1),
 status TEXT NOT NULL CHECK(status IN ('Lead','Draft','Applied','Interviewing','Offer','Rejected','Withdrawn','Dismissed')),
 at TEXT NOT NULL CHECK(length(at)>=10),
 approx INTEGER NOT NULL CHECK(approx IN (0,1)),
 PRIMARY KEY(application_id,seq)
) STRICT;
CREATE TRIGGER immutable_update BEFORE UPDATE ON status_history BEGIN SELECT RAISE(ABORT,'immutable history'); END;
CREATE TRIGGER immutable_delete BEFORE DELETE ON status_history BEGIN SELECT RAISE(ABORT,'immutable history'); END;
`

func previewDB(root, mode string) (*sql.DB, error) {
	u := url.URL{Scheme: "file", Path: filepath.Join(root, "preview.sqlite"), RawQuery: "mode=" + mode + "&_pragma=foreign_keys(1)&_pragma=recursive_triggers(1)"}
	return sql.Open("sqlite", u.String())
}

// PreviewLead imports just the settings and one Lead into a new private
// directory under parent. The caller owns the disposable parent, including
// incomplete copies. Only a committed import can be opened.
func PreviewLead(source, id, parent string) (string, error) {
	folder, err := ResolveApplicationID(source, id)
	if err != nil {
		return "", err
	}
	root, err := os.OpenRoot(source)
	if err != nil {
		return "", err
	}
	defer func() { _ = root.Close() }()
	data, err := root.ReadFile(filepath.Join("jobs", id, metaFile))
	if err != nil {
		return "", err
	}
	a := readApplication(folder, data)
	if a.Malformed != nil {
		return "", a.Malformed
	}
	if a.Status != StatusLead || a.Schema != 1 || len(a.StatusLog) == 0 {
		return "", errors.New("preview requires a schema 1 Lead with Status history")
	}
	for line := range strings.Lines(string(data)) {
		key, _, ok := strings.Cut(line, ":")
		if !ok || strings.HasPrefix(line, "#") || strings.HasPrefix(line, " ") {
			continue
		}
		switch key {
		case "schema", keyTitle, keyCompany, keyTrack, keyURL, keySource, keyPosted, keyPostedLabel, keyApplicants, keyStatusLog:
		default:
			return "", fmt.Errorf("unsupported preview field %q", key)
		}
	}
	settings, err := root.ReadFile("workspace.json")
	if err != nil {
		return "", err
	}
	source, err = filepath.Abs(source)
	if err != nil {
		return "", err
	}
	parent, err = filepath.Abs(parent)
	if err != nil {
		return "", err
	}
	if _, err := ResolveWithin(source, parent); err == nil {
		return "", errors.New("preview directory must be outside the source Workspace")
	}
	dest, err := os.MkdirTemp(parent, "lead-")
	if err != nil {
		return "", err
	}
	copyStore, err := Open(dest)
	if err != nil {
		return "", err
	}
	return writing(copyStore, func(*Store) (string, error) {
		return importLead(dest, id, settings, a)
	})
}

func importLead(dest, id string, settings []byte, a Application) (string, error) {
	if err := os.WriteFile(filepath.Join(dest, "workspace.json"), settings, privateFileMode); err != nil {
		return "", err
	}
	if err := os.MkdirAll(filepath.Join(dest, "jobs", id), privateDirMode); err != nil {
		return "", err
	}
	db, err := previewDB(dest, "rwc")
	if err != nil {
		return "", err
	}
	defer func() { _ = db.Close() }()
	tx, err := db.Begin()
	if err != nil {
		return "", err
	}
	defer func() { _ = tx.Rollback() }()
	if _, err = tx.Exec(previewSchema); err != nil {
		return "", err
	}
	_, err = tx.Exec(`INSERT INTO applications(id,folder,schema_version,title,company,track,url,source,posted,posted_label,applicants,revision)
 VALUES(1,?,?,?,?,?,nullif(?,''),nullif(?,''),nullif(?,''),nullif(?,''),?,1)`, id, a.Schema, a.Title, a.Company, a.Track, a.URL, a.Source, a.Posted, a.PostedLabel, a.Applicants)
	if err != nil {
		return "", err
	}
	for i, e := range a.StatusLog {
		if err = insertStatus(tx, i+1, e); err != nil {
			return "", err
		}
	}
	if err = tx.Commit(); err != nil {
		return "", err
	}
	return dest, nil
}

func insertStatus(tx *sql.Tx, seq int, e StatusEntry) error {
	if !validTimestamp(e.At) {
		return errors.New("invalid Status timestamp")
	}
	_, err := tx.Exec("INSERT INTO status_history(application_id,seq,status,at,approx) VALUES(1,?,?,?,?)", seq, e.Status, e.At, e.Approx)
	return err
}

// OpenLeadPreview reopens an existing disposable import without creating one.
func OpenLeadPreview(root string) (*Store, func() error, error) {
	s, err := Open(root)
	if err != nil {
		return nil, nil, err
	}
	db, err := previewDB(root, "rw")
	if err != nil {
		return nil, nil, err
	}
	var id string
	if err = db.QueryRow("SELECT folder FROM applications WHERE id=1").Scan(&id); err != nil {
		_ = db.Close()
		return nil, nil, err
	}
	s.preview = &leadPreview{db: db, folder: filepath.Join(root, "jobs", id)}
	if _, err = s.ResolveApplicationID(id); err != nil {
		_ = db.Close()
		return nil, nil, err
	}
	if _, _, err = s.preview.read(); err != nil {
		_ = db.Close()
		return nil, nil, err
	}
	return s, db.Close, nil
}

func (p *leadPreview) read() (Application, int64, error) {
	a := Application{Folder: p.folder}
	var revision int64
	tx, err := p.db.Begin()
	if err != nil {
		return a, 0, err
	}
	defer func() { _ = tx.Rollback() }()
	err = tx.QueryRow(`SELECT schema_version,title,company,track,ifnull(url,''),ifnull(source,''),ifnull(posted,''),ifnull(posted_label,''),applicants,revision FROM applications WHERE id=1`).Scan(&a.Schema, &a.Title, &a.Company, &a.Track, &a.URL, &a.Source, &a.Posted, &a.PostedLabel, &a.Applicants, &revision)
	if err != nil {
		return a, 0, err
	}
	rows, err := tx.Query("SELECT seq,status,at,approx FROM status_history WHERE application_id=1 ORDER BY seq")
	if err != nil {
		return a, 0, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var e StatusEntry
		var seq int
		if err = rows.Scan(&seq, &e.Status, &e.At, &e.Approx); err != nil {
			return a, 0, err
		}
		if seq != len(a.StatusLog)+1 || !validTimestamp(e.At) {
			return a, 0, errors.New("invalid preview history")
		}
		a.StatusLog = append(a.StatusLog, e)
		a.Status = e.Status
		a.LastChange = &e
		if e.Status == StatusApplied && a.AppliedDate == nil {
			a.AppliedDate = &e
		}
	}
	if err = rows.Err(); err != nil {
		return a, 0, err
	}
	if a.LastChange == nil {
		return a, 0, errors.New("missing preview history")
	}
	return a, revision, nil
}

func (p *leadPreview) appendStatus(status string, at time.Time) (bool, error) {
	a, revision, err := p.read()
	if err != nil || a.Status == status {
		return false, err
	}
	tx, err := p.db.Begin()
	if err != nil {
		return false, err
	}
	defer func() { _ = tx.Rollback() }()
	res, err := tx.Exec("UPDATE applications SET revision=revision+1 WHERE id=1 AND revision=?", revision)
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
	if err = insertStatus(tx, len(a.StatusLog)+1, StatusEntry{Status: status, At: at.UTC().Format(time.RFC3339)}); err != nil {
		return false, err
	}
	err = tx.Commit()
	return err == nil, err
}
