package store

// What the Build (internal/build) reads from a Workspace and writes back to it.

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// ErrOutsideWorkspace marks a path that is a link leading out of the Workspace.
var ErrOutsideWorkspace = errors.New("is a link that leads outside the Workspace")

const (
	pdfExt = ".pdf"
	outDir = "out"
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
	if s.settingsDB != nil || s.applications != nil {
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
		case s.settingsDB != nil && rel == legacyWorkspaceFile:
			w, err := s.readWorkspace()
			return w.Raw, err
		case s.settingsDB != nil && filepath.Dir(rel) == profileDir:
			name := filepath.Base(rel)
			if name == masterProfileName || name == formAnswersFile || slices.Contains(profileFileNames, name) {
				return s.profileBytes(name)
			}
		case s.applications != nil && filepath.Base(rel) == metaFile:
			return s.editMetadata(filepath.Join(s.root, filepath.Dir(rel)))
		}
	}
	resolved, err := s.inside(path)
	if err != nil {
		return nil, err
	}
	info, err := os.Stat(resolved)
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
	return os.ReadFile(resolved)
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
// is refused, meta.yml because AppendDraft comes next and would replace it.
func (s *Store) PublishPDF(folder, name string, data []byte) (string, error) {
	return writing(s, func(s *Store) (string, error) {
		if err := s.applicationRecord(folder); err != nil {
			return "", err
		}
		if err := s.unlinked(filepath.Join(folder, "meta.yml")); err != nil {
			return "", err
		}
		return s.publish(filepath.Join(folder, outDir), name, data, folder)
	})
}

// PublishCVPDF writes cv/out/<cv>/name and removes that folder's other PDFs: a CV has
// one, so an older one (a renamed Owner) is replaced, not kept.
func (s *Store) PublishCVPDF(cv, name string, data []byte) (string, error) {
	return writing(s, func(s *Store) (string, error) { return s.publishCVPDF(cv, name, data) })
}

func (s *Store) publishCVPDF(cv, name string, data []byte) (string, error) {
	if cv != filepath.Base(cv) || strings.HasPrefix(cv, ".") {
		return "", fmt.Errorf("invalid CV name %q", cv)
	}
	dir := filepath.Join(s.root, cvDir, outDir, cv)
	path, err := s.publish(dir, name, data, "")
	if err != nil {
		return "", err
	}
	written, err := os.Stat(path)
	if err != nil {
		return "", err
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", err
	}
	for _, entry := range entries {
		if entry.Name() == name || !strings.HasSuffix(entry.Name(), pdfExt) {
			continue
		}
		old := filepath.Join(dir, entry.Name())
		// On a filesystem that ignores case, a differently spelled name is the new file.
		if info, err := os.Lstat(old); err != nil || os.SameFile(info, written) {
			continue
		}
		if err := s.fs().Remove(old); err != nil {
			return "", err
		}
	}
	return path, nil
}

// publish writes a PDF into dir, which it makes private if it is new. dir must lie in
// the Workspace and be reached through no symlink.
func (s *Store) publish(dir, name string, data []byte, folder string) (string, error) {
	if name != filepath.Base(name) || !strings.HasSuffix(name, pdfExt) {
		return "", fmt.Errorf("invalid PDF name %q", name)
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
		return "", err
	}
	if err := s.unlinked(dir); err != nil {
		return "", err
	}
	if err := s.fs().MkdirAll(dir, privateDirMode); err != nil {
		return "", err
	}
	path := filepath.Join(dir, name)
	if folder != "" && s.HasDocumentHistory() {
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
		if err = d.publish(data, "Rolecall", "Generated PDF", privateFileMode); err != nil {
			return "", err
		}
		return path, nil
	}
	if err := s.atomicWrite(path, data, privateFileMode); err != nil {
		return "", err
	}
	return path, nil
}

// AppendDraft records that an Application's Documents were built: a Lead or Shortlisted Application becomes a
// Draft. Any other Status is left alone, judged when the file is written, so a move made
// while the Build ran stands. It reports whether it wrote.
func (s *Store) AppendDraft(folder string, at time.Time) (bool, error) {
	return s.updateReport(folder, recordEdit{typed: func(r *applicationColumnsRow, was Application) error {
		if was.Status == StatusLead || was.Status == StatusShortlisted {
			r.appendStatus(StatusDraft, at)
		}
		return nil
	}, lines: func(lines []string) ([]string, error) {
		status := readApplication(folder, []byte(strings.Join(lines, "\n")+"\n")).Status
		if status != StatusLead && status != StatusShortlisted {
			return lines, nil
		}
		index, end := statusLogSpan(lines)
		if index < 0 {
			lines = append(lines, "status_log:")
			index, end = len(lines)-1, len(lines)
		}
		lines[index] = "status_log:"
		entry := "  - {status: " + StatusDraft + ", at: " + at.UTC().Format(time.RFC3339) + "}"
		return slices.Insert(lines, end, entry), nil
	}})
}
