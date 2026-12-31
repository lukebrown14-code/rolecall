package store

import (
	"cmp"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// BrokenFolder is one finding of the folder check: an Application folder needing attention,
// as its path relative to the Workspace ("jobs/SWE/orphan") and what is wrong.
type BrokenFolder struct {
	Folder  string
	Problem string
}

// ArchiveDir is the migration archive under jobs/: read-only, and no reader opens it
// (SCHEMA.md).
const ArchiveDir = "_archive"

// nonTrackJobsEntries are the folders directly under jobs/ that hold no Applications
// (SCHEMA.md): the migration archive and the manual Sweep records.
var nonTrackJobsEntries = []string{ArchiveDir, ManualSweepsDir}

// symlinkProblem is the finding for jobs/, a track or an Application folder that is a
// symlink. The check never follows one, so what is behind it is not read.
const symlinkProblem = "symlink, not read"

// BrokenFolders reports jobs/, a track or an Application folder that is a symlink (named,
// never followed), the folders under jobs/ that hold no meta.yml, a record that cannot be read, and, among
// Applications not Dismissed, an empty jd.md, a fit set while jd.md is empty, a url that is
// a page of search results, and a url another Application already has. `rolecall doctor` and
// the check_workspace tool show it. Read-only: it writes nothing.
func (s *Store) BrokenFolders() ([]BrokenFolder, error) {
	jobs := filepath.Join(s.root, "jobs")
	if info, err := os.Lstat(jobs); err == nil && info.Mode()&fs.ModeSymlink != 0 {
		// Reads of jobs/ would follow it, and writes refuse it, so it is a finding of its own.
		return []BrokenFolder{{s.relativePath(jobs), symlinkProblem}}, nil
	}
	tracks, err := os.ReadDir(filepath.Join(s.root, "jobs"))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var found []BrokenFolder
	addresses := map[string][]string{} // url_key -> the folders saved with it, in scan order
	for _, track := range tracks {
		if isNonTrack(track.Name()) {
			continue
		}
		if track.Type()&fs.ModeSymlink != 0 {
			found = append(found, BrokenFolder{s.relativePath(filepath.Join(s.root, "jobs", track.Name())), symlinkProblem})
			continue
		}
		if !track.IsDir() {
			continue
		}
		folders, err := os.ReadDir(filepath.Join(s.root, "jobs", track.Name()))
		if err != nil {
			return nil, err
		}
		for _, folder := range folders {
			if strings.HasPrefix(folder.Name(), ".") {
				continue
			}
			dir := filepath.Join(s.root, "jobs", track.Name(), folder.Name())
			if folder.Type()&fs.ModeSymlink != 0 {
				found = append(found, BrokenFolder{s.relativePath(dir), symlinkProblem})
				continue
			}
			if !folder.IsDir() {
				continue
			}
			name := s.relativePath(dir)
			a, err := s.ScanFolder(dir) // nil when the folder holds no meta.yml
			if err != nil {
				return nil, err
			}
			if a == nil {
				found = append(found, BrokenFolder{name, "no meta.yml, so it is not an Application"})
				continue
			}
			if a.Malformed != nil {
				reason := a.Malformed
				if parse, ok := errors.AsType[*ParseError](reason); ok {
					reason = parse.Reason // the folder is named already
				}
				if file, ok := errors.AsType[*fs.PathError](reason); ok {
					reason = file.Err // its path may name private files
				}
				found = append(found, BrokenFolder{name, "its record cannot be read: " + DisplayText(reason.Error())})
				continue
			}
			if a.Status == StatusDismissed {
				continue
			}
			if !a.JDHasText {
				problem := "jd.md is empty"
				if a.Fit != "" {
					problem = "jd.md is empty but fit is " + a.Fit + ": the verdict never saw the ad"
				}
				found = append(found, BrokenFolder{name, problem})
			}
			if IsSearchURL(a.URL) {
				found = append(found, BrokenFolder{name, "url is a page of search results, not the ad"})
			} else if key := URLKey(a.URL); key != "" {
				addresses[key] = append(addresses[key], name)
			}
		}
	}
	for _, names := range addresses {
		for _, name := range names[1:] {
			found = append(found, BrokenFolder{name, "same ad URL as " + names[0]})
		}
	}
	slices.SortStableFunc(found, func(a, b BrokenFolder) int {
		return cmp.Or(cmp.Compare(a.Folder, b.Folder), cmp.Compare(a.Problem, b.Problem))
	})
	return found, nil
}

// isNonTrack reports a folder directly under jobs/ that the folder check skips: the archive,
// the manual Sweep records, and dot-folders.
func isNonTrack(name string) bool {
	return strings.HasPrefix(name, ".") || slices.Contains(nonTrackJobsEntries, name)
}

// relativePath is a Workspace path as the folder check names it: slashed and relative to
// the root, falling back to the absolute path when it is not under the root. A Workspace
// opened by a relative path (--dir ./ws) may be asked about an absolute one, as a Build does.
func (s *Store) relativePath(path string) string {
	root := s.root
	if filepath.IsAbs(path) && !filepath.IsAbs(root) {
		if absolute, err := Absolute(root); err == nil {
			root = absolute
		}
	}
	rel, err := filepath.Rel(root, path)
	if err != nil {
		return filepath.ToSlash(path)
	}
	return filepath.ToSlash(rel)
}
