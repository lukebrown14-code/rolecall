package store

import (
	"bytes"
	"crypto/rand"
	"database/sql"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	submissionConfirm  = "confirm"
	SubmissionPrepared = "prepared"
	SubmissionVerify   = "verify"
	submissionIdle     = "idle"
	submissionPrefix   = ".submission-"
	receiptLimit       = 512
)

const submissionSchema = `
CREATE TABLE IF NOT EXISTS browser_submissions (
 application_id INTEGER PRIMARY KEY REFERENCES applications(id),
 attempt TEXT NOT NULL UNIQUE,
 revision INTEGER NOT NULL,
 state TEXT NOT NULL CHECK(state IN ('prepared','verify')),
 resume BLOB NOT NULL CHECK(length(resume)=32),
 letter BLOB CHECK(length(letter)=32),
 manifest BLOB CHECK(length(manifest)=32)
) STRICT;
`

type SubmissionRequest struct {
	Action         string `json:"action" jsonschema:"status, prepare, cancel, approve, confirm or not_received"`
	Attempt        string `json:"attempt,omitempty"`
	Approved       bool   `json:"approved,omitempty" jsonschema:"Owner explicitly approved this exact final form and uploads"`
	Confirmed      bool   `json:"confirmed,omitempty" jsonschema:"verified the employer outcome for confirm or not_received"`
	Receipt        string `json:"receipt,omitempty"`
	AttachedResume bool   `json:"attached_resume,omitempty" jsonschema:"prepare using the attached Resume PDF instead of a build"`
	AttachedLetter bool   `json:"attached_letter,omitempty" jsonschema:"prepare using the attached Cover letter PDF instead of a build"`
}
type Submission struct {
	State   string `json:"state"`
	Attempt string `json:"attempt,omitempty"`
	Resume  string `json:"resume,omitempty"`
	Letter  string `json:"letter,omitempty"`
}

var ErrSubmission = errors.New("submission refused: check status, current PDFs, attempt and explicit approval or verified outcome before proceeding")

// BrowserSubmission never contacts an employer. Persist verify BEFORE granting a
// single click so even a lost response or interrupted browser requires reconciliation.
func (s *Store) BrowserSubmission(folder string, in SubmissionRequest) (Submission, error) {
	return writing(s, func(s *Store) (Submission, error) {
		if s.ArchivedApplication(folder) {
			return Submission{}, ErrSubmission
		}
		r, err := s.applicationRow(folder)
		if err != nil {
			return Submission{}, err
		}
		cur, err := s.currentSubmission(r.id)
		if err != nil {
			return cur.Submission, err
		}
		if in.Action == "status" {
			if r.app.EverSent() {
				cur.State = "applied"
			}
			return cur.Submission, nil
		}
		if !r.app.Unsent() || r.app.EverSent() {
			return cur.Submission, ErrSubmission
		}
		if in.Action == "prepare" && cur.State == submissionIdle && in.Attempt == "" {
			return s.prepareSubmission(r, in)
		}
		if err := checkAttempt(folder, in, cur); err != nil {
			return cur.Submission, err
		}
		return s.advanceSubmission(folder, r, in, cur)
	})
}

// pendingSubmission is an Application's attempt as browser_submissions holds it: idle
// when there is none.
type pendingSubmission struct {
	Submission
	revision                 int64
	resume, letter, manifest []byte
}

// currentSubmission reads the attempt of the Application with SQLite id.
func (s *Store) currentSubmission(id int64) (pendingSubmission, error) {
	var p pendingSubmission
	err := s.db.QueryRow("SELECT attempt,state,revision,resume,letter,manifest FROM browser_submissions WHERE application_id=?", id).
		Scan(&p.Attempt, &p.State, &p.revision, &p.resume, &p.letter, &p.manifest)
	if errors.Is(err, sql.ErrNoRows) {
		p.State = submissionIdle
		return p, nil
	}
	return p, err
}

// checkAttempt refuses a request that names another attempt than the pending one, a step
// after the packet was recorded other than confirm, and a sent folder no confirmation made.
func checkAttempt(folder string, in SubmissionRequest, cur pendingSubmission) error {
	if in.Attempt == "" || in.Attempt != cur.Attempt || filepath.Base(cur.Attempt) != cur.Attempt {
		return ErrSubmission
	}
	if cur.manifest != nil && in.Action != submissionConfirm {
		return ErrSubmission
	}
	if exists, err := lexists(filepath.Join(folder, sentDir)); err != nil || exists && cur.manifest == nil {
		return ErrSubmission
	}
	return nil
}

// advanceSubmission takes the pending attempt one step: approve grants the single click,
// confirm records the Application as sent, and cancel or not_received discards it.
func (s *Store) advanceSubmission(folder string, r applicationRecordRow, in SubmissionRequest, cur pendingSubmission) (Submission, error) {
	dir := filepath.Join(folder, submissionPrefix+cur.Attempt)
	switch in.Action {
	case "cancel":
		if cur.State != SubmissionPrepared {
			return cur.Submission, ErrSubmission
		}
	case "not_received":
		if cur.State != SubmissionVerify || !in.Confirmed {
			return cur.Submission, ErrSubmission
		}
	case "approve":
		if cur.State != SubmissionPrepared || !in.Approved || cur.revision != r.revision {
			return cur.Submission, ErrSubmission
		}
		return s.approveSubmission(dir, r, cur)
	case submissionConfirm:
		if cur.State != SubmissionVerify || !in.Confirmed || len(in.Receipt) > receiptLimit || strings.ContainsAny(in.Receipt, "\r\n\x00") {
			return cur.Submission, ErrSubmission
		}
		if err := s.confirmSubmission(folder, dir, in, cur.resume, cur.letter, cur.manifest, r.id); err != nil {
			return cur.Submission, err
		}
		return Submission{State: "applied"}, nil
	default:
		return cur.Submission, ErrSubmission
	}
	return s.discardSubmission(dir, r.id, cur)
}

// approveSubmission checks the PDFs are still the prepared ones and records verify before
// the browser may click once.
func (s *Store) approveSubmission(dir string, r applicationRecordRow, cur pendingSubmission) (Submission, error) {
	if err := s.checkSubmissionSources(r.app, cur.resume, cur.letter); err != nil {
		return cur.Submission, err
	}
	if _, err := submissionCopies(dir, cur.resume, cur.letter); err != nil {
		return cur.Submission, err
	}
	_, err := s.db.Exec("UPDATE browser_submissions SET state='verify' WHERE application_id=?", r.id)
	return Submission{State: "submit_once", Attempt: cur.Attempt}, err
}

// discardSubmission ends the attempt without a send: its row and its copies go.
func (s *Store) discardSubmission(dir string, id int64, cur pendingSubmission) (Submission, error) {
	if _, err := submissionCopies(dir, cur.resume, cur.letter); err != nil {
		return cur.Submission, err
	}
	if _, err := s.db.Exec("DELETE FROM browser_submissions WHERE application_id=?", id); err != nil {
		return cur.Submission, err
	}
	return Submission{State: submissionIdle}, s.fs().RemoveAll(dir)
}

func (s *Store) prepareSubmission(r applicationRecordRow, in SubmissionRequest) (Submission, error) {
	a := r.app
	var out Submission
	if err := s.readFolder(&a); err != nil {
		return out, err
	}
	if exists, err := lexists(filepath.Join(a.Folder, sentDir)); err != nil || exists || a.Documents != DocsReady || a.ResumeOnly && in.AttachedLetter {
		return out, ErrSubmission
	}
	out.Attempt = rand.Text()
	dir := filepath.Join(a.Folder, submissionPrefix+out.Attempt)
	if err := s.fs().Mkdir(dir, privateDirMode); err != nil {
		return out, err
	}
	done := false
	defer func() {
		if !done {
			_ = s.fs().RemoveAll(dir)
		}
	}()
	dest, err := realDir(dir, s.fs(), outDir)
	if err != nil {
		return out, err
	}
	stage := func(fallback, doc, built string, stale, attached, valid bool) (string, []byte, error) {
		from := filepath.Join(a.Folder, outDir, built)
		if attached {
			file, base, err := attachedTo(a.Folder, doc)
			if err != nil || file == nil || !valid {
				return "", nil, ErrSubmission
			}
			from = filepath.Join(base, file.Name)
		} else if built == "" || stale {
			return "", nil, ErrSubmission
		}
		data, err := readRegular(from)
		if err != nil {
			return "", nil, err
		}
		if !bytes.HasPrefix(data, []byte("%PDF-")) || !bytes.HasSuffix(bytes.TrimSpace(data), []byte("%%EOF")) {
			return "", nil, ErrSubmission
		}
		path := filepath.Join(dest, uploadName(filepath.Base(from), doc, fallback))
		return path, sumDocument(data), s.atomicWrite(path, data, privateFileMode)
	}
	var resume, letter []byte
	out.Resume, resume, err = stage("Resume.pdf", AttachedResume, a.currentResumePDF, a.ResumeOutOfDate, in.AttachedResume, a.resumeAttachmentCurrent())
	if err != nil {
		return out, err
	}
	if !a.ResumeOnly {
		out.Letter, letter, err = stage("Cover Letter.pdf", AttachedCoverLetter, a.currentLetterPDF, a.CoverLetterOutOfDate, in.AttachedLetter, a.coverLetterAttachmentCurrent())
		if err != nil {
			return out, err
		}
	}
	out.State = SubmissionPrepared
	_, err = s.db.Exec("INSERT INTO browser_submissions(application_id,attempt,revision,state,resume,letter) VALUES(?,?,?,?,?,?)", r.id, out.Attempt, r.revision, out.State, resume, letter)
	done = err == nil
	return out, err
}

// uploadName is the name the employer sees: the PDF's own when it says which one Document
// it is, or else fallback.
func uploadName(name, document, fallback string) string {
	for _, d := range attachedDocuments {
		if pdfOf(name, d) != (d == document) {
			return fallback
		}
	}
	return name
}

// submissionCopies is the staged PDFs, refusing any file that is not one of them. Their
// names vary, so each is known by "Cover Letter" in its name and by its digest.
func submissionCopies(dir string, resume, letter []byte) ([]sentCopy, error) {
	base, err := realDir(filepath.Dir(dir), nil, filepath.Base(dir), outDir)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		if entry.Name() != outDir && (entry.Name() != sentManifest || !entry.Type().IsRegular()) {
			return nil, ErrSubmission
		}
	}
	files, err := os.ReadDir(base)
	if err != nil {
		return nil, err
	}
	var copies []sentCopy
	for _, file := range files {
		want := &resume
		if pdfOf(file.Name(), AttachedCoverLetter) {
			want = &letter
		}
		data, err := readRegular(filepath.Join(base, file.Name()))
		if err != nil {
			return nil, err
		}
		if *want == nil || !bytes.Equal(sumDocument(data), *want) {
			return nil, ErrSubmission
		}
		*want = nil // found, so a second copy is refused
		copies = append(copies, sentCopy{filepath.Join(outDir, file.Name()), len(data)})
	}
	if resume != nil || letter != nil {
		return nil, ErrSubmission
	}
	return copies, nil
}

// Pin the complete manifest before publishing. A retry after an interrupted
// rename can finish the database transaction without overwriting sent/.
func (s *Store) confirmSubmission(folder, dir string, in SubmissionRequest, resume, letter, manifest []byte, id int64) error {
	sent := filepath.Join(folder, sentDir)
	at := time.Now()
	published, err := lexists(sent)
	if err != nil {
		return err
	}
	if published {
		if manifest == nil {
			return ErrSubmission
		}
		dir = sent
	}
	copies, err := submissionCopies(dir, resume, letter)
	if err != nil {
		return err
	}
	path := filepath.Join(dir, sentManifest)
	if manifest == nil {
		if err = s.writeManifest(folder, dir, at, in.Receipt, copies); err != nil {
			return err
		}
	}
	data, err := readRegular(path)
	if err != nil {
		return err
	}
	if manifest == nil {
		if _, err = s.db.Exec("UPDATE browser_submissions SET manifest=? WHERE application_id=?", sumDocument(data), id); err != nil {
			return err
		}
	} else if !bytes.Equal(manifest, sumDocument(data)) {
		return ErrSubmission
	}
	if !published {
		if exists, err := lexists(sent); err != nil || exists {
			return ErrSubmission
		}
		if err = s.fs().Rename(dir, sent); err != nil {
			return err
		}
	}
	if err = s.fs().SyncDir(folder); err != nil {
		return err
	}
	_, err = s.editRecord(folder, in.Attempt, func(r *applicationColumnsRow, _ Application) error {
		r.appendStatus(StatusApplied, at)
		return nil
	})
	return err
}

// Approval authorizes exactly the prepared bytes. Each still needs a current
// source even when a different build or attachment keeps the Application Ready.
func (s *Store) checkSubmissionSources(a Application, resume, letter []byte) error {
	if err := s.readFolder(&a); err != nil {
		return err
	}
	if a.Documents != DocsReady || a.ResumeOnly != (letter == nil) {
		return ErrSubmission
	}
	if !s.currentSource(a, AttachedResume, resume) || letter != nil && !s.currentSource(a, AttachedCoverLetter, letter) {
		return ErrSubmission
	}
	return nil
}

// currentSource reports that the bytes digested as want are still a Document's current
// build or attached file. a has been read from its folder.
func (s *Store) currentSource(a Application, document string, want []byte) bool {
	built, stale, valid, attached := a.currentResumePDF, a.ResumeOutOfDate, a.resumeAttachmentCurrent(), a.AttachedResume
	if document == AttachedCoverLetter {
		built, stale, valid, attached = a.currentLetterPDF, a.CoverLetterOutOfDate, a.coverLetterAttachmentCurrent(), a.AttachedCoverLetter
	}
	same := func(file string) bool {
		if s.unlinked(file) != nil {
			return false
		}
		data, err := readRegular(file)
		return err == nil && bytes.Equal(sumDocument(data), want)
	}
	return built != "" && !stale && same(filepath.Join(a.Folder, outDir, built)) ||
		valid && attached != nil && same(filepath.Join(a.Folder, attachedDir, document, attached.Name))
}
