package store

import (
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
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
	return s.MoveWithID(folder, status, at, "")
}

// MoveWithID is Move, also recording the employer's application ID in the manifest of the
// sent/ it makes. Given an ID, a move to Applied always makes one, and any other move is refused
// with ErrNoNewSent before anything is written, so the ID is never silently dropped.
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
	if applicationID != "" && (a.Status == status || status != StatusApplied) {
		return r, ErrNoNewSent
	}
	if a.Status == status {
		return r, nil
	}
	if status == StatusApplied {
		if r, err = s.publishSent(folder, at, applicationID); err != nil {
			return MoveResult{}, err
		}
	}
	wrote, err := s.AppendStatus(folder, status, at)
	if err != nil || !wrote {
		moved, back := s.unpublishSent(folder, r, at)
		if !moved {
			return MoveResult{}, joined(err, back)
		}
	}
	r.Wrote = true
	return r, nil
}

// RecordSent freezes a copy of what was sent into the Application's sent/ folder:
// whichever of resume.md, cover-letter.md, jd.md, fit.md, gaps.md, answers.md and
// out/*.pdf exist as regular files (a symlink is not the harness's file and is left out,
// as readRegular refuses it), and the files the Owner attached, with a manifest.yml
// listing them all. An existing sent/ is never touched, so repeat calls are no-ops.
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
		r, err := s.publishSent(folder, at, "")
		if err != nil {
			return err
		}
		if err := s.registerSent(folder); err != nil {
			_, back := s.unpublishSent(folder, r, at)
			return joined(err, back)
		}
		return nil
	})
}

// publishSent makes sent/ from the Application's documents now, or keeps one that has the same.
// The copy is built in a sent.tmp-* folder beside it and renamed to sent/ only when whole, so a
// failure leaves everything as it was. The caller has the Workspace lock.
func (s *Store) publishSent(folder string, at time.Time, applicationID string) (r MoveResult, err error) {
	a, err := s.writableApplication(folder)
	if err != nil {
		return r, err
	}
	if a.SubmissionState != "" {
		return r, ErrSubmission
	}
	if err := s.repairSentIn(folder); err != nil {
		return r, err
	}
	sent := filepath.Join(folder, sentDir)
	info, err := os.Lstat(sent)
	there := err == nil
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return r, err
	}
	if there && !info.IsDir() {
		return r, notSentFolder(sent)
	}
	staging, err := s.mkdirStaging(folder)
	if err != nil {
		return r, err
	}
	published := false
	defer func() {
		if !published {
			_ = s.fs().RemoveAll(staging)
		}
	}()
	copies, err := s.fillSent(folder, staging)
	if err != nil {
		return r, err
	}
	if there && applicationID == "" {
		if same, err := s.sameSent(folder, staging); err != nil || same {
			return MoveResult{KeptSent: same}, err
		}
	}
	if err := s.writeManifest(folder, staging, at, applicationID, copies); err != nil {
		return r, err
	}
	if there {
		if r.SetAside, err = s.setAsideSent(folder, sentEarlierPrefix, at); err != nil {
			return r, err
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
		_, back := s.unpublishSent(folder, r, at)
		return MoveResult{}, joined(err, back)
	}
	return r, nil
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
	for _, e := range entries {
		// The entry's type is the link's own, so a symlinked PDF is not followed.
		if e.Type().IsRegular() && filepath.Ext(e.Name()) == pdfExt {
			pdfs = append(pdfs, e.Name())
		}
	}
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
