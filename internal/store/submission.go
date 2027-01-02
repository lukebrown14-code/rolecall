package store

import (
	"bytes"
	"crypto/rand"
	"database/sql"
	"errors"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
)

const (
	submissionConfirm  = "confirm"
	submissionCancel   = "cancel"
	submissionApprove  = "approve"
	ownerSubmitted     = "owner_submitted"
	SubmissionPrepared = "prepared"
	SubmissionVerify   = "verify"
	submissionIdle     = "idle"
	submissionApplied  = "applied"
	ownerSubmittedMark = "owner-submitted"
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
	Action         string   `json:"action" jsonschema:"status, prepare, cancel, approve, confirm, not_received or owner_submitted"`
	Attempt        string   `json:"attempt,omitempty"`
	Approved       bool     `json:"approved,omitempty" jsonschema:"Owner explicitly approved this exact final form and uploads"`
	FormRevision   int64    `json:"form_revision,omitempty" jsonschema:"approve only and required there: the revision of the form record the Owner reviewed"`
	Confirmed      bool     `json:"confirmed,omitempty" jsonschema:"verified the employer outcome for confirm or not_received, or the Owner said they submitted it for owner_submitted"`
	Sent           []string `json:"sent,omitempty" jsonschema:"owner_submitted only and required there: each prepared file the employer received, resume and/or cover-letter"`
	Receipt        string   `json:"receipt,omitempty"`
	AttachedResume bool     `json:"attached_resume,omitempty" jsonschema:"prepare using the attached Resume PDF instead of a build"`
	AttachedLetter bool     `json:"attached_letter,omitempty" jsonschema:"prepare using the attached Cover letter PDF instead of a build"`
}
type Submission struct {
	State   string `json:"state"`
	Attempt string `json:"attempt,omitempty"`
	Resume  string `json:"resume,omitempty"`
	Letter  string `json:"letter,omitempty"`
	// SetAside is the folder that a sent/ no submission made was renamed to.
	SetAside string `json:"set_aside,omitempty" jsonschema:"an earlier sent/ that no submission made is now in this folder; tell the Owner"`
}

var ErrSubmission = errors.New("submission refused: check status, current PDFs, attempt and explicit approval or verified outcome before proceeding")

// BrowserSubmission never contacts an employer. Persist verify BEFORE granting a
// single click so even a lost response or interrupted browser requires reconciliation.
func (s *Store) BrowserSubmission(folder string, in SubmissionRequest) (Submission, error) {
	unknown := func(document string) bool { return !slices.Contains(attachedDocuments, document) }
	if len(in.Sent) > 0 != (in.Action == ownerSubmitted) || slices.ContainsFunc(in.Sent, unknown) {
		return Submission{}, ErrSubmission
	}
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
				cur.State = submissionApplied
			}
			return cur.Submission, nil
		}
		if in.Action == ownerSubmitted && cur.State == submissionIdle && r.app.EverSent() {
			return s.repeatOwnerSubmitted(folder, in)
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
// after the packet was recorded other than finishing it (or cancelling what the Owner
// said they submitted), and a sent folder no confirmation made.
func checkAttempt(folder string, in SubmissionRequest, cur pendingSubmission) error {
	if in.Attempt == "" || in.Attempt != cur.Attempt || filepath.Base(cur.Attempt) != cur.Attempt {
		return ErrSubmission
	}
	blocked, err := ownerSubmittedBegun(folder, cur)
	if err != nil {
		return err
	}
	if blocked {
		finish := []string{submissionConfirm}
		if cur.State == SubmissionPrepared {
			finish = []string{ownerSubmitted, submissionCancel}
		}
		if !slices.Contains(finish, in.Action) {
			return ErrSubmission
		}
	}
	if exists, err := lexists(filepath.Join(folder, sentDir)); err != nil || exists && cur.manifest == nil {
		return ErrSubmission
	}
	return nil
}

// ownerSubmittedBegun reports that the packet was recorded, or that the Owner said they
// submitted the attempt.
func ownerSubmittedBegun(folder string, cur pendingSubmission) (bool, error) {
	if cur.manifest != nil {
		return true, nil
	}
	return lexists(filepath.Join(folder, submissionPrefix+cur.Attempt, ownerSubmittedMark))
}

// advanceSubmission takes the pending attempt one step: approve grants the single click,
// confirm or owner_submitted records the Application as sent, and cancel or not_received
// discards it.
func (s *Store) advanceSubmission(folder string, r applicationRecordRow, in SubmissionRequest, cur pendingSubmission) (Submission, error) {
	dir := filepath.Join(folder, submissionPrefix+cur.Attempt)
	switch in.Action {
	case submissionCancel:
		if cur.State != SubmissionPrepared {
			return cur.Submission, ErrSubmission
		}
		if err := s.takeBackSent(folder, dir, r.id); err != nil {
			return cur.Submission, err
		}
	case ownerSubmitted:
		if cur.State != SubmissionPrepared || !in.Confirmed || !validReceipt(in.Receipt) ||
			cur.letter == nil && slices.Contains(in.Sent, AttachedCoverLetter) {
			return cur.Submission, ErrSubmission
		}
		if err := s.recordOwnerSubmitted(folder, dir, in, cur, r.id); err != nil {
			return cur.Submission, err
		}
		return Submission{State: submissionApplied}, nil
	case "not_received":
		if cur.State != SubmissionVerify || !in.Confirmed {
			return cur.Submission, ErrSubmission
		}
	case submissionApprove:
		if cur.State != SubmissionPrepared || !in.Approved || cur.revision != r.revision {
			return cur.Submission, ErrSubmission
		}
		return s.approveSubmission(folder, r, cur, in.FormRevision)
	case submissionConfirm:
		if cur.State != SubmissionVerify || !in.Confirmed || !validReceipt(in.Receipt) {
			return cur.Submission, ErrSubmission
		}
		if err := s.confirmSubmission(folder, dir, in, cur, r.id); err != nil {
			return cur.Submission, err
		}
		return Submission{State: submissionApplied}, nil
	default:
		return cur.Submission, ErrSubmission
	}
	return s.discardSubmission(dir, r.id, cur)
}

func validReceipt(receipt string) bool {
	return len(receipt) <= receiptLimit && !strings.ContainsAny(receipt, "\r\n\x00")
}

// checkPrepared refuses an attempt whose PDFs are no longer the prepared ones, staged in dir.
func (s *Store) checkPrepared(dir string, a Application, cur pendingSubmission) error {
	if err := s.checkSubmissionSources(a, cur.resume, cur.letter); err != nil {
		return err
	}
	_, err := submissionCopies(dir, cur.resume, cur.letter)
	return err
}

// approveSubmission checks the PDFs are still the prepared ones and the form record is the
// one the Owner reviewed, and records verify before the browser may click once.
func (s *Store) approveSubmission(folder string, r applicationRecordRow, cur pendingSubmission, form int64) (Submission, error) {
	if err := s.checkPrepared(filepath.Join(folder, submissionPrefix+cur.Attempt), r.app, cur); err != nil {
		return cur.Submission, err
	}
	if err := s.checkFormApproval(folder, r, cur, form); err != nil {
		return cur.Submission, err
	}
	_, err := s.db.Exec("UPDATE browser_submissions SET state='verify' WHERE application_id=?", r.id)
	if err == nil {
		err = s.confirmRecords() // or a power cut could let the form be sent twice
	}
	if err != nil {
		return cur.Submission, err
	}
	return Submission{State: "submit_once", Attempt: cur.Attempt}, nil
}

// discardSubmission ends the attempt without a send: its row and its copies go.
func (s *Store) discardSubmission(dir string, id int64, cur pendingSubmission) (Submission, error) {
	if _, err := submissionCopies(dir, cur.resume, cur.letter); err != nil {
		return cur.Submission, err
	}
	if _, err := s.db.Exec("DELETE FROM browser_submissions WHERE application_id=?", id); err != nil {
		return cur.Submission, err
	}
	err := s.confirmRecords() // or a power cut brings back an attempt that needs them
	if err == nil {
		err = s.fs().RemoveAll(dir)
	}
	if err != nil {
		return Submission{State: submissionIdle}, &UnfinishedError{Cause: err, Detail: "the attempt has ended, but the copies made for it could not all be deleted. They are in " + filepath.Base(dir)}
	}
	return Submission{State: submissionIdle}, nil
}

func (s *Store) prepareSubmission(r applicationRecordRow, in SubmissionRequest) (Submission, error) {
	a := r.app
	var out Submission
	if err := s.readFolder(&a); err != nil {
		return out, err
	}
	left, err := lexists(filepath.Join(a.Folder, sentDir))
	if err != nil {
		return out, err
	}
	if a.Documents != DocsReady || a.ResumeOnly && in.AttachedLetter {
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
	if left {
		if out.SetAside, err = s.setAsideSent(a.Folder, sentUnfinishedPrefix, time.Now()); err != nil {
			return out, err
		}
	}
	_, err = s.db.Exec("INSERT INTO browser_submissions(application_id,attempt,revision,state,resume,letter) VALUES(?,?,?,?,?,?)", r.id, out.Attempt, r.revision, out.State, resume, letter)
	done = err == nil
	return out, err
}

// uploadName keeps a safe PDF name that identifies its Document.
func uploadName(name, document, fallback string) string {
	if strings.ContainsAny(name, `<>:"|?*/\`) || strings.IndexFunc(name, unicode.IsControl) >= 0 {
		return fallback
	}
	for _, d := range attachedDocuments {
		if pdfOf(name, d) != (d == document) {
			return fallback
		}
	}
	return name
}

// submissionCopies verifies each staged PDF against the digest for its Document
// and rejects missing or unexpected copies.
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
		if entry.Name() == ownerSubmittedMark && entry.IsDir() {
			continue
		}
		if entry.Name() != outDir && (entry.Name() != sentManifest && entry.Name() != formRecordFile || !entry.Type().IsRegular()) {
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

// confirmSubmission records an approved attempt the employer received. sent/ holds the files
// the reviewed form record lists, or every prepared one for an attempt approved before
// Rolecall kept records.
func (s *Store) confirmSubmission(folder, dir string, in SubmissionRequest, cur pendingSubmission, id int64) error {
	staged, err := lexists(dir)
	if err != nil {
		return err
	}
	manifest, changed, err := publishedManifest(folder, dir, cur)
	if err != nil {
		return err
	}
	if changed {
		if manifest, err = keptManifest(dir); err != nil {
			return err
		}
	}
	if manifest == nil && !staged {
		return ErrSubmission
	}
	if manifest != nil {
		// What was published stands: a retry may leave the receipt out, not change it.
		if receipt, err := manifestReceipt(manifest); err != nil || in.Receipt != "" && in.Receipt != receipt {
			return errors.Join(ErrSubmission, err)
		}
		if !staged {
			// An earlier Rolecall made sent/ by renaming the staged folder.
			if _, err := submissionCopies(filepath.Join(folder, sentDir), cur.resume, cur.letter); err != nil {
				return err
			}
		}
		same := false
		if !changed {
			if same, err = s.sentAsPublished(folder, manifest, cur); err != nil {
				return err
			}
		}
		if same {
			return s.finishPublished(folder, dir, in.Attempt)
		}
		if !staged {
			return ErrSubmission // there is nothing to make it again from
		}
	}
	form, err := s.formOf(folder)
	if err != nil {
		return err
	}
	documents := []string{AttachedResume}
	if cur.letter != nil {
		documents = append(documents, AttachedCoverLetter)
	}
	if form != nil {
		documents = form.documents()
	}
	return s.publishAttempt(folder, dir, in, "", documents, form, cur, id)
}

// finishPublished records Applied for a whole sent/ as it stands, then removes the staged
// files in dir.
func (s *Store) finishPublished(folder, dir, attempt string) error {
	if err := s.confirm(filepath.Join(folder, sentDir)); err != nil {
		return sentUnconfirmed(err)
	}
	if err := s.recordAttemptApplied(folder, attempt, time.Now()); err != nil {
		return err
	}
	s.dropStaged(dir)
	return nil
}

// sentUnconfirmed is the failure of an approved attempt whose sent/ is in place, so that only
// confirming it again is left.
func sentUnconfirmed(cause error) error {
	return &UnfinishedError{InUse: sentDir, Cause: cause, Detail: "the copy of what was sent is in " + sentDir + ", but the disk did not confirm it, so the Status is not Applied yet",
		Next: "Check the disk, then confirm the submission again"}
}

// dropStaged removes the staged copies in dir once the Application is Applied. Best effort: the
// record is saved, and what is left is only copies. They stay while a power cut may still undo
// the record, as the attempt would then need them.
func (s *Store) dropStaged(dir string) {
	if s.confirmRecords() == nil {
		_ = s.fs().RemoveAll(dir)
	}
}

// publishedManifest reads the manifest of the sent/ the attempt published: nil when there is
// no sent/ yet, and refused when another made it. changed reports a sent/ that the attempt made,
// going by the manifest it left in dir, whose own manifest is no longer the one published.
func publishedManifest(folder, dir string, cur pendingSubmission) (manifest []byte, changed bool, err error) {
	sent := filepath.Join(folder, sentDir)
	if published, err := lexists(sent); err != nil || !published {
		return nil, false, err
	}
	data, unread := readRegular(filepath.Join(sent, sentManifest))
	if unread == nil && bytes.Equal(cur.manifest, sumDocument(data)) {
		return data, false, nil
	}
	kept, err := keptManifest(dir)
	// Until blockApproval's stand-in is replaced, the attempt has published nothing.
	if err != nil || kept == nil || cur.manifest == nil || bytes.Equal(cur.manifest, sumDocument([]byte(cur.Attempt))) {
		return nil, false, errors.Join(ErrSubmission, unread, err)
	}
	return nil, true, nil
}

// keptManifest is the manifest that keepManifest saved in dir, or nil.
func keptManifest(dir string) ([]byte, error) {
	manifest, err := readRegular(filepath.Join(dir, sentManifest))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return manifest, err
}

// manifestReceipt is the receipt a manifest records, or "".
func manifestReceipt(manifest []byte) (string, error) {
	for line := range strings.Lines(string(manifest)) {
		if raw, ok := strings.CutPrefix(line, keyApplicationID+": "); ok {
			return scalar(strings.TrimSuffix(raw, "\n"))
		}
	}
	return "", nil
}

// keepManifest saves manifest with the staged PDFs in dir. It is written in staging first,
// because a temporary file left in dir would make the attempt refuse every later call.
func (s *Store) keepManifest(dir, staging string, manifest []byte) error {
	kept := filepath.Join(staging, "kept-"+sentManifest)
	if err := s.atomicWrite(kept, manifest, privateFileMode); err != nil {
		return err
	}
	path := filepath.Join(dir, sentManifest)
	if err := s.fs().Rename(kept, path); err != nil {
		return err
	}
	return s.confirm(path)
}

// savedManifest is the manifest an earlier call for the attempt saved, or nil. The one
// publishAttempt leaves in dir is never older than the one in sent/.
func savedManifest(folder, dir string, cur pendingSubmission) ([]byte, error) {
	manifest, err := keptManifest(dir)
	if err != nil || manifest != nil {
		return manifest, err
	}
	manifest, _, err = publishedManifest(folder, dir, cur)
	return manifest, err
}

// sentAsPublished reports that sent/ is what the attempt published: every file its manifest
// lists with the bytes it was given, and no other.
func (s *Store) sentAsPublished(folder string, manifest []byte, cur pendingSubmission) (bool, error) {
	sent := filepath.Join(folder, sentDir)
	entries, err := manifestEntries(filepath.Join(sent, sentManifest), manifest)
	if err != nil || len(entries) == 0 || s.unlinked(sent) != nil {
		return false, nil
	}
	files, err := readSent(sent)
	if err != nil || len(files) != len(entries)+1 {
		return false, nil // the one more is the manifest, which publishedManifest checked
	}
	for _, entry := range entries {
		want := cur.resume
		if entry.path == formRecordFile {
			text, err := s.publishedForm(folder, entries)
			if err != nil {
				return false, err
			}
			want = sumDocument(text)
		} else if pdfOf(path.Base(entry.path), AttachedCoverLetter) {
			want = cur.letter
		}
		if file, ok := files[entry.path]; !ok || file.size != entry.size || !bytes.Equal(file.sum[:], want) {
			return false, nil
		}
	}
	return true, nil
}

// publishedForm is the text of the form record in a sent/ that holds entries. The record may
// list other files by now, as the Owner can correct which the employer received, so the PDFs in
// entries say which it listed then. It is nil when there is no record.
func (s *Store) publishedForm(folder string, entries []manifestEntry) ([]byte, error) {
	form, err := s.formOf(folder)
	if err != nil || form == nil {
		return nil, err
	}
	form.Files = nil
	for _, document := range slices.Sorted(slices.Values(attachedDocuments)) { // as preparedFiles sorts them
		for _, entry := range entries {
			if name := path.Base(entry.path); entry.path != formRecordFile && pdfOf(name, document) {
				form.Files = append(form.Files, FormFile{Document: document, Name: name})
			}
		}
	}
	return form.markdown(), nil
}

// recordAttemptApplied appends Applied, closes the attempt and indexes sent/, all or nothing.
func (s *Store) recordAttemptApplied(folder, attempt string, at time.Time) error {
	_, err := s.editRecord(folder, attempt, func(r *applicationColumnsRow, _ Application) error {
		r.appendStatus(StatusApplied, "", "", at)
		return nil
	})
	return err
}

// recordOwnerSubmitted records a prepared attempt the Owner submitted themselves, saving
// only the staged PDFs named in in.Sent. It first refuses approve from then on, so no
// failure or interruption lets the form be sent again.
func (s *Store) recordOwnerSubmitted(folder, dir string, in SubmissionRequest, cur pendingSubmission, id int64) error {
	if err := s.blockApproval(dir, cur, id); err != nil {
		return err
	}
	form, err := s.correctFormFiles(folder, in.Sent, cur, id)
	if err != nil {
		return err
	}
	return s.publishAttempt(folder, dir, in, in.Attempt, in.Sent, form, cur, id)
}

// publishAttempt makes sent/ from the staged PDFs of documents and the form record, and records
// Applied. sent/ is a copy and dir stays whole until the Application is Applied, so the call
// can be repeated from any point. The manifest's digest, pinned before sent/ is published,
// tells the next one which sent/ to take back. The time an earlier call saved is kept, and its receipt
// when this call has none. attempt goes in the manifest unless "".
func (s *Store) publishAttempt(folder, dir string, in SubmissionRequest, attempt string, documents []string, form *FormRecord, cur pendingSubmission, id int64) (err error) {
	copies, err := stagedCopies(dir, documents, cur)
	if err != nil {
		return err
	}
	if form != nil {
		// Under the names the Owner reviewed, whatever the staged files are called now.
		for i := range copies {
			for _, f := range form.Files {
				if pdfOf(filepath.Base(copies[i].path), f.Document) {
					copies[i].path = filepath.Join(outDir, f.Name)
				}
			}
		}
	}
	saved, err := savedManifest(folder, dir, cur)
	if err != nil {
		return err
	}
	if in.Receipt == "" {
		if in.Receipt, err = manifestReceipt(saved); err != nil {
			return err
		}
	}
	at := time.Now()
	sentAt := at
	if first := manifestTime(saved); !first.IsZero() {
		sentAt = first
	}
	listed := copies
	var text []byte
	if form != nil {
		text = form.markdown()
		listed = append(slices.Clone(copies), sentCopy{formRecordFile, len(text)})
	}
	manifest, err := s.manifestText(folder, sentAt, in.Receipt, attempt, listed)
	if err != nil {
		return err
	}
	staging, err := s.mkdirStaging(folder)
	if err != nil {
		return err
	}
	published := false
	defer func() {
		if err == nil {
			return
		}
		// A confirmed attempt can only be confirmed again, which finishes the sent/ it left.
		if published && cur.State != SubmissionVerify {
			err = errors.Join(err, s.takeBackSent(folder, dir, id))
		}
		_ = s.fs().RemoveAll(staging)
	}()
	if err := s.copyStaged(dir, staging, copies, cur); err != nil {
		return err
	}
	if form != nil {
		if err := s.atomicWrite(filepath.Join(staging, formRecordFile), text, privateFileMode); err != nil {
			return err
		}
	}
	if err := s.atomicWrite(filepath.Join(staging, sentManifest), manifest, privateFileMode); err != nil {
		return err
	}
	if err := s.confirmSent(staging); err != nil {
		return err
	}
	// The replacement is whole on disk. Its manifest is also kept with the staged PDFs, so that
	// stopping between removing the old sent/ and publishing this one loses no receipt.
	if err := s.keepManifest(dir, staging, manifest); err != nil {
		return err
	}
	if err := s.takeBackSent(folder, dir, id); err != nil {
		return err
	}
	if _, err := s.db.Exec("UPDATE browser_submissions SET manifest=? WHERE application_id=?", sumDocument(manifest), id); err != nil {
		return err
	}
	if err := s.confirmRecords(); err != nil {
		return err
	}
	if err := s.fs().Rename(staging, filepath.Join(folder, sentDir)); err != nil {
		return err
	}
	published = true
	if err := s.confirm(filepath.Join(folder, sentDir)); err != nil {
		if cur.State == SubmissionVerify {
			return sentUnconfirmed(err)
		}
		return err
	}
	if err := s.recordAttemptApplied(folder, in.Attempt, at); err != nil {
		return err
	}
	s.dropStaged(dir)
	return nil
}

// blockApproval durably refuses approve for an attempt the Owner says they submitted, both
// on disk and in the database, so that either one is enough when the other fails. It tries
// both even so, and reports a failure of either. The mark is an empty folder because making
// one is a single step, which leaves nothing half written.
func (s *Store) blockApproval(dir string, cur pendingSubmission, id int64) error {
	if cur.manifest != nil {
		return nil
	}
	mark := filepath.Join(dir, ownerSubmittedMark)
	marked := s.fs().Mkdir(mark, privateDirMode)
	if marked == nil || errors.Is(marked, os.ErrExist) {
		marked = s.confirm(mark)
	}
	// No manifest has this digest: it only fills the pin until there is one.
	_, pinned := s.db.Exec("UPDATE browser_submissions SET manifest=? WHERE application_id=?", sumDocument([]byte(cur.Attempt)), id)
	if pinned == nil {
		pinned = s.confirmRecords()
	}
	return errors.Join(marked, pinned)
}

// stagedCopies is the staged PDFs of documents, each known by its Document and digest,
// whatever it is named. A Document that was not staged is refused.
func stagedCopies(dir string, documents []string, cur pendingSubmission) ([]sentCopy, error) {
	staged, err := submissionCopies(dir, cur.resume, cur.letter)
	if err != nil {
		return nil, err
	}
	var copies []sentCopy
	for _, document := range attachedDocuments {
		if !slices.Contains(documents, document) {
			continue
		}
		i := slices.IndexFunc(staged, func(c sentCopy) bool { return pdfOf(filepath.Base(c.path), document) })
		if i < 0 {
			return nil, ErrSubmission
		}
		copies = append(copies, staged[i])
	}
	return copies, nil
}

// copyStaged copies the staged PDF of the Document of each of copies from dir into to, under
// the name in copies, checking its bytes again.
func (s *Store) copyStaged(dir, to string, copies []sentCopy, cur pendingSubmission) error {
	dest, err := realDir(to, s.fs(), outDir)
	if err != nil {
		return err
	}
	for _, c := range copies {
		name := filepath.Base(c.path)
		document, want := AttachedResume, cur.resume
		if pdfOf(name, AttachedCoverLetter) {
			document, want = AttachedCoverLetter, cur.letter
		}
		staged, err := stagedCopies(dir, []string{document}, cur)
		if err != nil {
			return err
		}
		data, err := readRegular(filepath.Join(dir, staged[0].path))
		if err != nil {
			return err
		}
		if !bytes.Equal(sumDocument(data), want) {
			return ErrSubmission
		}
		if err := s.atomicWrite(filepath.Join(dest, name), data, privateFileMode); err != nil {
			return err
		}
	}
	return nil
}

// takeBackSent removes the sent/ of an attempt that never reached Applied, once it has
// checked that the staged PDFs it was copied from are still whole in dir. The pin stays, so
// approve is still refused. One that was changed since is set aside, not removed. It leaves
// alone a sent/ the attempt did not make, and does nothing once the attempt is closed.
func (s *Store) takeBackSent(folder, dir string, id int64) error {
	cur, err := s.currentSubmission(id)
	if err != nil || cur.manifest == nil {
		return err
	}
	manifest, changed, err := publishedManifest(folder, dir, cur)
	if err != nil || manifest == nil && !changed {
		return err
	}
	if _, err := submissionCopies(dir, cur.resume, cur.letter); err != nil {
		return err
	}
	if !changed {
		same, err := s.sentAsPublished(folder, manifest, cur)
		if err != nil {
			return err
		}
		changed = !same
	}
	if changed {
		_, err := s.setAsideSent(folder, sentUnfinishedPrefix, time.Now())
		return err
	}
	// Renamed first, so that an interrupted removal leaves no part of a sent/.
	aside, err := s.mkdirStaging(folder)
	if err != nil {
		return err
	}
	defer func() { _ = s.fs().RemoveAll(aside) }()
	return s.fs().Rename(filepath.Join(folder, sentDir), filepath.Join(aside, sentDir))
}

// repeatOwnerSubmitted answers a client that asks again because it lost the answer: applied
// when sent/ records this attempt with the same receipt and files, and a refusal, changing
// nothing, otherwise.
func (s *Store) repeatOwnerSubmitted(folder string, in SubmissionRequest) (Submission, error) {
	if !in.Confirmed || in.Attempt == "" || filepath.Base(in.Attempt) != in.Attempt {
		return Submission{}, ErrSubmission
	}
	manifest, err := s.ReadText(folder, sentDir+"/"+sentManifest)
	if errors.Is(err, os.ErrNotExist) {
		return Submission{}, ErrSubmission
	}
	if err != nil {
		return Submission{}, err
	}
	for key, want := range map[string]string{keyAttempt: in.Attempt, keyApplicationID: in.Receipt} {
		line := ""
		for l := range strings.Lines(string(manifest)) {
			if strings.HasPrefix(l, key+": ") {
				line = l
			}
		}
		if want != "" {
			want = key + ": " + quoteScalar(want) + "\n"
		}
		if line != want {
			return Submission{}, ErrSubmission
		}
	}
	for _, document := range attachedDocuments {
		pdfs, err := s.sentPDFs(folder, document)
		if err != nil {
			return Submission{}, err
		}
		if len(pdfs) > 0 != slices.Contains(in.Sent, document) {
			return Submission{}, ErrSubmission
		}
	}
	// An interruption just after Applied leaves the staged copies.
	s.dropStaged(filepath.Join(folder, submissionPrefix+in.Attempt))
	return Submission{State: submissionApplied}, nil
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
