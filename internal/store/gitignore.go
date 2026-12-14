package store

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// gitignoreFile is the Workspace's own .gitignore.
const gitignoreFile = ".gitignore"

// ignoredLines are what the Workspace's git repository leaves out: the lock is an empty
// file that exists only for flock, and .previous/ holds one kept copy of text a write
// replaced (SCHEMA.md). Neither is source, and the copies can hold an old Profile.
var ignoredLines = []string{lockFile, previousDir + "/"}

// ignoreSpellings is every line of a .gitignore that already ignores one of ignoredLines,
// whatever it is written as. The lock sits in the Workspace's top folder only; .previous/
// sits beside each file it keeps a copy of, so it has to match at any depth.
var ignoreSpellings = map[string][]string{
	lockFile:          {lockFile, "/" + lockFile, "**/" + lockFile},
	previousDir + "/": {previousDir, previousDir + "/", "**/" + previousDir, "**/" + previousDir + "/"},
}

// newGitignore is the .gitignore `rolecall init` writes.
func newGitignore() string {
	return "# Rolecall: the Workspace lock and the copies of replaced text are not source.\n" +
		strings.Join(ignoredLines, "\n") + "\n"
}

// IgnoreLockAndKept makes the Workspace's .gitignore ignore the lock file and .previous/,
// for a Workspace made before `rolecall init` wrote them, and returns the lines it added.
// It only appends: what the Owner wrote stays as it is, and a line they wrote in another
// spelling counts. A .gitignore that is a link is refused (ErrLinked).
func (s *Store) IgnoreLockAndKept() ([]string, error) {
	return writing(s, func(s *Store) ([]string, error) {
		path := filepath.Join(s.root, gitignoreFile)
		if err := s.unlinked(path); err != nil {
			return nil, err
		}
		existing, err := os.ReadFile(path)
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return nil, err
		}
		have := map[string]bool{}
		for line := range strings.SplitSeq(string(existing), "\n") {
			have[strings.TrimSpace(line)] = true
		}
		var added []string
		for _, line := range ignoredLines {
			if !anyOf(have, ignoreSpellings[line]) {
				added = append(added, line)
			}
		}
		if len(added) == 0 {
			return nil, nil
		}
		text := string(existing)
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		text += strings.Join(added, "\n") + "\n"
		return added, s.writePreservingMode(path, []byte(text), privateFileMode)
	})
}

func anyOf(have map[string]bool, spellings []string) bool {
	for _, s := range spellings {
		if have[s] {
			return true
		}
	}
	return false
}
