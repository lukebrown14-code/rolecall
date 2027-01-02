package store

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// sentFiles are the Application files frozen into sent/ when it is first created.
var sentFiles = []string{resumeFile, coverLetterFile, jdFile, fitFile, gapsFile, answersFile}

// sentStagingPrefix names the folder sent/ is built in before it is renamed into place.
// One left behind by a crash is never read and may be deleted.
const sentStagingPrefix = "sent.tmp-"

// MoveResult says what Move did: Wrote that a Status entry was appended, MadeSent that this move
// created sent/, KeptSent that a move to Applied found a sent/ with the same documents and left
// it, and SetAside the folder that a different one was renamed to.
type MoveResult struct {
	Wrote, MadeSent, KeptSent bool
	SetAside                  string
	recorded                  bool // the sent/ kept had no records until this move
	dated                     bool // the entry has the day it was sent, not the time of the move
}

// MoveDetails is what a move to Applied can also record.
type MoveDetails struct {
	// ApplicationID is the employer's reference, for the manifest of the sent/ it makes.
	ApplicationID string
	// SentOn is the earlier day it was sent, YYYY-MM-DD, as the date of the entry. "" and today
	// are the time of the move.
	SentOn string
}

// ErrSentOn reports a day that an Application cannot have been sent on.
var ErrSentOn = errors.New("the day it was sent must be a real day, and not after today")

// sentOn is the day to date the entry with, "" for the time of the move.
func (d MoveDetails) sentOn(status string, at time.Time) (string, error) {
	if d.SentOn == "" {
		return "", nil
	}
	day, ok := parseDateOnly(d.SentOn)
	if today := Today(at); !ok || status != StatusApplied || day.After(today) {
		return "", ErrSentOn
	} else if day.Equal(today) {
		return "", nil
	}
	return d.SentOn, nil
}

// ErrNoNewSent reports an application ID that no sent/ would record.
var ErrNoNewSent = errors.New("the application ID cannot be recorded: this move makes no new sent/")

// Move changes an Application’s Status for the Desktop app and MCP. Moving to Applied first
// freezes sent/, then appends the entry, so a failed copy moves nothing and a retry starts
// clean. A sent/ already there stays when it has the same documents, and is otherwise renamed to
// sent.earlier-<date>/ first; if the append then fails it is put back, and the new copy is kept as
// sent.unfinished-<date>/. An Application already at status is left as it is, sent/ and all: an
// Applied one without sent/ (imported, say) is not frozen from today's files.
// The append keeps AppendStatus's guard against a record changed by another writer.
func (s *Store) Move(folder, status string, at time.Time) (MoveResult, error) {
	return s.MoveWith(folder, status, at, MoveDetails{})
}

// MoveWith is Move, also recording d. Given an application ID, a move to Applied always makes one, and any other move is refused
// with ErrNoNewSent before anything is written, so the ID is never silently dropped.
func (s *Store) MoveWith(folder, status string, at time.Time, d MoveDetails) (MoveResult, error) {
	return writing(s, func(s *Store) (MoveResult, error) { return s.move(folder, status, at, d) })
}

func (s *Store) move(folder, status string, at time.Time, d MoveDetails) (MoveResult, error) {
	var r MoveResult
	if !validStatus(status) {
		return r, fmt.Errorf("invalid Status %q", status)
	}
	on, err := d.sentOn(status, at)
	if err != nil {
		return r, err
	}
	a, err := s.writableApplication(folder)
	if err != nil {
		return r, err
	}
	if d.ApplicationID != "" && (a.Status == status || status != StatusApplied) {
		return r, ErrNoNewSent
	}
	if a.Status == status {
		return r, nil
	}
	if status != StatusApplied {
		r.Wrote, err = s.AppendStatus(folder, status, at)
		return r, err
	}
	r, packet, err := s.publishSent(folder, at, d.ApplicationID)
	if err != nil {
		return MoveResult{}, err
	}
	r.dated = on != ""
	was, err := s.sentStateOf(folder)
	if err == nil {
		// Only this and a confirmed submission record what is in sent/ as sent.
		r.Wrote, err = s.editRecord(folder, "", datedStatus(status, on, at), func(tx *sql.Tx) error {
			return s.registerPacket(tx, folder, packet)
		})
	}
	if err != nil {
		moved, unknown := false, error(nil)
		if was.digests != nil {
			moved, unknown = s.committed(folder, was.moved(status, packet))
		}
		if unknown != nil {
			// Neither is touched: the next open goes by what the database has.
			return MoveResult{}, errors.Join(err, unknown)
		}
		if !moved {
			return MoveResult{}, errors.Join(err, s.unpublishSent(folder, r, at))
		}
		s.opened.keptAnyway(err)
		r.Wrote = true
	}
	return r, nil
}

// RecordSent freezes a copy of what was sent into the Application's sent/ folder:
// whichever of resume.md, cover-letter.md, jd.md, fit.md, gaps.md, answers.md and
// the newest built PDF of each Document, other unclassified PDFs and the files the Owner
// attached. Only regular files are copied. The form record, when there is one, is written
// beside them as text, and manifest.yml lists them all. An existing sent/ is never touched, so repeat calls are no-ops.
func (s *Store) RecordSent(folder string) error {
	return s.exclusively(func(s *Store) error {
		a, err := s.writableApplication(folder)
		if err != nil {
			return err
		}
		if len(a.StatusLog) == 0 {
			// Submitted files with no Status history are a broken record.
			return errors.New("this Application has no Status history: move it to Applied, which also records what was sent")
		}
		if there, err := lexists(filepath.Join(folder, sentDir)); err != nil || there {
			return err
		}
		at := time.Now()
		r, packet, err := s.publishSent(folder, at, "")
		if err != nil {
			return err
		}
		if err := s.registerSent(folder, packet); err != nil {
			return errors.Join(err, s.unpublishSent(folder, r, at))
		}
		return nil
	})
}

// publishSent makes sent/ from the Application's documents now, or keeps one that has the same. It
// returns what is to be recorded of it, if anything. The copy is built in a sent.tmp-* folder beside
// it and renamed to sent/ only when whole, so a failure leaves everything as it was. The caller has
// the Workspace lock.
func (s *Store) publishSent(folder string, at time.Time, applicationID string) (r MoveResult, packet map[string]frozenFile, err error) {
	a, err := s.writableApplication(folder)
	if err != nil {
		return r, nil, err
	}
	if a.SubmissionState != "" {
		return r, nil, ErrSubmission
	}
	// A program that stopped while it saved a file has it in a hold, and it would be missing from sent/.
	s.settleHoldsUnder(folder)
	records, err := sentRecords(s.db, s.relativePath(folder))
	if err != nil || len(records) != 1 {
		return r, nil, errors.Join(err, s.applicationRecord(folder))
	}
	record := records[0]
	look, err := s.repairSent(record, false)
	if err != nil {
		return r, nil, err
	}
	sent := filepath.Join(folder, sentDir)
	info, err := os.Lstat(sent)
	there := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return r, nil, err
	}
	if there && !info.IsDir() {
		return r, nil, notSentFolder(sent)
	}
	staging, err := s.mkdirStaging(folder)
	if err != nil {
		return r, nil, err
	}
	published := false
	defer func() {
		if !published {
			_ = s.fs().RemoveAll(staging)
		}
	}()
	copies, err := s.fillSent(folder, staging)
	if err != nil {
		return r, nil, err
	}
	if there && applicationID == "" {
		now, err := readSent(staging)
		if err != nil {
			return r, nil, err
		}
		if was, err := readSent(sent); err == nil && sameSent(sent, was, now, record.digests[sentDir]) {
			if record.digests[sentDir] != nil {
				was = nil // its records stay
			}
			return MoveResult{KeptSent: true, recorded: was != nil}, was, nil
		}
	}
	err = s.writeManifest(folder, staging, at, applicationID, copies)
	if err == nil {
		err = s.confirmSent(staging)
	}
	if err != nil {
		return r, nil, err
	}
	if packet, err = readSent(staging); err != nil {
		return r, nil, err
	}
	if there, err = s.clearSent(folder, record, look, there); err != nil {
		return r, nil, err
	}
	if there {
		if r.SetAside, err = s.setAsideSent(folder, sentEarlierPrefix, at); err != nil {
			return r, nil, err
		}
		if slices.Contains(look.wrong, sentDir) {
			s.noteWrong(record.folder, r.SetAside, record.digests[sentDir]) // its files belong there now
		}
	}
	// A rename onto an existing empty folder would replace it, so look once more.
	if exists, lost := lexists(sent); lost != nil {
		err = lost
	} else if exists {
		err = &os.PathError{Op: opWrite, Path: sent, Err: os.ErrExist}
	} else if err = s.fs().Rename(staging, sent); err == nil {
		published, r.MadeSent = true, true
		err = s.flushSent(folder)
	}
	if err != nil {
		return MoveResult{}, nil, errors.Join(err, s.unpublishSent(folder, r, at))
	}
	return r, packet, nil
}

// clearSent makes sure that no record of sent/ is left where a new copy goes. Records whose files are
// in another folder that has none move there. Any others go aside with sent/, for which a missing
// sent/ is made, empty. It reports whether there is a sent/ to set aside.
func (s *Store) clearSent(folder string, r *sentRecord, look sentLook, there bool) (bool, error) {
	if r.digests[sentDir] == nil {
		return there, nil
	}
	if to := look.unclear[sentDir]; to != "" && r.looseIn(to) {
		tx, err := s.db.Begin()
		if err != nil {
			return there, err
		}
		defer func() { _ = tx.Rollback() }()
		if err := s.recordSentAt(tx, folder, sentRename{sentDir, to}); err != nil {
			return there, err
		}
		return there, tx.Commit()
	}
	if there {
		return true, nil
	}
	return true, s.fs().Mkdir(filepath.Join(folder, sentDir), privateDirMode)
}

// fillSent copies the sent files from folder into dir and returns what it copied.
func (s *Store) fillSent(folder, dir string) ([]sentCopy, error) {
	var copies []sentCopy
	add := func(path string) error {
		size, copied, err := s.copyIfPresent(filepath.Join(folder, path), filepath.Join(dir, path))
		if copied {
			copies = append(copies, sentCopy{path, size})
		}
		return err
	}
	for _, name := range sentFiles {
		if err := add(name); err != nil {
			return nil, err
		}
	}
	form, err := s.addSentForm(folder, dir)
	if err != nil {
		return nil, err
	}
	copies = append(copies, form...)
	entries, err := os.ReadDir(filepath.Join(folder, outDir))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	var builds Application
	resume, letter, err := builds.readBuiltPDFs(entries)
	if err != nil {
		return nil, err
	}
	builds.currentResumePDF, builds.currentLetterPDF = resume.name, letter.name
	pdfs := builds.PDFsToFreeze()
	if len(pdfs) > 0 {
		if err := s.fs().Mkdir(filepath.Join(dir, outDir), privateDirMode); err != nil {
			return nil, err
		}
	}
	for _, name := range pdfs {
		if err := add(filepath.Join(outDir, name)); err != nil {
			return nil, err
		}
	}
	attached, err := s.freezeAttached(folder, dir)
	return append(copies, attached...), err
}

// freezeAttached copies the files the Owner attached into dir/attached/. Unlike the rest, one
// that goes missing meanwhile is an error: something else took it away, and sent/ would
// say nothing was attached.
func (s *Store) freezeAttached(folder, dir string) ([]sentCopy, error) {
	s.attachMu.Lock()
	defer s.attachMu.Unlock()
	var copies []sentCopy
	for _, document := range attachedDocuments {
		a, from, err := attachedTo(folder, document)
		if err != nil {
			return nil, err
		}
		if a == nil {
			continue
		}
		to, err := realDir(dir, s.fs(), attachedDir, document)
		if err != nil {
			return nil, err
		}
		size, copied, err := s.copyIfPresent(filepath.Join(from, a.Name), filepath.Join(to, a.Name))
		if err != nil {
			return nil, err
		}
		if !copied {
			return nil, ErrAttachedChanged
		}
		copies = append(copies, sentCopy{filepath.Join(attachedDir, document, a.Name), size})
	}
	return copies, nil
}

// mkdirStaging creates an empty, private sent.tmp-<random> folder in folder.
func (s *Store) mkdirStaging(folder string) (string, error) {
	const attempts, randomBytes = 10, 4
	for range attempts {
		b := make([]byte, randomBytes)
		_, _ = rand.Read(b)
		dir := filepath.Join(folder, sentStagingPrefix+hex.EncodeToString(b))
		err := s.fs().Mkdir(dir, privateDirMode)
		if err == nil {
			return dir, nil
		}
		if !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
	return "", fmt.Errorf("no free %s* name in %s", sentStagingPrefix, folder)
}

// lexists reports whether path exists, without following a symlink.
func lexists(path string) (bool, error) {
	_, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// copyIfPresent copies a regular file byte for byte with its Owner's permission bits,
// returning its size; a missing file or anything else (a symlink above all) is skipped.
// Group and other bits are dropped: a draft a Harness wrote under a loose umask is still
// frozen private.
func (s *Store) copyIfPresent(from, to string) (size int, copied bool, err error) {
	info, err := os.Lstat(from)
	if errors.Is(err, os.ErrNotExist) {
		return 0, false, nil
	}
	if err != nil {
		return 0, false, err
	}
	if !info.Mode().IsRegular() {
		return 0, false, nil
	}
	data, err := readRegular(from)
	if err != nil {
		return 0, false, err
	}
	if err := s.writePreservingMode(to, data, info.Mode().Perm()&^othersBits); err != nil {
		return 0, false, err
	}
	return len(data), true, nil
}
