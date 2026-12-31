package store

import (
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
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
	return orAfterTrade(path, func(path string) ([]byte, error) {
		info, err := os.Lstat(path)
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			return nil, &os.PathError{Op: "read", Path: path, Err: fmt.Errorf("not a regular file")}
		}
		return os.ReadFile(path)
	})
}

func (s *Store) readFolder(a *Application) error { return s.readFolderFrom(a, nil) }

// readFolderFrom is readFolder with the Application's documentSources already read, or
// nil to look them up.
func (s *Store) readFolderFrom(a *Application, sources documentSources) error {
	dirEntries, err := readDir(a.Folder)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var (
		hasAttached, hasOut                          bool
		jdEntry, resumeEntry, letterEntry, gapsEntry os.DirEntry
	)
	for _, e := range dirEntries {
		typ := e.Type()
		switch e.Name() {
		case jdFile:
			if typ.IsRegular() {
				a.HasJD, jdEntry = true, e
			}
		case "notes.md":
			a.HasNotes = typ.IsRegular()
		case fitFile:
			a.HasFit = typ.IsRegular()
		case gapsFile:
			if typ.IsRegular() {
				a.HasGaps, gapsEntry = true, e
			}
		case resumeFile:
			if typ.IsRegular() {
				a.HasResume, resumeEntry = true, e
			}
		case coverLetterFile:
			if typ.IsRegular() {
				a.HasCoverLetter, letterEntry = true, e
			}
		case sentDir:
			a.HasSent = typ.IsDir()
		case attachedDir:
			hasAttached = typ.IsDir()
		case outDir:
			hasOut = typ.IsDir()
		}
	}

	changed := map[string]time.Time{}
	draftDigests := map[string][]byte{}
	if !a.HasResume {
		draftDigests[resumeFile] = nil
	}
	if !a.HasCoverLetter {
		draftDigests[coverLetterFile] = nil
	}
	for _, doc := range []struct {
		name  string
		entry os.DirEntry
		text  *bool
	}{
		{jdFile, jdEntry, &a.JDHasText},
		{resumeFile, resumeEntry, &a.ResumeHasText},
		{coverLetterFile, letterEntry, &a.CoverLetterHasText},
		{gapsFile, gapsEntry, &a.GapsHasText},
	} {
		if doc.entry == nil {
			continue
		}
		info, err := entryInfo(a.Folder, doc.entry)
		if err != nil {
			if os.IsNotExist(err) {
				continue
			}
			return err
		}
		changed[doc.name] = info.ModTime()
		hasText, digest, err := s.docInfo(filepath.Join(a.Folder, doc.name), info)
		if err != nil {
			return err
		}
		*doc.text = hasText
		if doc.name == jdFile && s.Imported() {
			// A replacement ad may leave every metadata field unchanged.
			a.Revision += ":" + hex.EncodeToString(digest[:])
		}
		if doc.name == resumeFile || doc.name == coverLetterFile {
			d := digest
			draftDigests[doc.name] = d[:]
		}
	}
	if hasAttached {
		if err := readAttached(a, changed); err != nil {
			return err
		}
	}
	var entries []os.DirEntry
	if hasOut {
		entries, err = readDir(filepath.Join(a.Folder, outDir))
		if err != nil && !os.IsNotExist(err) {
			return err
		}
	}
	resume, letter, err := a.readBuiltPDFs(entries)
	if err != nil {
		return err
	}
	a.ResumeBuilt, a.CoverLetterBuilt = resume.name != "", letter.name != ""
	// An emptied document holds no newer text, and no build would replace its PDF.
	a.ResumeOutOfDate = a.ResumeBuilt && a.ResumeHasText && changed[resumeFile].Sub(resume.at) > builtSlack
	a.CoverLetterOutOfDate = a.CoverLetterBuilt && a.CoverLetterHasText && changed[coverLetterFile].Sub(letter.at) > builtSlack
	if s.Imported() {
		if err := s.checkAttachments(a, sources, draftDigests); err != nil {
			return err
		}
		a.currentResumePDF, a.currentLetterPDF = resume.name, letter.name
		if err := s.checkExports(a, sources, draftDigests, resume.name, letter.name); err != nil {
			return err
		}
	}
	if done, total := a.ReadySteps(); done == total {
		a.Documents = DocsReady
		return nil
	}
	if a.ResumeHasText {
		a.Documents = DocsWritten
	}
	return nil
}

func (a *Application) readBuiltPDFs(entries []os.DirEntry) (newestPDF, newestPDF, error) {
	var resume, letter newestPDF
	for _, e := range entries {
		if !e.Type().IsRegular() || filepath.Ext(e.Name()) != pdfExt {
			continue
		}
		info, err := entryInfo(filepath.Join(a.Folder, outDir), e)
		if os.IsNotExist(err) {
			continue // replaced or removed since the folder was listed
		}
		if err != nil {
			return resume, letter, err
		}
		a.PDFs = append(a.PDFs, e.Name())
		if pdfOf(e.Name(), AttachedResume) {
			resume.see(e.Name(), info.ModTime())
		}
		if pdfOf(e.Name(), AttachedCoverLetter) {
			letter.see(e.Name(), info.ModTime())
		}
	}
	return resume, letter, nil
}

// newestPDF is the last written PDF of one Document: an older one of another name, left by
// an earlier build, says nothing about the text now.
type newestPDF struct {
	name string
	at   time.Time
}

func (n *newestPDF) see(name string, at time.Time) {
	if !at.Before(n.at) {
		n.name, n.at = name, at
	}
}
