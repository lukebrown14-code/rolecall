package store

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// sentFiles are the Application files frozen into sent/ when it is first created.
var sentFiles = []string{resumeFile, coverLetterFile, jdFile, fitFile, gapsFile, "answers.md"}

// sentStagingPrefix names the folder sent/ is built in before it is renamed into place.
// One left behind by a crash is never read and may be deleted.
const sentStagingPrefix = "sent.tmp-"

// MoveResult says what Move did: Wrote that a Status entry was appended, MadeSent that
// this move created sent/ (an undo sets aside only a sent/ its move made), KeptSent that
// a move to Applied found a sent/ already there and left it.
type MoveResult struct {
	Wrote, MadeSent, KeptSent bool
}

// ErrNoNewSent reports an application ID that no sent/ would record.
var ErrNoNewSent = errors.New("the application ID cannot be recorded: this move makes no new sent/, and an existing one is never rewritten")

// Move changes an Application’s Status for the Desktop app and MCP. Moving to Applied
// first freezes sent/ (when there is none), then appends the entry, so a failed copy
// moves nothing and a retry starts clean; if the append then fails, the sent/ this move
// made is removed again. An Application already at status is left as it is, sent/ and
// all: an Applied one without sent/ (imported, say) is not frozen from today's files.
// The append keeps AppendStatus's guard against a record changed by another writer;
// if that writer moved it to status first, the sent/ made here is removed too.
func (s *Store) Move(folder, status string, at time.Time) (MoveResult, error) {
	return s.MoveWithID(folder, status, at, "")
}

// MoveWithID is Move, also recording the employer's application ID in the manifest of the
// sent/ it makes. Given an ID, a move that would make no sent/ is refused with
// ErrNoNewSent before anything is written, so the ID is never silently dropped.
func (s *Store) MoveWithID(folder, status string, at time.Time, applicationID string) (MoveResult, error) {
	return writing(s, func(s *Store) (MoveResult, error) { return s.move(folder, status, at, applicationID) })
}

func (s *Store) move(folder, status string, at time.Time, applicationID string) (MoveResult, error) {
	var r MoveResult
	if !validStatus(status) {
		return r, fmt.Errorf("invalid Status %q", status)
	}
	a, err := s.writableApplication(folder)
	if err != nil {
		return r, err
	}
	if applicationID != "" {
		kept, err := lexists(filepath.Join(folder, sentDir))
		if err != nil {
			return r, err
		}
		if kept || a.Status == status || status != StatusApplied {
			return r, ErrNoNewSent
		}
	}
	if a.Status == status {
		return r, nil
	}
	if status == StatusApplied {
		made, err := s.recordSent(folder, at, applicationID)
		if err != nil {
			return r, err
		}
		if !made && applicationID != "" {
			return r, ErrNoNewSent // another writer froze it just now
		}
		r.MadeSent, r.KeptSent = made, !made
	}
	wrote, err := s.AppendStatus(folder, status, at)
	if err != nil || !wrote {
		if r.MadeSent {
			_ = s.fs().RemoveAll(filepath.Join(folder, sentDir))
		}
		return MoveResult{}, err
	}
	r.Wrote = true
	return r, nil
}

// RecordSent freezes a copy of what was sent into the Application's sent/ folder:
// whichever of resume.md, cover-letter.md, jd.md, fit.md, gaps.md, answers.md and
// the newest built PDF of each Document, other unclassified PDFs and the files the Owner
// attached. Only regular files are copied, with a manifest.yml
// listing them all. An existing sent/ is never touched, so repeat calls are no-ops.
func (s *Store) RecordSent(folder string) error {
	return s.exclusively(func(s *Store) error {
		made, err := s.recordSent(folder, time.Now(), "")
		if made {
			if err = s.registerSent(folder); err != nil {
				_ = s.fs().RemoveAll(filepath.Join(folder, sentDir))
			}
		}
		return err
	})
}

// recordSent is RecordSent, also reporting whether it created sent/. The copy is built
// in a sent.tmp-* folder beside it and renamed to sent/ only when whole, so a failure
// leaves no sent/ (and no staging folder) and the next call starts again. The caller has
// the Workspace lock.
func (s *Store) recordSent(folder string, at time.Time, applicationID string) (bool, error) {
	a, err := s.writableApplication(folder)
	if err != nil {
		return false, err
	}
	if a.SubmissionState != "" {
		return false, ErrSubmission
	}
	sent := filepath.Join(folder, sentDir)
	if exists, err := lexists(sent); err != nil || exists {
		return false, err
	}
	staging, err := s.mkdirStaging(folder)
	if err != nil {
		return false, err
	}
	copies, err := s.fillSent(folder, staging)
	if err == nil {
		err = s.writeManifest(folder, staging, at, applicationID, copies)
	}
	if err != nil {
		_ = s.fs().RemoveAll(staging)
		return false, err
	}
	// A rename onto an existing empty folder would replace it, so look once more.
	if exists, err := lexists(sent); err != nil || exists {
		_ = s.fs().RemoveAll(staging)
		return false, err
	}
	if err := s.fs().Rename(staging, sent); err != nil {
		_ = s.fs().RemoveAll(staging)
		if exists, _ := lexists(sent); exists {
			return false, nil // another writer froze it first
		}
		return false, err
	}
	// Best effort: the copy is whole; this only makes the rename durable.
	_ = s.fs().SyncDir(folder)
	return true, nil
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
	entries, err := os.ReadDir(filepath.Join(folder, outDir))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	var pdfs []string
	var resume, letter newestPDF
	for _, e := range entries {
		// The entry's type is the link's own, so a symlinked PDF is not followed.
		name := e.Name()
		if !e.Type().IsRegular() || filepath.Ext(name) != pdfExt {
			continue
		}
		var latest *newestPDF
		switch {
		case pdfOf(name, AttachedResume):
			latest = &resume
		case pdfOf(name, AttachedCoverLetter):
			latest = &letter
		default:
			pdfs = append(pdfs, name)
			continue
		}
		info, err := e.Info()
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		latest.see(name, info.ModTime())
	}
	for _, pdf := range []newestPDF{resume, letter} {
		if pdf.name != "" {
			pdfs = append(pdfs, pdf.name)
		}
	}
	slices.Sort(pdfs)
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

// SetAsideSent renames an Application's sent/ to sent.undone-<date>/ (with -2, -3… when
// that name is taken), for an undone move to Applied whose RecordSent made it: a later
// real Apply then freezes a fresh sent/, instead of the mistaken move's copy standing as
// what was sent. Nothing is deleted. It returns the new folder name.
func (s *Store) SetAsideSent(folder string, at time.Time) (string, error) {
	return writing(s, func(s *Store) (string, error) {
		if err := s.applicationRecord(folder); err != nil {
			return "", err
		}
		base := "sent.undone-" + at.Format("2006-01-02")
		name := base
		for n := 2; ; n++ {
			if _, err := os.Lstat(filepath.Join(folder, name)); errors.Is(err, os.ErrNotExist) {
				break
			} else if err != nil {
				return "", err
			}
			name = fmt.Sprintf("%s-%d", base, n)
		}
		if err := s.fs().Rename(filepath.Join(folder, sentDir), filepath.Join(folder, name)); err != nil {
			return "", err
		}
		old := s.relativePath(filepath.Join(folder, sentDir)) + "/"
		next := s.relativePath(filepath.Join(folder, name)) + "/"
		if _, err := s.db.Exec("UPDATE application_sent_files SET path=?||substr(path,length(?)+1) WHERE instr(path,?)=1", next, old, old); err != nil {
			return "", errors.Join(err, s.fs().Rename(filepath.Join(folder, name), filepath.Join(folder, sentDir)))
		}
		return name, nil
	})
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
