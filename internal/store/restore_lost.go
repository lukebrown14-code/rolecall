package store

import (
	"errors"
	"fmt"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// A backup copied to a disk that takes two names differing only in letter case for one has
// lost a file before Rolecall sees it. Restore says which, and why.

// backupNamesFile lists the files a Save backup saved, so that a lost one can be named. The
// seal does not cover it, and nothing is restored from it.
const backupNamesFile = "rolecall-backup-names.txt"

// writeBackupNames saves backupNamesFile in the backup at stage.
func writeBackupNames(stage string) error {
	files, err := workspaceFiles(stage, "", sealedNames...)
	if err != nil {
		return err
	}
	var names []string
	for rel := range files {
		if !strings.HasSuffix(rel, string(filepath.Separator)) {
			names = append(names, filepath.ToSlash(rel))
		}
	}
	slices.Sort(names)
	var list strings.Builder
	for _, name := range names {
		list.WriteString(strconv.Quote(name) + "\n")
	}
	return writeNew(filepath.Join(stage, backupNamesFile), []byte(list.String()))
}

// lostByCase says that name is missing because of other.
func lostByCase(name, other string) string {
	return fmt.Sprintf("%s is missing: it differs from %s only in letter case, and the backup was likely copied to a disk "+
		"that keeps one of two such files. Rename one of them in the Workspace and save a new backup, or restore from "+
		"the folder the backup was first saved in", DisplayText(name), DisplayText(other))
}

// whatWasLost adds to err the first file the backup at source was saved with and lacks now.
func whatWasLost(source string, err error) error {
	const likely = "%w. A copy to a Windows or Mac disk keeps only one of two names that differ only in letter case"
	list, readErr := readRegular(filepath.Join(source, backupNamesFile))
	if readErr != nil {
		return fmt.Errorf(likely, err)
	}
	there, readErr := workspaceFiles(verbatim(source), "", sealedNames...)
	if readErr != nil {
		return errors.Join(err, readErr)
	}
	held := map[string]string{} // by the spelling in capitals
	exact := map[string]bool{}
	for rel := range there {
		name := writtenName(slashName(rel))
		exact[name], exact[slashName(rel)] = true, true
		held[strings.ToUpper(name)] = name
	}
	for line := range strings.Lines(string(list)) {
		name, unquoteErr := strconv.Unquote(strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r"))
		if unquoteErr != nil || !localName(name) || exact[name] {
			continue
		}
		if other, ok := held[strings.ToUpper(name)]; ok {
			return fmt.Errorf("%w. %s", err, lostByCase(name, other))
		}
		// A file in a folder that was merged with one of another case is still there.
		if _, statErr := os.Lstat(storedPath(source, name)); errors.Is(statErr, os.ErrNotExist) {
			return fmt.Errorf("%w. %s is missing from it", err, DisplayText(path.Clean(name)))
		}
	}
	return fmt.Errorf(likely, err)
}
