package store

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"time"
)

// Without a swap, a replacement is two renames, and between them the name has no file. A writer has the
// Workspace lock, so no other writer sees that. A reader takes no lock. So before it says that a file is
// missing, it looks for a hold with a file in incoming/ and waits until that is gone.

const (
	// longestTrade is how long a reader waits. A trade takes about a millisecond, or as long as Windows
	// needs to let go of an open file. One that stopped stays longer, and the file then is missing.
	longestTrade = 3 * time.Second
	tradePause   = 2 * time.Millisecond
)

// trading reports whether one of names, which are in folder, is a hold in which a new file waits for its
// name. One that has waited too long is what a stopped program left.
func trading(folder string, names []string) bool {
	return slices.ContainsFunc(names, func(name string) bool {
		if !isHold(name) {
			return false
		}
		incoming := filepath.Join(folder, name, incomingDir)
		info, err := os.Lstat(incoming)
		return err == nil && info.IsDir() && time.Since(info.ModTime()).Abs() < longestTrade
	})
}

// listBetweenTrades is what list says is in folder, at a moment when no trade is under way there. names
// are the names in a listing.
func listBetweenTrades[T any](folder string, list func(string) (T, error), names func(T) []string) (T, error) {
	var last []string
	for end := time.Now().Add(longestTrade); ; time.Sleep(tradePause) {
		listed, err := list(folder)
		if err != nil {
			return listed, err
		}
		now := names(listed)
		if !slices.ContainsFunc(now, isHold) {
			return listed, nil
		}
		// A trade can end between the listing and this look, so two listings have to agree.
		busy := trading(folder, now)
		now = slices.DeleteFunc(now, isHold)
		if !busy && last != nil && slices.Equal(now, last) || time.Now().After(end) {
			return listed, nil
		}
		last = append([]string{}, now...)
	}
}

// readDir is os.ReadDir for a folder with files of the Owner's.
func readDir(folder string) ([]os.DirEntry, error) {
	return listBetweenTrades(folder, os.ReadDir, func(entries []os.DirEntry) []string {
		names := make([]string, len(entries))
		for i, entry := range entries {
			names[i] = entry.Name()
		}
		return names
	})
}

// orAfterTrade is what read gives of the file at path. One that is missing is looked for again once no
// trade is under way in its folder.
func orAfterTrade[T any](path string, read func(string) (T, error)) (T, error) {
	found, err := read(path)
	if !errors.Is(err, fs.ErrNotExist) {
		return found, err
	}
	folder := filepath.Dir(path)
	for end := time.Now().Add(longestTrade); time.Now().Before(end); time.Sleep(tradePause) {
		names, listErr := fileNames(folder)
		if listErr != nil {
			return found, err
		}
		if !trading(folder, names) {
			break
		}
	}
	return read(path)
}

// entryInfo is the entry's os.Lstat, which the listing of folder may be too old for.
func entryInfo(folder string, entry os.DirEntry) (os.FileInfo, error) {
	info, err := entry.Info()
	if errors.Is(err, fs.ErrNotExist) {
		return orAfterTrade(filepath.Join(folder, entry.Name()), os.Lstat)
	}
	return info, err
}
