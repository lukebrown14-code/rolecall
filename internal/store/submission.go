package store

import (
	"bytes"
	"crypto/rand"
	"database/sql"
	"errors"
	"path/filepath"
	"strings"
	"time"
)

const submissionSchema = `
CREATE TABLE IF NOT EXISTS browser_submissions (
 application_id INTEGER PRIMARY KEY REFERENCES applications(id),
 attempt TEXT NOT NULL UNIQUE,
 revision INTEGER NOT NULL,
 state TEXT NOT NULL CHECK(state IN ('prepared','verify')),
 resume BLOB NOT NULL CHECK(length(resume)=32),
 letter BLOB CHECK(length(letter)=32)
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
		var out Submission
		if s.applications == nil || s.ArchivedApplication(folder) {
			return out, ErrSubmission
		}
		r, err := s.applicationRow(folder)
		if err != nil {
			return out, err
		}
		var revision int64
		var resume, letter []byte
		err = s.applications.QueryRow("SELECT attempt,state,revision,resume,letter FROM browser_submissions WHERE application_id=?", r.id).Scan(&out.Attempt, &out.State, &revision, &resume, &letter)
		if errors.Is(err, sql.ErrNoRows) {
			out.State = "idle"
		} else if err != nil {
			return out, err
		}
		if in.Action == "status" {
			return out, nil
		}
		if !r.app.Unsent() || r.app.EverSent() {
			return out, ErrSubmission
		}
		if in.Action == "prepare" && out.State == "idle" && in.Attempt == "" {
			return s.prepareSubmission(r, in)
		}
		if in.Attempt == "" || in.Attempt != out.Attempt {
			return out, ErrSubmission
		}
		dir := filepath.Join(folder, ".submission-"+out.Attempt)
		switch in.Action {
		case "cancel":
			if out.State != "prepared" {
				return out, ErrSubmission
			}
		case "not_received":
			if out.State != "verify" || !in.Confirmed {
				return out, ErrSubmission
			}
		case "approve":
			if out.State != "prepared" || !in.Approved || revision != r.revision {
				return out, ErrSubmission
			}
			if _, err := submissionCopies(dir, resume, letter); err != nil {
				return out, err
			}
			_, err = s.applications.Exec("UPDATE browser_submissions SET state='verify' WHERE application_id=?", r.id)
			return Submission{State: "submit_once", Attempt: out.Attempt}, err
		case "confirm":
			if out.State != "verify" || !in.Confirmed || len(in.Receipt) > 512 || strings.ContainsAny(in.Receipt, "\r\n\x00") {
				return out, ErrSubmission
			}
			copies, err := submissionCopies(dir, resume, letter)
			if err != nil {
				return out, err
			}
			at := time.Now()
			if err = s.writeManifest(folder, dir, at, in.Receipt, copies); err != nil {
				return out, err
			}
			if exists, err := lexists(filepath.Join(folder, sentDir)); err != nil || exists {
				return out, ErrSubmission
			}
			if err = s.fs().Rename(dir, filepath.Join(folder, sentDir)); err != nil {
				return out, err
			}
			if _, err = s.changeWithSubmission(folder, in.Attempt, func(lines []string) ([]string, error) { return appendEntry(lines, StatusApplied, at), nil }); err != nil {
				_ = s.fs().Rename(filepath.Join(folder, sentDir), dir)
				return out, err
			}
			return Submission{State: "applied"}, nil
		default:
			return out, ErrSubmission
		}
		if _, err = s.applications.Exec("DELETE FROM browser_submissions WHERE application_id=?", r.id); err != nil {
			return out, err
		}
		return Submission{State: "idle"}, s.fs().RemoveAll(dir)
	})
}

func (s *Store) prepareSubmission(r applicationRecordRow, in SubmissionRequest) (Submission, error) {
	a := r.app
	var out Submission
	if err := s.readFolder(&a); err != nil {
		return out, err
	}
	if a.Documents != DocsReady || a.HasSent || a.ResumeOnly && in.AttachedLetter {
		return out, ErrSubmission
	}
	out.Attempt = rand.Text()
	dir := filepath.Join(a.Folder, ".submission-"+out.Attempt)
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
	stage := func(name, doc, built string, stale, attached, valid bool) (string, []byte, error) {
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
		path := filepath.Join(dest, name)
		return path, sumDocument(data), s.atomicWrite(path, data, privateFileMode)
	}
	var resume, letter []byte
	out.Resume, resume, err = stage("Resume.pdf", AttachedResume, a.currentResumePDF, a.ResumeOutOfDate, in.AttachedResume, a.ResumeAttachedPDF && !a.ResumeAttachmentOutOfDate)
	if err != nil {
		return out, err
	}
	if !a.ResumeOnly {
		out.Letter, letter, err = stage("Cover Letter.pdf", AttachedCoverLetter, a.currentLetterPDF, a.CoverLetterOutOfDate, in.AttachedLetter, a.CoverLetterAttachedPDF && !a.CoverLetterAttachmentOutOfDate)
		if err != nil {
			return out, err
		}
	}
	out.State = "prepared"
	_, err = s.applications.Exec("INSERT INTO browser_submissions(application_id,attempt,revision,state,resume,letter) VALUES(?,?,?,?,?,?)", r.id, out.Attempt, r.revision, out.State, resume, letter)
	done = err == nil
	return out, err
}

func submissionCopies(dir string, resume, letter []byte) ([]sentCopy, error) {
	base, err := realDir(filepath.Dir(dir), nil, filepath.Base(dir), outDir)
	if err != nil {
		return nil, err
	}
	var copies []sentCopy
	for i, name := range []string{"Resume.pdf", "Cover Letter.pdf"} {
		want := [][]byte{resume, letter}[i]
		if want == nil {
			continue
		}
		data, err := readRegular(filepath.Join(base, name))
		if err != nil {
			return nil, err
		}
		if !bytes.Equal(sumDocument(data), want) {
			return nil, ErrSubmission
		}
		copies = append(copies, sentCopy{filepath.Join(outDir, name), len(data)})
	}
	return copies, nil
}
