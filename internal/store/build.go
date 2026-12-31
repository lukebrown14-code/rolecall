package store

// What the Build (internal/documents) reads from a Workspace and writes back to it.

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"
)

// ErrOutsideWorkspace marks a path that is a link leading out of the Workspace.
var ErrOutsideWorkspace = errors.New("is a link that leads outside the Workspace")

const (
	pdfExt  = ".pdf"
	docxExt = ".docx"
	outDir  = "out"
	// opRead is the operation an os.PathError from here names.
	opRead = "read"
)

// ReadBuildFile reads a file a Build is made from, as it is on disk. A missing file, or
// one that would be a folder, satisfies os.IsNotExist. The Build's inputs may be written
// by an AI, so a link that leads outside the Workspace is ErrOutsideWorkspace.
func (s *Store) ReadBuildFile(path string) ([]byte, error) {
	// The build records and rechecks these inputs by their historical
	// names. Resolve structured inputs from the same snapshot format used
	// by the editor, including for newly created records with no legacy file.
	if s.Imported() {
		root, err := Absolute(s.root)
		if err != nil {
			return nil, err
		}
		absolute, err := Absolute(path)
		if err != nil {
			return nil, err
		}
		rel, err := filepath.Rel(root, absolute)
		if err != nil || !filepath.IsLocal(rel) {
			return nil, ErrOutsideWorkspace
		}
		switch {
		case rel == legacyWorkspaceFile:
			w, err := s.readWorkspace()
			return w.Raw, err
		case filepath.Dir(rel) == profileDir:
			name := filepath.Base(rel)
			if name == masterProfileName || name == formAnswersFile || slices.Contains(profileFileNames, name) {
				return s.profileBytes(name)
			}
		case filepath.Base(rel) == metaFile:
			return s.editMetadata(filepath.Join(s.root, filepath.Dir(rel)))
		}
	}
	resolved, err := orAfterTrade(path, s.inside)
	if err != nil {
		return nil, err
	}
	info, err := orAfterTrade(resolved, os.Stat)
	if err != nil {
		return nil, err
	}
	if info.IsDir() {
		return nil, &os.PathError{Op: opRead, Path: path, Err: os.ErrNotExist}
	}
	// A pipe or device would block the Build, or never end.
	if !info.Mode().IsRegular() {
		return nil, &os.PathError{Op: opRead, Path: path, Err: errors.New("is not a regular file")}
	}
	return orAfterTrade(resolved, os.ReadFile)
}

// Absolute is filepath.Abs, but it starts from where the working folder really is, not
// from the name it was reached by. When that name is a link (every macOS temp folder),
// a relative path then means what the system takes it to mean.
func Absolute(path string) (string, error) {
	if filepath.IsAbs(path) {
		return filepath.Clean(path), nil
	}
	wd, err := os.Getwd()
	if err != nil {
		return "", err
	}
	if wd, err = filepath.EvalSymlinks(wd); err != nil {
		return "", err
	}
	return filepath.Join(wd, path), nil
}

// inside resolves path's links and refuses one that ends outside the Workspace.
func (s *Store) inside(path string) (string, error) {
	// Both made absolute before their links are followed, so that they compare.
	resolved, err := resolve(path)
	if err != nil {
		return "", err
	}
	root, err := resolve(s.root)
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(root, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", &os.PathError{Op: opRead, Path: path, Err: ErrOutsideWorkspace}
	}
	return resolved, nil
}

// unlinked refuses (ErrLinked) a path to write that is a symlink, or is under one in the
// Workspace.
// What does not exist yet is fine: the write makes it.
func (s *Store) unlinked(path string) error {
	absolute, err := Absolute(path)
	if err != nil {
		return err
	}
	root, err := Absolute(s.root)
	if err != nil {
		return err
	}
	rel, err := filepath.Rel(root, absolute)
	if err != nil || !filepath.IsLocal(rel) {
		return &os.PathError{Op: opWrite, Path: path, Err: ErrOutsideWorkspace}
	}
	at := root
	for part := range strings.SplitSeq(rel, string(filepath.Separator)) {
		at = filepath.Join(at, part)
		info, err := os.Lstat(at)
		switch {
		case errors.Is(err, os.ErrNotExist):
			return nil
		case err != nil:
			return err
		case info.Mode()&os.ModeSymlink != 0:
			return &os.PathError{Op: opWrite, Path: at, Err: ErrLinked}
		}
	}
	return nil
}

// resolve is path as an absolute path with every link followed.
func resolve(path string) (string, error) {
	absolute, err := Absolute(path)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(absolute)
}

// ContactOmit is the Contact fields workspace.json's contactOmit leaves off the header
// of a Track's Application documents. A missing or wrongly shaped value omits nothing.
func (s *Store) ContactOmit(track string) ([]string, error) {
	w, err := s.readWorkspace()
	if err != nil {
		return nil, err
	}
	var omit map[string][]string
	if json.Unmarshal(w.Values["contactOmit"], &omit) != nil {
		return nil, nil
	}
	return omit[track], nil
}

// PublishPDF writes a built PDF to out/name in an Application folder, replacing one of
// that name in one step, and returns where it is. An out/ or a meta.yml that is a symlink
// is refused, meta.yml because AppendDraft comes next and would replace it. The path is returned
// with an UnfinishedError too, as the PDF is then there.
func (s *Store) PublishPDF(folder, name string, data []byte) (string, error) {
	return writing(s, func(s *Store) (string, error) {
		if err := s.applicationRecord(folder); err != nil {
			return "", err
		}
		if err := s.unlinked(filepath.Join(folder, metaFile)); err != nil {
			return "", err
		}
		return s.publishPDF(folder, name, data)
	})
}

// PublishCVPDF writes cv/out/<cv>/name and removes that folder's other PDFs: a CV has
// one, so an older one (a renamed Owner) is replaced. Each PDF that goes is first copied to
// .previous/ there. The path is returned with an UnfinishedError too, and on Windows with a cleanup
// error, when the new file was written but the old one remains.
func (s *Store) PublishCVPDF(cv, name string, data []byte) (string, error) {
	return writing(s, func(s *Store) (string, error) { return s.publishCVPDF(cv, name, data) })
}

// builtPDF is a PDF that a new one replaces, as it was when it was copied.
type builtPDF struct {
	path string
	info os.FileInfo
	was  *earlierFile
}

func (s *Store) publishCVPDF(cv, name string, data []byte) (string, error) {
	if cv != filepath.Base(cv) || strings.HasPrefix(cv, ".") {
		return "", fmt.Errorf("invalid CV name %q", cv)
	}
	dir := filepath.Join(s.root, cvDir, outDir, cv)
	if err := s.makePDFFolder(dir, name); err != nil {
		return "", err
	}
	path := filepath.Join(dir, name)
	olds, err := s.keepBuiltPDFs(dir)
	if err != nil {
		return "", err
	}
	// The one replaced. On a filesystem that ignores case it may be spelled otherwise.
	var before *earlierFile
	if was, err := identify(path); err == nil {
		i := sameEntry(path, was, len(olds), func(i int) (string, os.FileInfo) { return filepath.Base(olds[i].path), olds[i].info })
		if i < 0 {
			return "", &os.PathError{Op: opWrite, Path: path, Err: errNoCopy}
		}
		before = olds[i].was // which has a copy. What is there now may not
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	var written os.FileInfo
	err = s.exchange(path, data, privateFileMode, before, keptBeside, func(temp string) (err error) {
		now, err := readIfPresent(path)
		if err == nil && ((now == nil) != (before == nil) || before != nil && !bytes.Equal(now, before.data)) {
			err = &os.PathError{Op: opWrite, Path: path, Err: ErrReplacedChanged}
		}
		if err != nil {
			return err
		}
		written, err = identify(temp) // before the rename takes the temporary name away
		return err
	})
	if left, ok := errors.AsType[*UnfinishedError](err); ok && before == nil && len(olds) > 0 {
		left.Kept, left.Both = keptBeside, true // the older one has another name, and is still there
	}
	if err != nil && !Made(err) {
		return "", err
	}
	if err != nil && !keptBoth(err) {
		return path, err
	}
	both := err
	if err := s.removeBuiltPDFs(olds, written); err != nil {
		if left, ok := errors.AsType[*UnfinishedError](err); ok {
			left.InUse = name
			return path, withOther(left, both) // the build is saved, and the older one is gone
		}
		if runtime.GOOS == windowsOS {
			return path, err
		}
		return path, withOther(&UnfinishedError{InUse: name, Kept: keptBeside, Both: true, Cause: err}, both)
	}
	return path, both
}

// errNoCopy refuses to replace what is no file, such as a link or a folder: it has no copy.
var errNoCopy = errors.New("is taken by something that Rolecall did not build and cannot copy. Move it away, then build again")

// keepBuiltPDFs makes a confirmed copy of every PDF file in dir and returns them. A link or a folder
// is not copied, so it is not among them.
func (s *Store) keepBuiltPDFs(dir string) ([]builtPDF, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var olds []builtPDF
	for _, entry := range entries {
		if !strings.EqualFold(filepath.Ext(entry.Name()), pdfExt) {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		info, err := identify(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() {
			continue
		}
		old, err := readEarlier(path)
		if err != nil {
			return nil, err
		}
		if old == nil {
			continue
		}
		if err := s.keepBeside(old); err != nil {
			return nil, err
		}
		olds = append(olds, builtPDF{path, info, old})
	}
	return olds, nil
}

// removeBuiltPDFs removes the PDFs that written replaces. One that is not the file that was
// copied, because another has taken its name since, stays. An UnfinishedError is a removal that was
// made and not confirmed.
func (s *Store) removeBuiltPDFs(olds []builtPDF, written os.FileInfo) error {
	var unconfirmed error
	for _, old := range olds {
		now, err := identify(old.path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return err
		}
		if os.SameFile(now, written) || !os.SameFile(now, old.info) || now.Size() != old.info.Size() || !now.ModTime().Equal(old.info.ModTime()) {
			continue
		}
		if err := s.takeAway(old.path, keptBeside, holding(old.was.data), nil); err != nil {
			return err
		}
		unconfirmed = cmp.Or(unconfirmed, s.confirmDeleted(old.path, keptBeside))
	}
	return unconfirmed
}

// makePDFFolder makes dir, private if it is new, for a PDF called name. dir must lie in the
// Workspace and be reached through no symlink.
func (s *Store) makePDFFolder(dir, name string) error {
	if name != filepath.Base(name) || !strings.HasSuffix(name, pdfExt) {
		return fmt.Errorf("invalid PDF name %q", name)
	}
	// The nearest folder that exists is checked first, so nothing is made outside.
	existing := dir
	for {
		if _, err := os.Lstat(existing); !errors.Is(err, os.ErrNotExist) {
			break
		}
		existing = filepath.Dir(existing)
	}
	if _, err := s.inside(existing); err != nil {
		return err
	}
	if err := s.unlinked(dir); err != nil {
		return err
	}
	return s.fs().MkdirAll(dir, privateDirMode)
}

// publishPDF writes a PDF to the out/ of an Application folder. Its history keeps the one there.
func (s *Store) publishPDF(folder, name string, data []byte) (string, error) {
	if err := s.makePDFFolder(filepath.Join(folder, outDir), name); err != nil {
		return "", err
	}
	d, err := s.document(folder, outDir+"/"+name)
	if err != nil {
		return "", err
	}
	if draft := exportDraft(name); draft != "" {
		source, err := readIfPresent(filepath.Join(folder, draft))
		if err != nil {
			return "", err
		}
		d.source = sumDocument(source)
	}
	if err = d.publish(data, "Rolecall", "Generated PDF", privateFileMode); err != nil && !Made(err) {
		return "", err
	}
	return filepath.Join(folder, outDir, name), err
}

// AppendDraft records that an Application's Documents were built: a Lead or Shortlisted Application becomes a
// Draft. Any other Status is left alone, judged when the file is written, so a move made
// while the Build ran stands. It reports whether it wrote.
func (s *Store) AppendDraft(folder string, at time.Time) (bool, error) {
	return s.updateReport(folder, changeFields(func(was Application) fieldChange {
		if was.Status != StatusLead && was.Status != StatusShortlisted {
			return fieldChange{}
		}
		return fieldChange{status: StatusDraft, at: at}
	}))
}
