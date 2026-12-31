package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// An Application id is its folder under jobs/, "<track>/<folder>", as clients of the core
// name it: an MCP tool's argument, a Desktop app address. It is hostile until
// ResolveApplicationID has checked it.

// PathProblem is why a path or an id was refused.
type PathProblem int

const (
	PathInvalid    PathProblem = iota + 1 // not an id, or it leads where it may not
	PathMissing                           // nothing is there
	PathUnreadable                        // it could not be looked at
	PathLinked                            // it is, or is under, a link in the Workspace
)

// PathError is a refused path or id. Path and Reason are safe to show: neither carries
// anything read from a file.
type PathError struct {
	Problem PathProblem
	// Path is the file or folder the refusal is about, or "" for an id that names none.
	Path   string
	Reason string
}

func (e *PathError) Error() string {
	if e.Path == "" {
		return e.Reason
	}
	return e.Path + ": " + e.Reason
}

// applicationIDParts is how many parts an id has: a Track and a folder.
const applicationIDParts = 2

// noAccess is the reason for a path the system will not open.
const noAccess = "cannot be accessed"

// ResolveApplicationID turns a client's id into an Application folder under jobs/ in the
// Workspace at root. The id must be exactly "<track>/<folder>", must not be absolute or
// hold "..", ".", a backslash or an empty part. The folder must not be a symlink that
// leads outside jobs/, nor its meta.yml one that leads outside the Workspace. Every error
// is a *PathError. A caller that shows meta.yml also asks MetaInJobs; one that writes
// also refuses symlinks.
func ResolveApplicationID(root, id string) (string, error) {
	return (&Store{root: root}).ResolveApplicationID(id)
}

// ResolveApplicationID checks the folder and requires a record in this Store.
func (s *Store) ResolveApplicationID(id string) (string, error) {
	root := s.root
	invalid := func(reason string) (string, error) { return "", &PathError{Problem: PathInvalid, Reason: reason} }
	switch {
	case id == "":
		return invalid("id is required")
	case filepath.IsAbs(id) || strings.HasPrefix(id, "/"):
		return invalid("id must be a path under jobs/, not an absolute path")
	case strings.ContainsRune(id, '\\'):
		return invalid("id must use forward slashes")
	}
	parts := strings.Split(id, "/")
	if len(parts) != applicationIDParts {
		return invalid("id must be a Track and a folder under jobs/, like SWE/acme-engineer")
	}
	for _, part := range parts {
		if part == "" || part == "." || part == ".." {
			return invalid("id must not hold an empty, . or .. part")
		}
	}
	folder := filepath.Join(root, "jobs", parts[0], parts[1])
	resolved, err := resolveInJobs(root, folder)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(resolved)
	if err != nil {
		return "", &PathError{Problem: PathUnreadable, Path: folder, Reason: noAccess}
	}
	if !info.IsDir() {
		return "", &PathError{Problem: PathInvalid, Path: folder, Reason: "is not a folder"}
	}
	if s.Imported() {
		err := s.application(folder)
		_, malformed := errors.AsType[*ParseError](err)
		switch {
		case err == nil, malformed:
			return folder, nil // a malformed record is there; whatever uses it says what is wrong
		case errors.Is(err, ErrLinked):
			return "", &PathError{Problem: PathLinked, Path: folder, Reason: ErrLinked.Error()}
		case errors.Is(err, os.ErrNotExist):
			return "", &PathError{Problem: PathMissing, Path: folder, Reason: "cannot read Application"}
		}
		return "", &PathError{Problem: PathUnreadable, Path: folder, Reason: "cannot read Application"}
	}
	meta := filepath.Join(folder, metaFile)
	if _, err := os.Lstat(meta); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", &PathError{Problem: PathMissing, Path: folder, Reason: "is not an Application (no meta.yml)"}
		}
		return "", &PathError{Problem: PathUnreadable, Path: meta, Reason: noAccess}
	}
	if _, err := ResolveWithin(root, meta); err != nil {
		return "", err
	}
	return folder, nil
}

// ResolveWithin resolves path's symlinks and refuses one that leads outside the
// Workspace at root. Every error is a *PathError.
func ResolveWithin(root, path string) (string, error) {
	return resolveUnder(root, path, "is a symlink that leads outside the Workspace")
}

// MetaInJobs reports that the Application folder's meta.yml is a file of jobs/: not a
// link that leads anywhere else.
func MetaInJobs(root, folder string) bool {
	meta := filepath.Join(folder, metaFile)
	info, err := os.Lstat(meta)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return true // nothing to read through
	case err != nil:
		return false
	case info.Mode()&fs.ModeSymlink == 0:
		return true
	}
	_, err = resolveInJobs(root, meta)
	return err == nil
}

// resolveInJobs is ResolveWithin, then the same for jobs/: a link to another part of the
// Workspace is not an Application's folder or file either.
func resolveInJobs(root, path string) (string, error) {
	if _, err := ResolveWithin(root, path); err != nil {
		return "", err
	}
	return resolveUnder(filepath.Join(root, "jobs"), path, "is a symlink that leads outside jobs/")
}

func resolveUnder(dir, path, outside string) (string, error) {
	resolved, err := orAfterTrade(path, filepath.EvalSymlinks)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return "", &PathError{Problem: PathMissing, Path: path, Reason: "does not exist"}
		}
		return "", &PathError{Problem: PathUnreadable, Path: path, Reason: noAccess}
	}
	resolvedDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return "", &PathError{Problem: PathUnreadable, Path: dir, Reason: noAccess}
	}
	rel, err := filepath.Rel(resolvedDir, resolved)
	if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return "", &PathError{Problem: PathInvalid, Path: path, Reason: outside}
	}
	return resolved, nil
}
