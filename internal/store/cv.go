package store

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"
)

// cvDir is the Workspace folder that holds CVs: each cv/<name>.md is one, built by
// build_cv into cv/out/<name>/. The resume or export create-profile
// imported also sits here; only Markdown files are CVs.
const cvDir = "cv"

// generalCV is the CV listed first: the Owner's everyday untailored resume.
const generalCV = "general"

// CV is a general resume written from the Profile for no Application. Path is
// Workspace-relative; PDF is the built PDF's file name in OutDir, or "" before a build.
// Stale marks a PDF older than the Markdown, so it no longer shows the latest edit.
type CV struct {
	Name, Path, Body string
	OutDir, PDF      string
	Stale            bool
}

// FileName is the CV's Markdown file name, as the Profile screen lists it.
func (c CV) FileName() string { return c.Name + ".md" }

// CVs reads every cv/*.md, general first and the rest by name. A Workspace with no cv/
// folder has none.
func (s *Store) CVs() ([]CV, error) {
	entries, err := readDir(filepath.Join(s.root, cvDir))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var cvs []CV
	for _, entry := range entries {
		name, ok := strings.CutSuffix(entry.Name(), ".md")
		if !ok || name == "" || !entry.Type().IsRegular() {
			continue
		}
		cv, err := s.readCV(name)
		if err != nil {
			return nil, err
		}
		cvs = append(cvs, cv)
	}
	slices.SortStableFunc(cvs, func(a, b CV) int {
		switch {
		case a.Name == generalCV:
			return -1
		case b.Name == generalCV:
			return 1
		}
		return strings.Compare(a.Name, b.Name)
	})
	return cvs, nil
}

// readCV reads cv/<name>.md and finds its built PDF: the newest PDF in cv/out/<name>/.
func (s *Store) readCV(name string) (CV, error) {
	rel := filepath.Join(cvDir, name+".md")
	path := filepath.Join(s.root, rel)
	b, err := orAfterTrade(path, os.ReadFile)
	if err != nil {
		return CV{}, err
	}
	info, err := orAfterTrade(path, os.Stat)
	if err != nil {
		return CV{}, err
	}
	cv := CV{Name: name, Path: filepath.ToSlash(rel), Body: DocumentText(string(b)), OutDir: filepath.Join(s.root, cvDir, outDir, name)}
	pdfs, err := readDir(cv.OutDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return CV{}, err
	}
	var built time.Time
	for _, pdf := range pdfs {
		if !pdf.Type().IsRegular() || !strings.EqualFold(filepath.Ext(pdf.Name()), ".pdf") {
			continue
		}
		pdfInfo, err := entryInfo(cv.OutDir, pdf)
		if err != nil {
			return CV{}, err
		}
		if cv.PDF == "" || pdfInfo.ModTime().After(built) {
			cv.PDF, built = pdf.Name(), pdfInfo.ModTime()
		}
	}
	cv.Stale = cv.PDF != "" && info.ModTime().After(built)
	return cv, nil
}

// cvName is what may name a CV file.
var cvName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9_-]*$`)

// CVName is the CV that "general", "general.md" or "cv/general.md" asks for: the <name> of
// cv/<name>.md. ok is false when it names no CV.
func CVName(name string) (stem string, ok bool) {
	stem = strings.TrimSuffix(strings.TrimPrefix(strings.TrimSpace(name), cvDir+"/"), ".md")
	return stem, cvName.MatchString(stem)
}

// ErrCVExists reports a CV that WriteCV was not told to replace.
var ErrCVExists = errors.New("the CV already exists")

// CVSpellingError reports a CV asked for in other capitals than its file has. Where the
// disk ignores case, writing it would write that file.
type CVSpellingError struct {
	// Name is the CV as its file spells it.
	Name string
}

func (e *CVSpellingError) Error() string { return "the CV is spelled " + e.Name }

// CheckCVSpelling returns a *CVSpellingError when cv/ spells cv/<name>.md in other
// capitals. Where the disk ignores case, reading or writing the name would reach that file.
// Everything that opens a CV by a name it was given asks first.
func (s *Store) CheckCVSpelling(name string) error {
	file := name + documentExt
	entries, err := readDirFor(filepath.Join(s.root, cvDir), file)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	for _, entry := range entries {
		if entry.Name() != file && strings.EqualFold(entry.Name(), file) {
			return &CVSpellingError{Name: strings.TrimSuffix(entry.Name(), filepath.Ext(entry.Name()))}
		}
	}
	return nil
}

// WriteCV writes cv/<name>.md, private to the Owner, and reports whether it replaced one.
// cv/ also holds what the Owner wrote or imported, so a file already there is replaced
// only when replace is set, and only a regular file is. No other file in cv/ is touched
// but the copy KeepingPrevious makes.
func (s *Store) WriteCV(name string, data []byte, replace bool) (replaced bool, err error) {
	return writing(s, func(s *Store) (bool, error) { return s.writeCV(name, data, replace) })
}

func (s *Store) writeCV(name string, data []byte, replace bool) (replaced bool, err error) {
	if !cvName.MatchString(name) {
		return false, fmt.Errorf("invalid CV name %q", name)
	}
	dir := filepath.Join(s.root, cvDir)
	if err := s.fs().MkdirAll(dir, privateDirMode); err != nil {
		return false, err
	}
	if _, err := s.inside(dir); err != nil {
		return false, err
	}
	file := name + ".md"
	if err := s.CheckCVSpelling(name); err != nil {
		return false, err
	}
	path := filepath.Join(dir, file)
	// Every CV that is replaced is kept; .previous/ holds only one.
	var kept []byte
	if replace {
		if kept, err = s.keepReplacedCV(name, path, data); err != nil {
			return false, err
		}
	}
	// Looked at again just before the rename, so a file that appeared meanwhile is kept.
	err = s.replace(path, data, privateFileMode, keptDeleted, func() error {
		if kept != nil {
			if now, err := readRegular(path); err != nil || !bytes.Equal(now, kept) {
				return &os.PathError{Op: opWrite, Path: path, Err: ErrReplacedChanged}
			}
		}
		info, err := os.Lstat(path)
		switch {
		case errors.Is(err, fs.ErrNotExist):
			replaced = false
			return nil
		case err != nil:
			return err
		case !replace:
			return ErrCVExists
		case !info.Mode().IsRegular():
			return &os.PathError{Op: opWrite, Path: path, Err: errors.New("is not a regular file")}
		}
		replaced = true
		return nil
	})
	if err != nil && !Made(err) {
		return false, err
	}
	return replaced, err
}

// OpenCVPDF opens a CV's built PDF for download, never through a link. A CV with no PDF,
// or one whose PDF is gone, satisfies os.ErrNotExist. The caller closes it.
func (s *Store) OpenCVPDF(cv CV) (io.ReadSeekCloser, string, time.Time, error) {
	if cv.PDF == "" || cv.Name == "" || cv.Name != filepath.Base(cv.Name) || strings.HasPrefix(cv.Name, ".") ||
		cv.PDF != filepath.Base(cv.PDF) {
		return nil, "", time.Time{}, os.ErrNotExist
	}
	dir, err := realDir(s.root, nil, cvDir, outDir, cv.Name)
	if errors.Is(err, os.ErrNotExist) || errors.Is(err, errLinkedFolder) {
		return nil, "", time.Time{}, os.ErrNotExist
	}
	if err != nil {
		return nil, "", time.Time{}, err
	}
	f, err := openRegular(filepath.Join(dir, cv.PDF))
	if err != nil {
		return nil, "", time.Time{}, err
	}
	info, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, "", time.Time{}, err
	}
	return f, cv.PDF, info.ModTime(), nil
}

// openRegular opens a regular file, so a link put in its place is never followed.
func openRegular(path string) (*os.File, error) {
	seen, err := orAfterTrade(path, os.Lstat)
	if err != nil {
		return nil, err
	}
	pinned(seen)
	if !seen.Mode().IsRegular() {
		return nil, &os.PathError{Op: opRead, Path: path, Err: errors.New("not a regular file")}
	}
	f, err := orAfterTrade(path, os.Open)
	if err != nil {
		return nil, err
	}
	// The very file looked at, so never a link put in its place since.
	info, err := f.Stat()
	if err == nil && !os.SameFile(seen, info) {
		err = &os.PathError{Op: opRead, Path: path, Err: errors.New("changed while it was opened")}
	}
	if err != nil {
		_ = f.Close()
		return nil, err
	}
	return f, nil
}
