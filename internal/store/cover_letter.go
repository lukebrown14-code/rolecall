package store

import (
	"bytes"
	"io"
	"path/filepath"
	"strings"
	"time"
)

const (
	KeyCoverLetterRequirement = "cover_letter_requirement"
	LetterRequired            = "required"
	LetterRequested           = "requested"
	LetterOmitted             = "omitted"
	LetterUnclear             = "unclear"
)

var CoverLetterRequirements = []string{LetterRequired, LetterRequested, LetterOmitted, LetterUnclear}

// LetterRequirement returns the explicit choice or the equivalent legacy choice.
func (a Application) LetterRequirement() string {
	if a.CoverLetterRequirement != "" {
		return a.CoverLetterRequirement
	}
	if a.ResumeOnly {
		return LetterOmitted
	}
	return LetterUnclear
}

// ResumePDFReady and CoverLetterPDFReady account for a current built PDF or a
// current manual PDF. A manual file can be the only source of a Document.
func (a Application) ResumePDFReady() bool {
	return a.resumeAttachmentCurrent() || a.ResumeBuilt && !a.ResumeOutOfDate
}

func (a Application) CoverLetterPDFReady() bool {
	return a.coverLetterAttachmentCurrent() || a.CoverLetterBuilt && !a.CoverLetterOutOfDate
}

// resumeAttachmentCurrent and coverLetterAttachmentCurrent report an attached PDF that is
// a PDF and that no newer draft text outdates: the one a Document counts as ready, and the
// one a submission may upload.
func (a Application) resumeAttachmentCurrent() bool {
	return a.ResumeAttachedPDF && !a.ResumeAttachmentOutOfDate
}

func (a Application) coverLetterAttachmentCurrent() bool {
	return a.CoverLetterAttachedPDF && !a.CoverLetterAttachmentOutOfDate
}

// ReadySteps counts two steps per needed Document. A current PDF completes
// both, even when the Owner supplied the final file without a draft.
func (a Application) ReadySteps() (done, total int) {
	const stepsPerDocument = 2
	completed := func(written, ready bool) int {
		if ready {
			return stepsPerDocument
		}
		if written {
			return 1
		}
		return 0
	}
	done, total = completed(a.ResumeHasText, a.ResumePDFReady()), stepsPerDocument
	if !a.ResumeOnly {
		done += completed(a.CoverLetterHasText, a.CoverLetterPDFReady())
		total += stepsPerDocument
	}
	return done, total
}

func attachmentPDF(dir string, a *Attached, text bool, changed time.Time) (bool, bool) {
	if a == nil || !strings.EqualFold(filepath.Ext(a.Name), pdfExt) {
		return false, false
	}
	f, err := openAttached(dir, a)
	if err != nil {
		return false, false
	}
	defer func() { _ = f.Close() }()
	var header [8]byte
	if _, err := io.ReadFull(f, header[:]); err != nil || string(header[:5]) != "%PDF-" ||
		(header[5] != '1' && header[5] != '2') || header[6] != '.' || header[7] < '0' || header[7] > '9' {
		return false, false
	}
	// Check the end marker too, so a truncated upload with a PDF header
	// cannot make the Application Ready.
	const tailLimit = 1024
	tail := make([]byte, min(a.Size, tailLimit))
	if _, err := f.ReadAt(tail, a.Size-int64(len(tail))); err != nil ||
		!bytes.HasSuffix(bytes.TrimSpace(tail), []byte("%%EOF")) {
		return false, false
	}
	return true, text && changed.After(a.At)
}
