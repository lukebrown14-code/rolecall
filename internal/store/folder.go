package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const resumeFile = "resume.md"

const gapsFile = "gaps.md"
const jdFile = "jd.md"

// metaFile is the file that makes a folder an Application.
const metaFile = "meta.yml"

// fitFile is the reasoning behind `fit`.
const fitFile = "fit.md"

const coverLetterFile = "cover-letter.md"

// builtSlack is how much newer than its PDF a document has to be before the PDF counts as
// out of date (SCHEMA.md, Documents state). Closer times cannot tell: a file clock can be
// coarse, and a clone or a copy writes a folder's files one after another, a document after
// its PDF among them.
const builtSlack = 2 * time.Second

// readRegular reads a harness-written doc in an Application folder, refusing anything
// that is not a regular file (a symlink above all), so no file outside the Workspace is
// read through one.
func readRegular(path string) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, &os.PathError{Op: "read", Path: path, Err: fmt.Errorf("not a regular file")}
	}
	return os.ReadFile(path)
}

func (s *Store) readFolder(a *Application) error { return s.readFolderFrom(a, nil) }

// readFolderFrom is readFolder with the Application's documentSources already read, or
// nil to look them up.
func (s *Store) readFolderFrom(a *Application, sources documentSources) error {
	flags := []struct {
		name string
		dest *bool
		dir  bool
	}{
		{jdFile, &a.HasJD, false}, {"notes.md", &a.HasNotes, false}, {fitFile, &a.HasFit, false}, {gapsFile, &a.HasGaps, false}, {resumeFile, &a.HasResume, false}, {coverLetterFile, &a.HasCoverLetter, false}, {"sent", &a.HasSent, true},
	}
	changed := map[string]time.Time{}
	for _, f := range flags {
		// Lstat: a symlinked doc or sent/ is not the harness's file, so it does not count.
		info, err := os.Lstat(filepath.Join(a.Folder, f.name))
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			return err
		}
		if f.dir {
			*f.dest = info.IsDir()
		} else {
			*f.dest = info.Mode().IsRegular()
		}
		changed[f.name] = info.ModTime()
	}

	for _, doc := range []struct {
		name    string
		present bool
		text    *bool
	}{
		{jdFile, a.HasJD, &a.JDHasText},
		{resumeFile, a.HasResume, &a.ResumeHasText},
		{coverLetterFile, a.HasCoverLetter, &a.CoverLetterHasText},
		{gapsFile, a.HasGaps, &a.GapsHasText},
	} {
		if !doc.present {
			continue
		}
		b, err := readRegular(filepath.Join(a.Folder, doc.name))
		if err != nil {
			return err
		}
		*doc.text = strings.TrimSpace(string(b)) != ""
		if doc.name == jdFile && s.applications != nil {
			// A replacement ad may leave every metadata field unchanged.
			a.Revision += ":" + string(revisionOf(b))
		}
	}
	if err := readAttached(a, changed); err != nil {
		return err
	}
	var entries []os.DirEntry
	out, err := realDir(a.Folder, nil, "out")
	switch {
	case err == nil:
		entries, err = os.ReadDir(out)
		if err != nil && !os.IsNotExist(err) {
			return err
		}
	case !os.IsNotExist(err) && !errors.Is(err, errLinkedFolder):
		return err
	}
	// built is when the newest PDF of each Document was written: an older one of another
	// name, left by an earlier build, says nothing about the text now.
	var resumeAt, letterAt time.Time
	var resumePDF, letterPDF string
	resume, letter := false, false
	for _, e := range entries {
		if !e.Type().IsRegular() || filepath.Ext(e.Name()) != pdfExt {
			continue
		}
		info, err := e.Info()
		if os.IsNotExist(err) {
			continue // replaced or removed since the folder was listed
		}
		if err != nil {
			return err
		}
		a.PDFs = append(a.PDFs, e.Name())
		if pdfOf(e.Name(), AttachedResume) {
			if !info.ModTime().Before(resumeAt) {
				resumePDF = e.Name()
			}
			resume, resumeAt = true, later(resumeAt, info.ModTime())
		}
		if pdfOf(e.Name(), AttachedCoverLetter) {
			if !info.ModTime().Before(letterAt) {
				letterPDF = e.Name()
			}
			letter, letterAt = true, later(letterAt, info.ModTime())
		}
	}
	a.ResumeBuilt, a.CoverLetterBuilt = resume, letter
	// An emptied document holds no newer text, and no build would replace its PDF.
	a.ResumeOutOfDate = resume && a.ResumeHasText && changed[resumeFile].Sub(resumeAt) > builtSlack
	a.CoverLetterOutOfDate = letter && a.CoverLetterHasText && changed[coverLetterFile].Sub(letterAt) > builtSlack
	if s.HasDocumentHistory() {
		if err := s.checkAttachments(a, sources); err != nil {
			return err
		}
		a.currentResumePDF, a.currentLetterPDF = resumePDF, letterPDF
		if err := s.checkExports(a, sources, resumePDF, letterPDF); err != nil {
			return err
		}
	}
	if a.ResumePDFReady() && (a.ResumeOnly || a.CoverLetterPDFReady()) {
		a.Documents = DocsReady
		return nil
	}
	if a.ResumeHasText {
		a.Documents = DocsWritten
	}
	return nil
}

func later(a, b time.Time) time.Time {
	if b.After(a) {
		return b
	}
	return a
}
