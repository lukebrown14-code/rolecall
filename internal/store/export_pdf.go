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
		return s.sentPDFs(folder, document)
	}
	return nil, nil
}

// SentMissingError reports a file the sent manifest records that sent/ no longer holds.
type SentMissingError struct{ Path string }

func (e *SentMissingError) Error() string {
	return e.Path + " is recorded as sent but is missing"
}

// sentPDFs reads the PDFs sent of a Document, as the manifest records them: the attached
// one when there was one, since the builds beside it were not sent, else the builds. A
// sent/ without a manifest is listed as it is.
func (s *Store) sentPDFs(folder, document string) ([]PDFCopy, error) {
	var paths []string
	manifest, err := s.ReadText(folder, path.Join(sentDir, sentManifest))
	switch {
	case os.IsNotExist(err):
		sent, err := s.SentCopy(folder)
		if err != nil || sent == nil {
			return nil, err
		}
		for _, f := range sent.Files {
			if f.Document == document {
				paths = append(paths, f.Path)
			}
		}
	case err != nil:
		return nil, err
	default:
		entries, err := manifestEntries(filepath.Join(folder, sentDir, sentManifest), manifest)
		if err != nil {
			return nil, err
		}
		var attached, built []string
		for _, entry := range entries {
			name := entry.path
			switch dir := path.Dir(name); {
			case !strings.EqualFold(path.Ext(name), pdfExt):
			case dir == path.Join(attachedDir, document):
				attached = append(attached, path.Join(sentDir, name))
			case dir == outDir && pdfOf(path.Base(name), document):
				built = append(built, path.Join(sentDir, name))
			}
		}
		if paths = attached; len(paths) == 0 {
			paths = built
		}
	}
	var copies []PDFCopy
	for _, name := range paths {
		if !strings.EqualFold(path.Ext(name), pdfExt) {
			continue
		}
		data, err := s.keptBytes(folder, name)
		if os.IsNotExist(err) {
			return nil, &SentMissingError{Path: name}
		}
		if err != nil {
			return nil, err
		}
		copies = append(copies, PDFCopy{Name: path.Base(name), Data: data})
	}
	return copies, nil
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
