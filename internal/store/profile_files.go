package store

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// ProfileFileText reads one file of the Owner's profile/ for a reader: its text passes
// through DocumentText, so no control or escape sequence reaches the reader. name must be
// a plain file name; a missing file returns an error satisfying os.ErrNotExist, and a link
// that leads outside the Workspace is ErrOutsideWorkspace. Read-only.
func (s *Store) ProfileFileText(name string) (string, error) {
	if name == "" || name != filepath.Base(name) || name == "." || name == ".." {
		return "", fmt.Errorf("invalid Profile file name %q", name)
	}
	b, err := s.ReadBuildFile(filepath.Join(s.root, "profile", name))
	if err != nil {
		return "", err
	}
	return DocumentText(string(b)), nil
}

// ProfileFiles reads every Profile file that exists: master-profile.md first, then the
// other Profile files in profileFileNames order. Read-only.
func (s *Store) ProfileFiles() ([]ProfileFile, error) {
	return s.profileFiles(append([]string{masterProfileName}, profileFileNames...))
}

func (s *Store) profileFiles(names []string) ([]ProfileFile, error) {
	var files []ProfileFile
	for _, name := range names {
		text, err := s.ProfileFileText(name)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		files = append(files, ProfileFile{Name: name, Path: filepath.Join("profile", name), Body: text})
	}
	return files, nil
}
