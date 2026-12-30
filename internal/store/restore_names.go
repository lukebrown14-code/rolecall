package store

import (
	"cmp"
	"errors"
	"fmt"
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

// restoreNames is where each of names, with slashes, is restored. Names that Windows holds
// keep theirs, so a renamed one never takes the place of another. Of two that differ only in
// letter case, the first in order keeps its name.
func restoreNames(names []string) map[string]string {
	sorted := slices.Clone(names)
	depth := func(name string) int { return strings.Count(name, "/") }
	slices.SortFunc(sorted, func(a, b string) int {
		return cmp.Or(cmp.Compare(depth(a), depth(b)), strings.Compare(a, b))
	})
	to := make(map[string]string, len(sorted))
	if !windowsNames {
		for _, name := range sorted {
			to[name] = name
		}
		return to
	}
	taken := map[string]bool{}
	for start, end := 0, 0; start < len(sorted); start = end {
		for end = start; end < len(sorted) && depth(sorted[end]) == depth(sorted[start]); end++ {
		}
		claim := func(name, part string) bool {
			parent := path.Dir(name)
			if moved, ok := to[parent]; ok {
				parent = moved
			}
			at := path.Join(parent, part)
			if taken[strings.ToUpper(at)] {
				return false
			}
			taken[strings.ToUpper(at)], to[name] = true, at
			return true
		}
		var others []string
		for _, name := range sorted[start:end] {
			if part := path.Base(name); !windowsHolds(part) || !claim(name, part) {
				others = append(others, name)
			}
		}
		for _, name := range others {
			part := safeName(path.Base(name))
			ext := path.Ext(part)
			stem := strings.TrimSuffix(part, ext)
			if stem == "" {
				stem, ext = part, ""
			}
			for n := 2; !claim(name, part); n++ {
				part = stem + "-" + strconv.Itoa(n) + ext
			}
		}
	}
	return to
}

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

// writtenName is name, as it is on a Windows disk, with what WSL moved put back.
func writtenName(name string) string {
	if !windowsNames {
		return name
	}
	return strings.Map(func(r rune) rune {
		if r >= privateUse && r < privateUse+0x80 && r != privateUse+'\\' && r != privateUse && reservedChar(r-privateUse) {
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

// ErrRecordedName reports a backup whose records point at a name that Windows cannot keep.
var ErrRecordedName = errors.New("restoring it under another name would leave Rolecall's records pointing at nothing")

// recordedNames is an error when the database copied to stage points at something that was
// renamed: an Application is found by the path it records, which has its Track's name in it.
func recordedNames(stage string, renamed []Renamed) (err error) {
	db, err := workspaceDB(stage)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, db.Close()) }()
	rows, err := db.Query("SELECT folder FROM applications UNION SELECT path FROM application_sent_files")
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, rows.Close()) }()
	for rows.Next() {
		var at string
		if err := rows.Scan(&at); err != nil {
			return err
		}
		for _, r := range renamed {
			if at == r.Path || strings.HasPrefix(at, r.Path+"/") {
				return fmt.Errorf("this backup holds %s, which Windows cannot keep, and %w. Nothing was restored. "+
					"Open Rolecall in WSL and, if it is a Track's name, go to More › Settings › Tracks and use Rename. "+
					`A name must have none of < > : " | ? * \, not end in a dot or a space, not be a Windows device name such as CON, `+
					"and differ from the others by more than letter case. Then save a new backup and restore that one",
					DisplayText(r.Path), ErrRecordedName)
			}
		}
	}
	return rows.Err()
}
