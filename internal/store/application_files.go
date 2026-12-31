package store

import (
	"bytes"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// What a screen reads or hands out from an Application folder beside meta.yml: its
// Markdown, its built PDFs and the copy in sent/. Nothing here is reached through a link.

// MaxTextSize is the most of a Markdown file a screen reads: 1 MB.
const MaxTextSize = 1 << 20

// ErrTextTooLarge reports a file over MaxTextSize.
var ErrTextTooLarge = errors.New("the file is too large to show here")

const sentDir = "sent"

// OpenKept opens a file of the Application in folder, named by a slash path under it such
// as "out/Resume.pdf" or "sent/resume.md". Every folder on the way must be a real folder
// and the file a regular one. A missing one satisfies os.IsNotExist. The caller closes it,
// and only asks for names it got from a listing.
func (s *Store) OpenKept(folder, name string) (*os.File, os.FileInfo, error) {
	if err := s.application(folder); err != nil {
		return nil, nil, err
	}
	if !filepath.IsLocal(name) || path.Clean(name) != name {
		return nil, nil, &os.PathError{Op: opRead, Path: name, Err: os.ErrNotExist}
	}
	parts := strings.Split(name, "/")
	if slices.Contains(parts, previousDir) { // a replaced version is no file of the Application
		return nil, nil, &os.PathError{Op: opRead, Path: name, Err: os.ErrNotExist}
	}
	dir, err := realDir(folder, nil, parts[:len(parts)-1]...)
	if err != nil {
		return nil, nil, err
	}
	file := filepath.Join(dir, parts[len(parts)-1])
	f, err := openRegular(file)
	if err != nil {
		return nil, nil, err
	}
	info, err := f.Stat()
	if err == nil && s.Imported() && parts[0] == sentDir {
		err = s.verifySent(f)
	}
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	return f, info, nil
}

// ReadText reads a Markdown file of the Application in folder for a screen, through
// DocumentText, and never through a link. A missing file satisfies os.IsNotExist and one
// over MaxTextSize is ErrTextTooLarge. It is never the source of a write.
func (s *Store) ReadText(folder, name string) ([]byte, error) {
	if s.Imported() && name == metaFile {
		return s.editMetadata(folder)
	}
	f, _, err := s.OpenKept(folder, name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return textOf(f)
}

// ReadAttachedText is ReadText for an attached file that is text.
func (s *Store) ReadAttachedText(slot Slot) ([]byte, *Attached, error) {
	f, a, err := s.OpenAttached(slot)
	if err != nil {
		return nil, nil, err
	}
	defer func() { _ = f.Close() }()
	text, err := textOf(f)
	return text, a, err
}

func textOf(r io.Reader) ([]byte, error) {
	b, err := io.ReadAll(io.LimitReader(r, MaxTextSize+1))
	if err != nil {
		return nil, err
	}
	if len(b) > MaxTextSize {
		return nil, ErrTextTooLarge
	}
	return []byte(DocumentText(string(b))), nil
}

// BuiltPDFs is the names of the built PDFs in out/ of one Document, AttachedResume or
// AttachedCoverLetter.
func (a Application) BuiltPDFs(document string) []string {
	var names []string
	for _, name := range a.PDFs {
		if pdfOf(name, document) {
			names = append(names, name)
		}
	}
	return names
}

// CurrentBuiltPDF is the newest build of the given Document, or empty.
func (a Application) CurrentBuiltPDF(document string) string {
	switch document {
	case AttachedResume:
		return a.currentResumePDF
	case AttachedCoverLetter:
		return a.currentLetterPDF
	}
	return ""
}

// PDFsToFreeze lists the current builds and any unclassified PDFs copied on a manual move to Applied.
func (a Application) PDFsToFreeze() []string {
	var names []string
	for _, name := range a.PDFs {
		if name == a.currentResumePDF || name == a.currentLetterPDF ||
			(!pdfOf(name, AttachedResume) && !pdfOf(name, AttachedCoverLetter)) {
			names = append(names, name)
		}
	}
	return names
}

// pdfOf identifies the Document from the current prefix or the legacy naming convention.
func pdfOf(name, document string) bool {
	if strings.HasPrefix(name, "resume-") {
		return document == AttachedResume
	}
	if strings.HasPrefix(name, "cover-letter-") {
		return document == AttachedCoverLetter
	}
	stem := strings.TrimSuffix(name, filepath.Ext(name))
	resume, letter := strings.Contains(stem, "Resume"), strings.Contains(stem, "Cover Letter")
	if resume && letter {
		// The name says which first as " - Cover Letter - ", or else ends with it.
		r, l := strings.Index(stem, " - Resume - "), strings.Index(stem, " - Cover Letter - ")
		if r >= 0 || l >= 0 {
			letter = l >= 0 && (r < 0 || l < r)
		} else {
			letter = strings.HasSuffix(stem, " Cover Letter")
		}
		resume = !letter
	}
	switch document {
	case AttachedResume:
		return resume
	case AttachedCoverLetter:
		return letter
	}
	return false
}

// Sent is what sent/ holds: the copy made when the Application was recorded as Applied.
type Sent struct {
	At    time.Time // from its manifest, or zero when it has none
	Files []SentFile
}

// SentFile is one file of sent/. Path is its slash path under the Application folder, as
// OpenKept takes it. Document is AttachedResume or AttachedCoverLetter for a file of one of
// them, or "". Attached marks a file the Owner had attached.
type SentFile struct {
	Path, Name string
	Document   string
	Attached   bool
}

// SentCopy lists sent/, or nil when the Application has none. Only regular files count, and once
// the Workspace is imported only those recorded as sent.
func (s *Store) SentCopy(folder string) (*Sent, error) {
	if err := s.application(folder); err != nil {
		return nil, err
	}
	dir, err := realDir(folder, nil, sentDir)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, errLinkedFolder) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	sent := &Sent{At: s.sentAt(folder)}
	for _, document := range attachedDocuments {
		from, err := realDir(dir, nil, attachedDir, document)
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, errLinkedFolder) {
			continue
		}
		if err != nil {
			return nil, err
		}
		files, err := attachedFiles(from)
		if err != nil {
			return nil, err
		}
		for _, a := range files {
			sent.Files = append(sent.Files, SentFile{Path: path.Join(sentDir, attachedDir, document, a.Name), Name: a.Name, Document: document, Attached: true})
		}
	}
	pdfs, err := regularNames(filepath.Join(dir, outDir))
	if err != nil {
		return nil, err
	}
	for _, name := range pdfs {
		if !strings.EqualFold(filepath.Ext(name), pdfExt) {
			continue
		}
		file := SentFile{Path: path.Join(sentDir, outDir, name), Name: name}
		for _, document := range attachedDocuments {
			if file.Document == "" && pdfOf(name, document) {
				file.Document = document
			}
		}
		sent.Files = append(sent.Files, file)
	}
	top, err := regularNames(dir)
	if err != nil {
		return nil, err
	}
	documentOf := map[string]string{resumeFile: AttachedResume, coverLetterFile: AttachedCoverLetter}
	for _, name := range top {
		if name == formRecordFile || slices.Contains(sentFiles, name) {
			sent.Files = append(sent.Files, SentFile{Path: path.Join(sentDir, name), Name: name, Document: documentOf[name]})
		}
	}
	if !s.Imported() {
		return sent, nil
	}
	records, err := sentRecords(s.db, s.relativePath(folder))
	if err != nil || len(records) != 1 {
		return nil, errors.Join(err, s.applicationRecord(folder))
	}
	sent.Files = slices.DeleteFunc(sent.Files, func(f SentFile) bool {
		return records[0].digests[sentDir][strings.TrimPrefix(f.Path, sentDir+"/")] == nil
	})
	return sent, nil
}

// regularNames is the regular files of dir, by name. A missing or linked dir has none.
func regularNames(dir string) ([]string, error) {
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) || (err == nil && !info.IsDir()) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, e := range entries {
		if e.Type().IsRegular() {
			names = append(names, e.Name())
		}
	}
	return names, nil
}

// sentAt is the manifest's time, or zero when it says none that can be read.
func (s *Store) sentAt(folder string) time.Time {
	b, err := s.ReadText(folder, path.Join(sentDir, sentManifest))
	if err != nil {
		return time.Time{}
	}
	return manifestTime(b)
}

// manifestTime is when a manifest says the Application was sent, or zero when it says none
// that can be read.
func manifestTime(manifest []byte) time.Time {
	for line := range strings.Lines(string(manifest)) {
		if value, ok := strings.CutPrefix(line, "at: "); ok {
			at, _ := time.Parse(time.RFC3339, strings.Trim(strings.TrimSpace(value), `"`))
			return at
		}
	}
	return time.Time{}
}

// SameAsSent reports that the file attached to a Document now is the one in sent/, name and
// bytes.
func (s *Store) SameAsSent(folder, document string) (bool, error) {
	slot, err := ApplicationSlot(folder, document)
	if err != nil {
		return false, err
	}
	now, held, err := s.OpenAttached(slot)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer func() { _ = now.Close() }()
	then, info, err := s.OpenKept(folder, path.Join(sentDir, attachedDir, document, held.Name))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	defer func() { _ = then.Close() }()
	if info.Size() != held.Size {
		return false, nil
	}
	a, err := io.ReadAll(io.LimitReader(now, MaxAttachedSize+1))
	if err != nil {
		return false, err
	}
	b, err := io.ReadAll(io.LimitReader(then, MaxAttachedSize+1))
	if err != nil {
		return false, err
	}
	return bytes.Equal(a, b), nil
}
