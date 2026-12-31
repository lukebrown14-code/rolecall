package store

import (
	"context"
	"path/filepath"
	"slices"
	"strings"
)

// gitignoreFile is the Workspace's own .gitignore.
const gitignoreFile = ".gitignore"

// ignoredLines are the Workspace locks, the update backup identity, and .previous/,
// which can hold earlier versions of private Workspace text (SCHEMA.md).
var ignoredLines = []string{lockFile, updateUseFile, updateWorkspaceID, previousDir + "/"}

// ignoreSpellings is every line of a .gitignore that already ignores one of ignoredLines,
// whatever it is written as. The lock sits in the Workspace's top folder only; .previous/
// sits beside each file it keeps a copy of, so it has to match at any depth.
var ignoreSpellings = map[string][]string{
	lockFile:          {lockFile, "/" + lockFile, "**/" + lockFile},
	updateUseFile:     {updateUseFile, "/" + updateUseFile, "**/" + updateUseFile},
	updateWorkspaceID: {updateWorkspaceID, "/" + updateWorkspaceID, "**/" + updateWorkspaceID},
	previousDir + "/": {previousDir, previousDir + "/", "**/" + previousDir, "**/" + previousDir + "/"},
}

// newGitignore is the .gitignore for a new Workspace.
func newGitignore() string {
	return "# Rolecall: keep private Workspace data out of Git.\n*\n" +
		strings.Join(ignoredLines, "\n") + "\n"
}

// IgnoreLockAndKept makes the Workspace's .gitignore ignore the lock file and .previous/,
// and returns the lines it added to an older Workspace.
// It only appends: what the Owner wrote stays as it is, and a line they wrote in another
// spelling counts. A .gitignore that is a link is refused (ErrLinked).
// doctor --fix runs it on a Workspace that is not imported yet, too.
func (s *Store) IgnoreLockAndKept() (added []string, err error) {
	err = s.holdingLock(context.Background(), func(s *Store) error {
		path := filepath.Join(s.root, gitignoreFile)
		if err := s.unlinked(path); err != nil {
			return err
		}
		old, err := readEarlier(path)
		if err != nil {
			return err
		}
		var existing []byte
		mode := privateFileMode
		if old != nil {
			existing, mode = old.data, old.mode
		}
		have := map[string]bool{}
		for line := range strings.SplitSeq(string(existing), "\n") {
			have[strings.TrimSpace(line)] = true
		}
		for _, line := range ignoredLines {
			if !slices.ContainsFunc(ignoreSpellings[line], func(spelling string) bool { return have[spelling] }) {
				added = append(added, line)
			}
		}
		if len(added) == 0 {
			return nil
		}
		text := string(existing)
		if text != "" && !strings.HasSuffix(text, "\n") {
			text += "\n"
		}
		text += strings.Join(added, "\n") + "\n"
		// The new file has every byte of the old one, so that needs no copy.
		return s.exchange(path, []byte(text), mode, old, "", nil)
	})
	return added, err
}
