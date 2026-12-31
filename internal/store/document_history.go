package store

import (
	"bytes"
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

const documentSchema = `
CREATE TABLE document_versions (
 id INTEGER PRIMARY KEY AUTOINCREMENT,
 application_id INTEGER NOT NULL REFERENCES applications(id),
 name TEXT NOT NULL, digest BLOB NOT NULL CHECK(length(digest)=32),
 actor TEXT NOT NULL, reason TEXT NOT NULL, recorded TEXT NOT NULL,
 attachment_name TEXT, source BLOB, pending INTEGER NOT NULL CHECK(pending IN (0,1))
) STRICT;
CREATE INDEX document_history ON document_versions(application_id,name,id);`

type DocumentVersion struct {
	AttachmentName string `json:"attachment_name,omitempty"`
	ID             int64  `json:"id"`
	Actor          string `json:"actor"`
	Reason         string `json:"reason"`
	Recorded       string `json:"recorded"`
	Current        bool   `json:"current"`
	Digest         string `json:"digest"`
}

// documentFiles are an Application's Markdown Documents.
var documentFiles = []string{jdFile, fitFile, gapsFile, resumeFile, coverLetterFile, followUpFile, prepFile, answersFile}

// The Documents that only history reads by name.
const (
	followUpFile = "follow-up.md"
	prepFile     = "prep.md"
)

func managedName(name string) bool {
	if slices.Contains(documentFiles, name) {
		return true
	}
	return attachmentDocument(name) != "" || path.Dir(name) == outDir && path.Clean(name) == name && !strings.Contains(name, "\\") && path.Ext(name) == pdfExt
}

type managedDocument struct {
	s                          *Store
	appID                      int64
	name, file, attachmentName string
	before, source             []byte
	latest                     int64
}

var errDamagedSnapshot = errors.New("damaged Document snapshot")

func sumDocument(data []byte) []byte {
	if data == nil {
		return nil
	}
	digest := sha256.Sum256(data)
	return digest[:]
}

// Reconcile an interrupted rename under the Workspace lock. Only bytes actually
// published can promote a pending version. Capture edits made outside Rolecall too.
func (s *Store) document(folder, name string) (*managedDocument, error) {
	if !managedName(name) {
		return nil, os.ErrNotExist
	}
	row, err := s.applicationRow(folder)
	if err != nil {
		return nil, err
	}
	return s.observeDocument(folder, name, row.id)
}

func (s *Store) observeDocument(folder, name string, appID int64) (*managedDocument, error) {
	var err error
	d := &managedDocument{s: s, appID: appID, name: name, file: filepath.Join(folder, name)}
	if doc := attachmentDocument(name); doc != "" {
		a, dir, err := attachedTo(folder, doc)
		if err != nil {
			return nil, err
		}
		if a != nil {
			u, err := readBack(dir, a)
			if err != nil {
				return nil, err
			}
			d.before, d.attachmentName = u.data, u.name
			if err = d.setAttachmentSource(folder, doc, a.At); err != nil {
				return nil, err
			}
		}
	} else {
		if err = s.unlinked(d.file); err != nil {
			return nil, err
		}
		if d.before, err = readIfPresent(d.file); err != nil {
			return nil, err
		}
	}
	digest := sumDocument(d.before)
	for {
		var last []byte
		var filename string
		var pending bool
		err = s.db.QueryRow("SELECT id,digest,pending,coalesce(attachment_name,'') FROM document_versions WHERE application_id=? AND name=? ORDER BY id DESC LIMIT 1", appID, name).Scan(&d.latest, &last, &pending, &filename)
		if errors.Is(err, sql.ErrNoRows) {
			d.latest = 0
			err = nil
			break
		}
		if err != nil {
			return nil, err
		}
		same := bytes.Equal(last, digest) && filename == d.attachmentName
		if pending {
			if err = d.finish(d.latest, same); err != nil {
				return nil, err
			}
			if !same {
				continue
			}
		}
		if same {
			return d, nil
		}
		break
	}
	if d.before != nil {
		d.latest, err = d.record(s.db, d.before, "Unknown", "Existing file or external edit", false)
	}
	return d, err
}

func (d *managedDocument) finish(id int64, published bool) error {
	query := "UPDATE document_versions SET pending=0 WHERE id=? AND pending=1"
	if !published {
		query = "DELETE FROM document_versions WHERE id=? AND pending=1"
	}
	_, err := d.s.db.Exec(query, id)
	return err
}

// snapshot is the file that holds the version with digest. With files it makes the
// folder; with a nil files it only looks.
func (d *managedDocument) snapshot(digest []byte, files FileSystem) (string, error) {
	dir, err := realDir(d.s.root, files, versionsDir, fmt.Sprint(d.appID))
	return filepath.Join(dir, fmt.Sprintf("%x", digest)), err
}

func (d *managedDocument) record(db execer, data []byte, actor, reason string, pending bool) (int64, error) {
	digest := sha256.Sum256(data)
	file, err := d.snapshot(digest[:], d.s.fs())
	if err != nil {
		return 0, err
	}
	existing, err := readRegular(file)
	if err == nil && !bytes.Equal(existing, data) {
		err = errDamagedSnapshot
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return 0, err
	}
	// Written anew even when it is there: an earlier try may have left it unconfirmed.
	if err = d.s.publishFile(file, data, privateFileMode, nil); err != nil {
		return 0, err
	}
	res, err := db.Exec("INSERT INTO document_versions(application_id,name,digest,actor,reason,recorded,pending,source,attachment_name) VALUES(?,?,?,?,?,?,?,?,?)", d.appID, d.name, digest[:], actor, reason, time.Now().UTC().Format(time.RFC3339Nano), pending, d.source, d.attachmentName)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

// confirmKept makes sure of the history's copy of data before the file that holds data is replaced
// or deleted: the snapshot is whole, and it and the record of it are confirmed. One that has gone
// is written again.
func (d *managedDocument) confirmKept(data []byte) error {
	if data == nil {
		return d.s.confirmRecords()
	}
	if err := d.s.recordsFlushed(); err != nil {
		return err
	}
	digest := sumDocument(data)
	file, err := d.snapshot(digest, d.s.fs())
	if err != nil {
		return err
	}
	existing, err := readRegular(file)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return d.s.publishFile(file, data, privateFileMode, nil)
	case err != nil:
		return err
	case !bytes.Equal(existing, data):
		return errDamagedSnapshot
	}
	return d.s.confirm(file) // which goes on to the Workspace folder, and so the record
}

// keep records data, which is about to go and is not the current version, unless the history has
// it already.
func (d *managedDocument) keep(data []byte, reason string) error {
	var known bool
	err := d.s.db.QueryRow("SELECT EXISTS(SELECT 1 FROM document_versions WHERE application_id=? AND name=? AND digest=? AND coalesce(attachment_name,'')=? AND pending=0)",
		d.appID, d.name, sumDocument(data), d.attachmentName).Scan(&known)
	if err != nil {
		return err
	}
	if !known {
		if _, err := d.record(d.s.db, data, "Unknown", reason, false); err != nil {
			return err
		}
	}
	return d.confirmKept(data)
}

// keepOlderCopy records what .previous/ holds, which this change will replace. It is there
// already, unless a program other than Rolecall wrote it.
func (d *managedDocument) keepOlderCopy() error {
	path := filepath.Join(filepath.Dir(d.file), previousDir, filepath.Base(d.file))
	if err := d.s.unlinked(path); err != nil {
		return err
	}
	data, err := readIfPresent(path)
	if err != nil || len(data) == 0 {
		return err
	}
	older := *d
	older.source = nil
	return older.keep(data, "Copy in "+previousDir)
}

// historyBehind is the step of a save that finish does.
const historyBehind = "The version history was not updated"

// publish replaces the file with data. The history has a confirmed copy of both first.
func (d *managedDocument) publish(data []byte, actor, reason string, mode os.FileMode) error {
	if d.s.keepsPrevious {
		if err := d.keepOlderCopy(); err != nil {
			return err
		}
	}
	id, err := d.record(d.s.db, data, actor, reason, true)
	if err != nil {
		return err
	}
	if err = d.confirmKept(d.before); err != nil {
		return err
	}
	err = d.s.replace(d.file, data, mode, keptInHistory, func() error {
		now, err := readIfPresent(d.file)
		if err != nil {
			return err
		}
		if !bytes.Equal(sumDocument(now), sumDocument(d.before)) {
			return ErrReplacedChanged
		}
		return nil
	})
	if err != nil && !Made(err) {
		return err
	}
	if finish := d.finish(id, true); finish != nil && (err == nil || keptBoth(err)) {
		// The next look at the history settles the pending version.
		return withOther(&UnfinishedError{InUse: filepath.Base(d.file), Kept: keptInHistory, step: historyBehind, Cause: finish}, err)
	}
	return err
}

// DocumentHistory returns the newest version first, scoped to one Application file.
func (s *Store) DocumentHistory(folder, name string) ([]DocumentVersion, error) {
	return writing(s, func(s *Store) ([]DocumentVersion, error) {
		d, err := s.document(folder, name)
		if err != nil {
			return nil, err
		}
		rows, err := s.db.Query("SELECT id,actor,reason,recorded,hex(digest),coalesce(attachment_name,'') FROM document_versions WHERE application_id=? AND name=? AND pending=0 ORDER BY id DESC", d.appID, name)
		if err != nil {
			return nil, err
		}
		defer func() { _ = rows.Close() }()
		var result []DocumentVersion
		for rows.Next() {
			var v DocumentVersion
			if err = rows.Scan(&v.ID, &v.Actor, &v.Reason, &v.Recorded, &v.Digest, &v.AttachmentName); err != nil {
				return nil, err
			}
			v.Current = d.before != nil && v.ID == d.latest
			result = append(result, v)
		}
		return result, rows.Err()
	})
}

func (d *managedDocument) read(id int64) ([]byte, error) {
	var digest []byte
	err := d.s.db.QueryRow("SELECT digest,source,coalesce(attachment_name,'') FROM document_versions WHERE application_id=? AND name=? AND id=? AND pending=0", d.appID, d.name, id).Scan(&digest, &d.source, &d.attachmentName)
	if err != nil {
		return nil, err
	}
	if attachmentDocument(d.name) != "" {
		if err := checkAttachedName(d.attachmentName); err != nil {
			return nil, err
		}
	}
	file, err := d.snapshot(digest, nil)
	if err != nil {
		return nil, err
	}
	data, err := readRegular(file)
	if err == nil && !bytes.Equal(sumDocument(data), digest) {
		return nil, errDamagedSnapshot
	}
	return data, err
}

func (s *Store) ReadDocumentVersion(folder, name string, id int64) ([]byte, error) {
	data, _, err := s.DownloadDocumentVersion(folder, name, id)
	return data, err
}

func (d *managedDocument) filename() string {
	if attachmentDocument(d.name) != "" {
		return d.attachmentName
	}
	return path.Base(d.name)
}

// DownloadDocumentVersion reads the original filename and bytes of one version.
func (s *Store) DownloadDocumentVersion(folder, name string, id int64) ([]byte, string, error) {
	var data []byte
	var filename string
	err := s.exclusively(func(s *Store) error {
		d, err := s.document(folder, name)
		if err != nil {
			return err
		}
		data, err = d.read(id)
		filename = d.filename()
		return err
	})
	return data, filename, err
}

// RestoreDocument appends a version only if the Owner is still looking at the latest one.
func (s *Store) RestoreDocument(folder, name string, id, expected int64) error {
	return s.exclusively(func(s *Store) error {
		if err := s.applicationRecord(folder); err != nil {
			return err
		}
		d, err := s.document(folder, name)
		if err != nil {
			return err
		}
		if d.before == nil {
			d.latest = 0
		}
		if d.latest != expected {
			return ErrReplacedChanged
		}
		data, err := d.read(id)
		if err != nil {
			return err
		}
		if doc := attachmentDocument(name); doc != "" {
			slot, err := ApplicationSlot(folder, doc)
			if err != nil {
				return err
			}
			current, err := s.Attached(slot)
			if err != nil {
				return err
			}
			if current != nil && d.before == nil {
				return ErrAttachedChanged
			}
			u, err := ReadUpload(d.attachmentName, bytes.NewReader(data))
			if err != nil {
				return err
			}
			u.restoredFrom = id
			u.source = d.source
			_, _, err = s.attach(slot, u, current.Version(), nil)
			return err
		}
		if path.Dir(name) == outDir {
			if _, err = realDir(folder, s.fs(), outDir); err != nil {
				return err
			}
		}
		mode, err := preserveMode(d.file, privateFileMode)
		if err != nil {
			return err
		}
		if name == jdFile || name == fitFile {
			key := keyFit
			if name == jdFile {
				key = keyJDCompleteness
			}
			if err = s.Patch(folder, map[string]string{key: ""}); err != nil {
				return err
			}
		}
		return d.publish(data, s.versionActor(), fmt.Sprintf("Restored version %d", id), mode)
	})
}

func exportDraft(name string) string {
	if pdfOf(name, AttachedResume) {
		return resumeFile
	}
	if pdfOf(name, AttachedCoverLetter) {
		return coverLetterFile
	}
	return ""
}

// A restored PDF has a new file time. Check the actual source even for edits
// within the filesystem clock's two-second tolerance.
func (s *Store) checkExports(a *Application, sources documentSources, digests map[string][]byte, newest ...string) error {
	for _, pdf := range newest {
		draft := exportDraft(pdf)
		if draft == "" {
			continue
		}
		stale, err := s.staleSource(sources, a.Folder, outDir+"/"+pdf, draft, digests)
		if err != nil {
			return err
		}
		if !stale {
			continue
		}
		if draft == resumeFile {
			a.ResumeOutOfDate = true
		} else {
			a.CoverLetterOutOfDate = true
		}
	}
	return nil
}

// documentSource is what the newest recorded version of a built or attached PDF was made
// from: the digest of its document, and whether that version still awaits its build.
type documentSource struct {
	source  []byte
	pending bool
}

// documentSources holds one Application's documentSource by PDF name. Scan reads them for
// every Application in one query; nil makes staleSource look each one up.
type documentSources map[string]documentSource

// sourcedNames are the document_versions names a documentSource is kept for.
const sourcedNames = "(name GLOB '" + outDir + "/*' OR name GLOB '" + attachedDir + "/*')"

// allDocumentSources reads the newest documentSource of every Application's PDFs, keyed by
// Application id. SQLite takes the bare columns from the row max(id) picks.
func allDocumentSources(tx *sql.Tx) (map[int64]documentSources, error) {
	rows, err := tx.Query("SELECT application_id,name,source,pending,max(id) FROM document_versions WHERE " + sourcedNames + " GROUP BY application_id,name")
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	all := map[int64]documentSources{}
	for rows.Next() {
		var id, newest int64
		var name string
		var d documentSource
		if err = rows.Scan(&id, &name, &d.source, &d.pending, &newest); err != nil {
			return nil, err
		}
		if all[id] == nil {
			all[id] = documentSources{}
		}
		all[id][name] = d
	}
	return all, rows.Err()
}

func (s *Store) staleSource(sources documentSources, folder, name, draft string, digests map[string][]byte) (bool, error) {
	var d documentSource
	if sources != nil {
		var ok bool
		if d, ok = sources[name]; !ok {
			return false, nil
		}
	} else {
		err := s.db.QueryRow(`SELECT source,pending FROM document_versions
 WHERE application_id=(SELECT id FROM applications WHERE folder=?) AND name=? ORDER BY id DESC LIMIT 1`, s.relativePath(folder), name).Scan(&d.source, &d.pending)
		if errors.Is(err, sql.ErrNoRows) {
			return false, nil
		}
		if err != nil {
			return false, err
		}
	}
	var currentDigest []byte
	if cached, ok := digests[draft]; ok {
		currentDigest = cached
	} else {
		current, err := readIfPresent(filepath.Join(folder, draft))
		if err != nil {
			return false, err
		}
		currentDigest = sumDocument(current)
	}
	return d.pending || (d.source != nil && len(d.source) == 0) || !bytes.Equal(currentDigest, d.source), nil
}

func (s *Store) importDocuments(tx *sql.Tx, folder string, id int64) error {
	for _, dir := range []string{previousDir, "", outDir} {
		base := filepath.Join(folder, dir)
		if err := s.unlinked(base); err != nil {
			return err
		}
		names, err := regularNames(base)
		if err != nil {
			return err
		}
		for _, name := range names {
			file := filepath.Join(base, name)
			if dir == outDir {
				name = path.Join(dir, name)
			}
			if !managedName(name) {
				continue
			}
			data, err := readRegular(file)
			if err != nil {
				return err
			}
			d := managedDocument{s: s, appID: id, name: name}
			reason := "Imported"
			if dir == previousDir {
				reason = "Imported previous copy"
			}
			if draft := exportDraft(name); dir == outDir && draft != "" {
				d.source, err = readIfPresent(filepath.Join(folder, draft))
				if err != nil {
					return err
				}
				d.source = sumDocument(d.source)
			}
			if _, err = d.record(tx, data, "Unknown", reason, false); err != nil {
				return err
			}
		}
	}
	return s.importAttachments(tx, folder, id)
}

func (s *Store) recoverDocuments() error {
	rows, err := s.db.Query(`SELECT a.folder,v.name FROM document_versions v JOIN applications a ON v.application_id=a.id WHERE v.pending=1`)
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	var pending [][2]string
	for rows.Next() {
		var item [2]string
		if err = rows.Scan(&item[0], &item[1]); err != nil {
			return err
		}
		pending = append(pending, item)
	}
	if err = rows.Err(); err != nil {
		return err
	}
	for _, item := range pending {
		if _, err = s.document(filepath.Join(s.root, item[0]), item[1]); err != nil {
			return err
		}
	}
	return nil
}

// VersionCopy gives an external program a separate file. Even a program that
// saves in place cannot modify the snapshot or the current Document.
func (s *Store) VersionCopy(folder, name string, id int64) (string, error) {
	return writing(s, func(s *Store) (string, error) {
		d, err := s.document(folder, name)
		if err != nil {
			return "", err
		}
		data, err := d.read(id)
		if err != nil {
			return "", err
		}
		base, err := realDir(s.root, s.fs(), versionsDir)
		if err != nil {
			return "", err
		}
		dir, err := os.MkdirTemp(base, "open-")
		if err != nil {
			return "", err
		}
		file, err := filepath.Abs(filepath.Join(dir, d.filename()))
		if err != nil {
			return "", err
		}
		return file, s.atomicWrite(file, data, privateFileMode)
	})
}

// CaptureDocuments records changed drafts and Inputs once per Desktop watcher batch.
func (s *Store) CaptureDocuments(folder string) error {
	return s.exclusively(func(s *Store) error {
		row, err := s.applicationRow(folder)
		if err != nil {
			return err
		}
		names, err := regularNames(folder)
		if err != nil {
			return err
		}
		for _, name := range names {
			if managedName(name) {
				if _, err = s.observeDocument(folder, name, row.id); err != nil {
					return err
				}
			}
		}
		return nil
	})
}

// VersionedFiles includes files moved or deleted outside Rolecall.
func (s *Store) VersionedFiles(folder string) ([]string, error) {
	if !s.Imported() {
		return nil, nil
	}
	row, err := s.applicationRow(folder)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Query("SELECT DISTINCT name FROM document_versions WHERE application_id=? AND pending=0 ORDER BY name", row.id)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var names []string
	for rows.Next() {
		var name string
		if err = rows.Scan(&name); err != nil {
			return nil, err
		}
		if managedName(name) {
			names = append(names, name)
		}
	}
	return names, rows.Err()
}

func (s *Store) upgradeDocuments(tx *sql.Tx) error {
	var exists bool
	if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM sqlite_schema WHERE type='table' AND name='document_versions')").Scan(&exists); err != nil {
		return err
	}
	importFiles := s.importDocuments
	if exists {
		var upgraded bool
		if err := tx.QueryRow("SELECT EXISTS(SELECT 1 FROM pragma_table_info('document_versions') WHERE name='attachment_name')").Scan(&upgraded); err != nil || upgraded {
			return err
		}
		if _, err := tx.Exec("ALTER TABLE document_versions ADD COLUMN attachment_name TEXT"); err != nil {
			return err
		}
		importFiles = s.importAttachments
	} else if _, err := tx.Exec(documentSchema); err != nil {
		return err
	}
	rows, err := tx.Query("SELECT id,folder FROM applications")
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var folder string
		if err := rows.Scan(&id, &folder); err != nil {
			return err
		}
		if invalidApplicationPath(folder) {
			return fmt.Errorf("invalid Application path %q", folder)
		}
		if err := importFiles(tx, filepath.Join(s.root, folder), id); err != nil {
			return err
		}
	}
	return rows.Err()
}
