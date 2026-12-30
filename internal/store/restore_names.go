package store

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"
)

// A backup saved on Linux may hold names that Windows cannot: they are restored under a safe
// name, which the restore reports.

// windowsOS is runtime.GOOS on Windows.
const windowsOS = "windows"

// windowsNames makes a restore keep to what Windows can hold. A test sets it.
var windowsNames = runtime.GOOS == windowsOS

// Renamed is a file or folder that was restored under another name, both with slashes.
type Renamed struct {
	Path, As string
}

// reservedChars are the printable characters no Windows name has.
const reservedChars = `<>:"|?*\`

// privateUse is where WSL moves a character that Windows does not allow in a name, when it
// writes on a Windows disk: ':' becomes U+F03A.
const privateUse = 0xf000

func reservedChar(r rune) bool { return r < ' ' || strings.ContainsRune(reservedChars, r) }

// deviceKept reports a name Windows keeps for a device, with or without an extension.
func deviceKept(part string) bool {
	first, _, _ := strings.Cut(part, ".")
	first = strings.TrimRight(first, " ")
	return deviceName.MatchString(part) || strings.EqualFold(first, "CONIN$") || strings.EqualFold(first, "CONOUT$")
}

// windowsHolds reports a name that Windows keeps as it is.
func windowsHolds(part string) bool {
	return utf8.ValidString(part) && !strings.ContainsFunc(part, reservedChar) &&
		!strings.HasSuffix(part, ".") && !strings.HasSuffix(part, " ") && !deviceKept(part)
}

// safeName is part as Windows can hold it.
func safeName(part string) string {
	part = strings.Map(func(r rune) rune {
		if reservedChar(r) {
			return '_'
		}
		return r
	}, strings.ToValidUTF8(part, "_"))
	kept := strings.TrimRight(part, ". ")
	part = kept + strings.Repeat("_", len(part)-len(kept))
	if deviceKept(part) {
		base, ext, dot := strings.Cut(part, ".")
		if part = base + "_"; dot {
			part += "." + ext
		}
	}
	return part
}

// TrackFolder is the folder under jobs/ that holds a Track's Applications: its name, unless
// Windows cannot keep it. Then it is a safe name, which no other Track's name leads to, and
// the Track keeps its own. A restore and a new Application both use it.
func TrackFolder(track string) string {
	if !windowsNames || windowsHolds(track) {
		return track
	}
	sum := sha256.Sum256([]byte(track))
	return safeName(track) + "-" + hex.EncodeToString(sum[:trackSumLen])
}

const trackSumLen = 3

// restoreNames is where each of names, with slashes, is restored. used are the names that
// Rolecall or its records refer to, with their folders. They are given out first, and no
// other name takes one of them, in whatever letter case. Then names that Windows holds keep
// theirs, so a renamed one never takes the place of another. folds is whether the disk that
// is restored to takes names that differ only in letter case for one.
func restoreNames(names []string, used map[string]bool, folds bool) map[string]string {
	to := make(map[string]string, len(names))
	holds := func(part string) bool { return !windowsNames || windowsHolds(part) }
	if !windowsNames && !folds {
		for _, name := range names {
			to[name] = name
		}
		return to
	}
	// The names each folder keeps for what Rolecall reads, by their spelling in capitals.
	kept := map[string]map[string]string{}
	keep := func(name string) {
		dir := path.Dir(name)
		if kept[dir] == nil {
			kept[dir] = map[string]string{}
		}
		kept[dir][strings.ToUpper(path.Base(name))] = path.Base(name)
	}
	folders := map[string]bool{".": true}
	for _, name := range names {
		for dir := path.Dir(name); !folders[dir]; dir = path.Dir(dir) {
			folders[dir] = true
		}
	}
	for dir := range folders {
		for _, name := range managedNames(dir) {
			keep(path.Join(dir, name))
		}
	}
	for name := range used {
		keep(name)
	}
	rank := func(name string) int {
		switch {
		case !holds(path.Base(name)):
			return rankUnheld
		case used[name] || kept[path.Dir(name)][strings.ToUpper(path.Base(name))] == path.Base(name):
			return rankUsed
		}
		return rankHeld
	}
	sorted := slices.Clone(names)
	depth := func(name string) int { return strings.Count(name, "/") }
	slices.SortFunc(sorted, func(a, b string) int {
		return cmp.Or(cmp.Compare(depth(a), depth(b)), cmp.Compare(rank(a), rank(b)), strings.Compare(a, b))
	})
	taken := map[string]bool{}
	claim := func(name, part string) bool {
		parent := path.Dir(name)
		if moved, ok := to[parent]; ok {
			parent = moved
		}
		at := path.Join(parent, part)
		if taken[strings.ToUpper(at)] {
			return false
		}
		if other, ok := kept[path.Dir(name)][strings.ToUpper(part)]; ok && rank(name) != rankUsed && other != path.Base(name) {
			return false
		}
		taken[strings.ToUpper(at)], to[name] = true, at
		return true
	}
	substitute := func(name string) {
		part := path.Base(name)
		switch {
		case !windowsNames:
		case path.Dir(name) == jobsSegment:
			part = TrackFolder(part)
		default:
			part = safeName(part)
		}
		ext := path.Ext(part)
		stem := strings.TrimSuffix(part, ext)
		if stem == "" {
			stem, ext = part, ""
		}
		for n := 2; !claim(name, part); n++ {
			part = stem + "-" + strconv.Itoa(n) + ext
		}
	}
	// A folder's names are settled before what is in it.
	for start, end := 0, 0; start < len(sorted); start = end {
		for end = start; end < len(sorted) && depth(sorted[end]) == depth(sorted[start]); end++ {
		}
		var others []string
		for _, name := range sorted[start:end] {
			if part := path.Base(name); !holds(part) || !claim(name, part) {
				others = append(others, name)
			}
		}
		for _, name := range others {
			substitute(name)
		}
	}
	return to
}

// The order in which names are given out.
const (
	rankUsed = iota
	rankHeld
	rankUnheld
)

// renamed lists what to restores under a name of its own. What is in a renamed folder, and
// keeps its name there, is left out.
func renamed(to map[string]string) []Renamed {
	var found []Renamed
	for name, as := range to {
		if path.Base(name) != path.Base(as) {
			found = append(found, Renamed{name, as})
		}
	}
	slices.SortFunc(found, func(a, b Renamed) int { return strings.Compare(a.Path, b.Path) })
	return found
}

// storedPath is where the backup keeps the entry stored as name, with slashes.
func storedPath(backup, name string) string {
	parts := strings.Split(name, "/")
	if windowsNames {
		literal := false
		for i, part := range parts {
			if windowsHolds(part) {
				continue
			}
			literal = true
			parts[i] = strings.Map(func(r rune) rune {
				if reservedChar(r) {
					return privateUse + r
				}
				return r
			}, part)
		}
		if literal {
			backup = verbatim(backup)
		}
	}
	return backup + string(filepath.Separator) + strings.Join(parts, string(filepath.Separator))
}

// verbatim is the form of a full path that Windows reads as it is written, so that a name
// ending in a dot, or a device's, means the file of that name. Elsewhere it is path.
func verbatim(at string) string {
	if runtime.GOOS != windowsOS || strings.HasPrefix(at, `\\?\`) {
		return at
	}
	at = filepath.Clean(at)
	if share, ok := strings.CutPrefix(at, `\\`); ok {
		return `\\?\UNC\` + share
	}
	return `\\?\` + at
}

// diskFoldsCase asks the disk that dir is on whether it takes names that differ only in
// letter case for one, as a Mac's and a Windows disk usually do. A test sets it.
var diskFoldsCase = func(dir string) (folds bool, err error) {
	probe, err := os.CreateTemp(dir, ".rolecall-case-")
	if err != nil {
		return false, err
	}
	defer func() { err = errors.Join(err, os.Remove(probe.Name())) }()
	if err = probe.Close(); err != nil {
		return false, err
	}
	_, err = os.Lstat(filepath.Join(dir, strings.ToUpper(filepath.Base(probe.Name()))))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	return err == nil, err
}

// writtenName is name, as it is on a Windows disk, with what WSL moved put back.
func writtenName(name string) string {
	if !windowsNames {
		return name
	}
	return strings.Map(func(r rune) rune {
		if r > privateUse && r < privateUse+0x80 && reservedChar(r-privateUse) {
			return r - privateUse
		}
		return r
	}, name)
}

// localName reports a name with slashes that stays inside the folder it is joined to. What
// Windows would read otherwise in it is never used as it is there.
func localName(name string) bool {
	for _, part := range strings.Split(name, "/") {
		if part == "" || part == "." || part == ".." {
			return false
		}
	}
	return true
}

// SimulateWindowsNames is for tests of what the Owner is told: until undo is called, a
// restore keeps to the names Windows can hold.
func SimulateWindowsNames() (undo func()) {
	was := windowsNames
	windowsNames = true
	return func() { windowsNames = was }
}
