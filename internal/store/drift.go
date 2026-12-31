package store

// Which unsent Documents no longer match the Profile: a port of the Plugin's drift check,
// without its URL check.

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// FactCheck is every reason a Document's text breaks the fact rules, given the text of
// profile/master-profile.md and profile/projects.md; letter marks a Cover letter and
// company is its employer, whose name's own digits are not claims. The store takes it
// from its caller, as the fact rules are the Build gates' (internal/documents), which
// imports the store.
type FactCheck func(master, projects, text string, letter bool, company string) []string

// Drifted is one Document that breaks the fact rules against the Profile as it is now.
type Drifted struct {
	Folder, Document string
	Reasons          []string
}

// Drift runs check on the resume.md and cover-letter.md of every Lead and Draft, or only
// of the one in folder when it is not "". A missing or empty Document is not checked, nor
// is a symlink, which is not the Harness's file. It writes nothing.
func (s *Store) Drift(folder string, check FactCheck) ([]Drifted, error) {
	var apps []Application
	if folder == "" {
		all, err := s.Scan()
		if err != nil {
			return nil, err
		}
		apps = all
	} else if a, err := s.ScanFolder(folder); err != nil {
		return nil, err
	} else if a != nil {
		apps = []Application{*a}
	}
	master, err := s.profileText(masterProfileName)
	if err != nil {
		return nil, err
	}
	projects, err := s.profileText("projects.md")
	if err != nil {
		return nil, err
	}
	facts, err := s.DocumentEvidence()
	if err != nil {
		return nil, err
	}
	if facts != "" {
		projects += "\n" + facts
	}
	var out []Drifted
	for _, a := range apps {
		if a.Malformed != nil || !a.Unsent() {
			continue
		}
		for _, document := range []string{resumeFile, coverLetterFile} {
			b, err := readRegular(filepath.Join(a.Folder, document))
			if err != nil {
				if info, lerr := os.Lstat(filepath.Join(a.Folder, document)); errors.Is(lerr, os.ErrNotExist) ||
					lerr == nil && !info.Mode().IsRegular() {
					continue
				}
				return nil, err
			}
			if strings.TrimSpace(string(b)) == "" {
				continue
			}
			if reasons := check(master, projects, string(b), document == coverLetterFile, companyFor(document, a)); len(reasons) > 0 {
				out = append(out, Drifted{Folder: a.Folder, Document: document, Reasons: reasons})
			}
		}
	}
	return out, nil
}

// companyFor is the employer a cover letter is to, whose name's digits are not claims;
// a resume has none.
func companyFor(document string, a Application) string {
	if document == coverLetterFile {
		return a.Company
	}
	return ""
}

// profileText is one Profile file as written, "" when the Owner has none.
func (s *Store) profileText(name string) (string, error) {
	b, err := s.profileBytes(name)
	if errors.Is(err, os.ErrNotExist) {
		return "", nil
	}
	return string(b), err
}
