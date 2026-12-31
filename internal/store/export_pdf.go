package store

import (
	"bytes"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// The PDFs a Document can be handed to the Owner as a copy of.
const (
	// PDFBuild is the last build in out/.
	PDFBuild = "build"
	// PDFPrepared is the file staged for a prepared browser submission.
	PDFPrepared = "prepared"
	// PDFSent is the files sent/ holds.
	PDFSent = "sent"
)

// PDFCopy is one PDF of an Application, read whole.
type PDFCopy struct {
	Name string
	Data []byte
	// OutOfDate marks a PDF that no longer shows the Document. A sent file is history and
	// is never marked.
	OutOfDate bool
}

// PDFs reads the PDFs of one Document, AttachedResume or AttachedCoverLetter, of the
// Application in folder from source, PDFBuild, PDFPrepared or PDFSent. It returns none when
// there is no such PDF. Nothing is reached through a link. A migrated Workspace only.
func (s *Store) PDFs(folder, document, source string) ([]PDFCopy, error) {
	r, err := s.applicationRow(folder)
	if err != nil {
		return nil, err
	}
	a := r.app
	if err := s.readFolder(&a); err != nil {
		return nil, err
	}
	switch source {
	case PDFBuild:
		name, stale := a.currentResumePDF, a.ResumeOutOfDate
		if document == AttachedCoverLetter {
			name, stale = a.currentLetterPDF, a.CoverLetterOutOfDate
		}
		if name == "" {
			return nil, nil
		}
		data, err := s.keptBytes(folder, path.Join(outDir, name))
		if err != nil {
			return nil, err
		}
		return []PDFCopy{{Name: name, Data: data, OutOfDate: stale}}, nil
	case PDFPrepared:
		return s.preparedPDFs(r.id, a, document)
	case PDFSent:
		sent, err := s.SentCopy(folder)
		if err != nil || sent == nil {
			return nil, err
		}
		var copies []PDFCopy
		for _, f := range sent.Files {
			if f.Document != document || !strings.EqualFold(path.Ext(f.Name), pdfExt) {
				continue
			}
			data, err := s.keptBytes(folder, f.Path)
			if err != nil {
				return nil, err
			}
			copies = append(copies, PDFCopy{Name: f.Name, Data: data})
		}
		return copies, nil
	}
	return nil, nil
}

func (s *Store) keptBytes(folder, name string) ([]byte, error) {
	f, _, err := s.OpenKept(folder, name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(f)
}

// preparedPDFs finds the staged file of a Document by the digest recorded for it, whatever
// it was named.
func (s *Store) preparedPDFs(id int64, a Application, document string) ([]PDFCopy, error) {
	cur, err := s.currentSubmission(id)
	if err != nil {
		return nil, err
	}
	want := cur.resume
	if document == AttachedCoverLetter {
		want = cur.letter
	}
	if want == nil || filepath.Base(cur.Attempt) != cur.Attempt || a.EverSent() {
		return nil, nil
	}
	dir, err := realDir(a.Folder, nil, submissionPrefix+cur.Attempt, outDir)
	if os.IsNotExist(err) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	names, err := regularNames(dir)
	if err != nil {
		return nil, err
	}
	for _, name := range names {
		data, err := readRegular(filepath.Join(dir, name))
		if err != nil {
			return nil, err
		}
		if bytes.Equal(sumDocument(data), want) {
			return []PDFCopy{{Name: name, Data: data, OutOfDate: !s.currentSource(a, document, want)}}, nil
		}
	}
	return nil, nil
}
