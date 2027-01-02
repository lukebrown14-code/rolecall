// Package store reads Applications from a Workspace.
package store

import (
	"crypto/sha256"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
)

type Application struct {
	SubmissionState                    string `json:"-"`
	currentResumePDF, currentLetterPDF string
	// Revision is the opaque version read with the record.
	Revision                              string `json:"-"`
	Folder, Title, Company, Track, Status string
	Documents                             string
	PDFs                                  []string
	// ResumeBuilt and CoverLetterBuilt report a built PDF of each Document in out/.
	ResumeBuilt, CoverLetterBuilt bool
	// ResumeOutOfDate and CoverLetterOutOfDate report a built PDF older than its document
	// (SCHEMA.md, Documents state), which keeps Documents from Ready. Worked out from the
	// file times on each read.
	ResumeOutOfDate, CoverLetterOutOfDate bool `json:"-"`
	// AttachedResume and AttachedCoverLetter are the files the Owner attached, or nil.
	AttachedResume, AttachedCoverLetter                                  *Attached `json:"-"`
	JDHasText, ResumeHasText, CoverLetterHasText, GapsHasText            bool
	HasJD, HasNotes, HasFit, HasGaps, HasResume, HasCoverLetter, HasSent bool
	Schema                                                               int
	URL, Closes, Fit                                                     string
	// Structured ratings are separate from the shared legacy scan format.
	Assessment    RoleAssessment `json:"-"`
	OwnerInterest Rating         `json:"-"`
	// AggregatorURL is the listing the ad was found on, when URL is the employer's own
	// posting.
	AggregatorURL                                          string `json:"-"`
	ResumeOnly                                             bool
	CoverLetterRequirement                                 string `json:"-"`
	ResumeAttachedPDF, ResumeAttachmentOutOfDate           bool   `json:"-"`
	CoverLetterAttachedPDF, CoverLetterAttachmentOutOfDate bool   `json:"-"`
	// Posted is the date the ad was posted (YYYY-MM-DD) and PostedLabel the label the
	// site showed for it ("14d ago"); either may be empty.
	Posted, PostedLabel string
	// Applicants is how many had applied when the Lead was found; nil when unknown.
	Applicants *int
	// Source is the Source registry name the Lead came from, such as linkedin.
	Source string
	// FilterReason names the Search rule that dismissed the Application, and FilterNote
	// its detail. FilterOverruled marks one the Owner restored: no rule dismisses it again.
	FilterReason, FilterNote string
	FilterOverruled          bool
	// FollowedUp is the day (YYYY-MM-DD) the Owner last followed up without a Status
	// change, or "". Follow-up due counts from it when it is later than the last change.
	FollowedUp string
	// NextStep is what the Owner does next and when (next_step), or nil. Contacts are the
	// people to write to (contacts, or the legacy contact). CloseReason is why a Rejected
	// or Withdrawn Application ended (close_reason), shown only while it is one.
	NextStep    *NextStep
	Contacts    []Contact
	CloseReason string
	AdFacts
	SalaryExpectation
	StatusLog               []StatusEntry
	AppliedDate, LastChange *StatusEntry
	Malformed               error `json:"-"`
}

// Filtered reports that a Search rule dismissed the Application and the Owner has not
// overruled it.
func (a Application) Filtered() bool {
	return a.Status == StatusDismissed && a.FilterReason != "" && !a.FilterOverruled
}

// RepeatedStatusEntries lists each status_log entry that appears more than once with
// the same Status and at, once each, in log order. Nothing appends such a repeat; one
// in the file was written by hand or by an older migration, and doctor names it.
func (a Application) RepeatedStatusEntries() []StatusEntry {
	type key struct{ status, at string }
	seen, named := map[key]bool{}, map[key]bool{}
	var repeated []StatusEntry
	for _, e := range a.StatusLog {
		k := key{e.Status, e.At}
		if seen[k] && !named[k] {
			named[k] = true
			repeated = append(repeated, e)
		}
		seen[k] = true
	}
	return repeated
}

// Unsent reports that the Application is still the Owner's to send: Lead, Shortlisted or Draft.
// Documents are prepared, built and dismissed only while it is.
func (a Application) Unsent() bool {
	return a.Status == StatusLead || a.Status == StatusShortlisted || a.Status == StatusDraft
}

// EverSent reports that the status_log shows the Application was sent at some time,
// whatever its Status is now: it holds an entry past Draft other than Dismissed. One moved
// to Applied by mistake and undone counts too, since the log keeps both entries.
func (a Application) EverSent() bool {
	return slices.ContainsFunc(a.StatusLog, func(e StatusEntry) bool {
		return SentStatus(e.Status)
	})
}

type StatusEntry struct {
	Status string
	At     string
	Approx bool
	// Corrects is the Status of the entry before, when that one was recorded by mistake and this
	// entry puts the Application back, or "". Counts and dates leave the mistake out
	// (reporting.EffectiveLog); the history keeps both.
	Corrects string
}

// appendHistory projects an already validated Status entry in history order.
func (a *Application) appendHistory(e StatusEntry) {
	a.StatusLog = append(a.StatusLog, e)
	a.Status = e.Status
	a.LastChange = &e
	if e.Status == StatusApplied && a.AppliedDate == nil {
		a.AppliedDate = &e
	}
}

type Store struct {
	// db is rolecall.sqlite, holding Applications and settings; nil until the Workspace is
	// imported (Imported).
	db *sql.DB
	// opened is the file db was opened from, nil when db is (database_file.go).
	opened *openedDatabase
	root   string
	files  FileSystem
	// lock is the Workspace lock every write takes (lock.go); locked marks a Store that
	// Exclusively handed out, which has it. The locks are pointers so that Exclusively and
	// Expect can hand out a Store that shares them rather than copying a lock.
	lock   *workspaceLock
	locked bool
	// attachMu is held while an attached file is looked up, opened, replaced or frozen, so in
	// this process none of them sees another half done. It is apart from lock because a read
	// takes it too, and a read never needs the Workspace lock.
	attachMu *sync.Mutex
	watches  *commitWatches
	// keepsPrevious marks a Store from KeepingPrevious, kept is who it tells, and own is what
	// this process wrote through one.
	keepsPrevious bool
	kept          func(string)
	own           *ownWrites
	// expect, when set by Expect, is the settings revision a screen read: a
	// settings write is refused when they no longer hold it.
	expect *Revision
	legacy bool // a folder opened before cutover
	// unrecorded is what was saved before this first open, when the database cannot say so.
	unrecorded *FirstOpen
	// tx, when set by inTx, is the transaction the settings are read and written in.
	tx *sql.Tx
	// activity is the Workspace's activity log, shared by every Store handed out.
	activity *activityLog
	// privacy is what the Owner must know about who can read the Workspace.
	privacy *privacyNotes
	// old is what is known of the files that the import read (old_records.go).
	old *oldRecords
	// cache holds stat-validated file digests and parsed fit.md gaps across Scans.
	cache *fileCache
	// actor is who the Profile versions written through this Store name (actor.go); ""
	// is the Owner.
	actor string
}

// Open inspects a Workspace without migrating it. Production writers use OpenWorkspace.
func Open(root string) (*Store, error) { return OpenWithFileSystem(root, nil) }

// OpenWithFileSystem opens a Workspace with an atomic publication filesystem.
func OpenWithFileSystem(root string, files FileSystem) (*Store, error) {
	s, err := openFolder(root, files)
	if err != nil {
		return nil, err
	}
	if _, err = os.Lstat(filepath.Join(s.root, databaseName)); errors.Is(err, os.ErrNotExist) {
		if s.noRecoveryFolder() {
			s.legacy = true
			return s, nil
		}
		return nil, errors.New("missing rolecall.sqlite. Open the Workspace in Rolecall to finish migration or restore a complete copy")
	}
	if err != nil {
		return nil, err
	}
	if err = s.openDatabase(false); err != nil {
		return nil, err
	}
	if err = s.settleDatabase(nil); err != nil {
		_ = s.db.Close()
		return nil, err
	}
	return s, nil
}

func openFolder(root string, files FileSystem) (*Store, error) {
	// Cleaned, so the root is a prefix of every path joined under it: "./ws" joins as "ws/…".
	root = filepath.Clean(root)
	if err := RefuseWSL(root); err != nil {
		return nil, err
	}
	info, err := os.Stat(root)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, &os.PathError{Op: "open", Path: root, Err: errors.New("Workspace is not a directory")}
	}
	return &Store{root: root, files: files, lock: newWorkspaceLock(root), attachMu: &sync.Mutex{}, watches: newCommitWatches(), privacy: &privacyNotes{}, old: &oldRecords{}, own: &ownWrites{sums: map[string][sha256.Size]byte{}},
		activity: &activityLog{path: filepath.Join(root, ActivityFile)}, cache: newFileCache()}, nil
}

// Scan reads every Application under jobs/ (the archive aside). A record that fails to
// parse comes back Malformed, so the rest still show. Any other failure (the database,
// a lock timeout, I/O) is returned: it is not one bad record.
func (s *Store) Scan() ([]Application, error) {
	if s.Imported() {
		return s.scanDatabase()
	}
	apps := []Application{}
	tracks, err := os.ReadDir(filepath.Join(s.root, "jobs"))
	if errors.Is(err, os.ErrNotExist) {
		return apps, nil
	}
	if err != nil {
		return nil, err
	}
	for _, track := range tracks {
		if !track.IsDir() || track.Name() == ArchiveDir {
			continue
		}
		folders, err := os.ReadDir(filepath.Join(s.root, "jobs", track.Name()))
		if err != nil {
			return nil, err
		}
		for _, folder := range folders {
			if !folder.IsDir() {
				continue
			}
			a, err := s.ScanFolder(filepath.Join(s.root, "jobs", track.Name(), folder.Name()))
			if err != nil {
				return nil, err
			}
			if a != nil {
				apps = append(apps, *a)
			}
		}
	}
	return apps, nil
}

// scanDatabase is Scan for a SQLite Workspace. It reads every record in one transaction
// with a fixed number of queries, then each folder's files, and gives what ScanFolder
// would for each folder in turn.
func (s *Store) scanDatabase() ([]Application, error) {
	records, sources, err := s.allApplicationRows()
	if err != nil {
		return nil, err
	}
	apps := make([]Application, 0, len(records))
	checkedParents := map[string]bool{}
	for _, r := range records {
		if invalidApplicationPath(r.folder) {
			return nil, fmt.Errorf("invalid Application path %q", r.folder)
		}
		folder := filepath.Join(s.root, r.folder)
		if s.ArchivedApplication(folder) {
			continue
		}
		parent := filepath.Dir(folder)
		if !checkedParents[parent] {
			if err := s.unlinked(parent); err != nil {
				return nil, err
			}
			checkedParents[parent] = true
		}
		if info, err := os.Lstat(folder); err == nil && info.Mode()&os.ModeSymlink != 0 {
			return nil, &os.PathError{Op: opWrite, Path: folder, Err: ErrLinked}
		} else if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		a := r.application(folder)
		if a.Malformed != nil {
			apps = append(apps, Application{Folder: folder, Schema: 1, Status: StatusLead, Malformed: a.Malformed})
			continue
		}
		a.Revision = applicationRecordRow{id: r.id, revision: r.revision, trackRevision: r.trackRevision}.revisionText()
		folderSources := sources[r.id]
		if folderSources == nil {
			folderSources = documentSources{}
		}
		if err := s.readFolderFrom(&a, folderSources); err != nil {
			return nil, err
		}
		apps = append(apps, a)
	}
	return apps, nil
}

// allApplicationRows reads every record, in folder order, and the documentSources of each.
func (s *Store) allApplicationRows() ([]*applicationColumnsRow, map[int64]documentSources, error) {
	tx, err := s.db.Begin()
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = tx.Rollback() }()
	rows, err := tx.Query(applicationSelect + " ORDER BY a.folder")
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = rows.Close() }()
	var records []*applicationColumnsRow
	byID := map[int64]*applicationColumnsRow{}
	dst := make([]any, 0, applicationScanCols)
	for rows.Next() {
		r, err := scanApplicationColumnsInto(rows, dst)
		if err != nil {
			return nil, nil, err
		}
		records = append(records, &r)
		byID[r.id] = &r
	}
	if err = rows.Err(); err != nil {
		return nil, nil, err
	}
	if err = loadChildren(tx, "", nil, func(id int64) *applicationColumnsRow { return byID[id] }); err != nil {
		return nil, nil, err
	}
	for _, r := range records {
		if err = r.checkNoHistory(tx); err != nil {
			return nil, nil, err
		}
	}
	sources, err := allDocumentSources(tx)
	return records, sources, err
}

// ScanFolder reads one Application folder as Scan does: nil when it holds no record, and
// a record that fails to parse (a *ParseError) comes back Malformed. Any other error is
// returned. A rescan after a write uses it, so the rows it gives match a full Scan's.
func (s *Store) ScanFolder(dir string) (*Application, error) {
	a, err := s.Rescan(dir)
	if parse, ok := errors.AsType[*ParseError](err); ok {
		// One unreadable record is one Malformed Application, not an empty Workspace.
		return &Application{Folder: dir, Schema: 1, Status: StatusLead, Malformed: parse}, nil
	}
	return a, err
}

// application is the one gate for folder-scoped methods: a folder is an Application
// only when it holds a meta.yml. A missing meta.yml returns os.ErrNotExist. Callers that
// need the parsed record use applicationRecord.
func (s *Store) application(folder string) error {
	if s.Imported() {
		_, err := s.readApplicationFile(folder)
		return err
	}
	if _, err := os.Stat(filepath.Join(folder, metaFile)); err != nil {
		return err
	}
	return nil
}

// applicationRecord is the gate every write uses: an archived or malformed Application is
// refused as an error.
func (s *Store) applicationRecord(folder string) error {
	_, err := s.writableApplication(folder)
	return err
}

// writableApplication is applicationRecord, also returning the Application it read.
func (s *Store) writableApplication(folder string) (Application, error) {
	if s.ArchivedApplication(folder) {
		return Application{}, errors.New("read-only archived Application")
	}
	a, err := s.readApplicationFile(folder)
	if err == nil && a.Malformed != nil {
		err = a.Malformed
	}
	return a, err
}

// readApplicationFile reads the Application at folder without refusing a malformed
// meta.yml. A missing meta.yml returns os.ErrNotExist.
func (s *Store) readApplicationFile(folder string) (Application, error) {
	if s.Imported() {
		r, err := s.applicationRow(folder)
		return r.app, err
	}
	path := filepath.Join(folder, metaFile)
	b, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return Application{}, err
	}
	if err != nil {
		// Before import the file is the record, so an unreadable one is one bad record.
		return Application{}, &ParseError{Path: path, Reason: err}
	}
	a := readApplication(folder, b)
	a.Revision = string(revisionOf(b))
	if a.Malformed == nil && len(a.StatusLog) == 0 {
		sent, err := holdsFile(filepath.Join(folder, sentDir))
		if err == nil && sent {
			err = errLostHistory
		}
		if err != nil {
			a.Malformed = &ParseError{Path: path, Reason: err}
		}
	}
	return a, nil
}

// holdsFile reports whether there is anything but folders at dir or in it.
func holdsFile(dir string) (bool, error) {
	found := false
	err := filepath.WalkDir(dir, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		found = true
		return filepath.SkipAll
	})
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	return found, err
}

func (s *Store) Rescan(dir string) (*Application, error) {
	a, err := s.readApplicationFile(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err = s.readFolder(&a); err != nil {
		return nil, err
	}
	return &a, nil
}

// Imported reports that the Workspace is in rolecall.sqlite, not still in its old files.
// Only an imported Workspace holds Document history, Profile history, assessments,
// Application events and Track discovery settings.
func (s *Store) Imported() bool { return s.db != nil }

// Root is the Workspace folder.
func (s *Store) Root() string { return s.root }
