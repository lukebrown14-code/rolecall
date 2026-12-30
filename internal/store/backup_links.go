package store

import (
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"
)

// A link among Rolecall's files stands for what it leads to, which may be the Owner's own file.
// The backup must hold that as well, and it counts as changed when that changes.

// mostLinks is how many links one path may go through before it counts as going round.
const mostLinks = 255

// reach is where links lead, by the names in a list.
type reach struct {
	// passed are the names on the way: folders, and links themselves.
	passed map[string]bool
	// ends are what the links lead to, with everything in it, whether it is there or not.
	ends map[string]bool
	// out is true when a link leads out of the folder, or round and round.
	out bool
}

func (r *reach) has(name string) bool {
	if r.passed[name] || r.ends["."] {
		return true
	}
	for ; name != "."; name = path.Dir(name) {
		if r.ends[name] {
			return true
		}
	}
	return false
}

// folder reports whether anything reached is in the entry top of the folder's root.
func (r *reach) folder(top string) bool {
	if r.ends["."] {
		return true
	}
	for _, names := range []map[string]bool{r.passed, r.ends} {
		for name := range names {
			if first, _, _ := strings.Cut(name, "/"); first == top {
				return true
			}
		}
	}
	return false
}

// managedReach is where every managed link in the list leads.
func (l backupList) managedReach() *reach {
	r := &reach{passed: map[string]bool{}, ends: map[string]bool{}}
	for name, e := range l.entries {
		if e.kind == heldLink && managed(name) {
			l.follow(name, r)
		}
	}
	return r
}

// follow adds where the link name leads, and where each link in there does. It returns the name
// it ends at.
func (l backupList) follow(name string, r *reach) string {
	at, rest := path.Dir(name), linkParts(l.entries[name].is)
	for links := 0; len(rest) > 0; {
		part := rest[0]
		rest = rest[1:]
		if part == ".." {
			if at == "." {
				r.out = true
				return ""
			}
			at = path.Dir(at)
			continue
		}
		at = l.spelled(path.Join(at, part))
		e := l.entries[at]
		if e.kind == heldLink {
			if links++; links > mostLinks || leadsAway(e.is) {
				r.out = true
				return ""
			}
			r.passed[at] = true
			at, rest = path.Dir(at), append(linkParts(e.is), rest...)
			continue
		}
		if e.kind != heldFolder {
			break // the end, or nothing further is there
		}
		r.passed[at] = true
	}
	if r.ends[at] {
		return at
	}
	r.ends[at] = true
	for other, e := range l.entries {
		if e.kind == heldLink && (at == "." || strings.HasPrefix(other, at+"/")) {
			if leadsAway(e.is) {
				r.out = true
				continue
			}
			l.follow(other, r)
		}
	}
	return at
}

func leadsAway(link string) bool {
	return filepath.IsAbs(link) || strings.HasPrefix(filepath.ToSlash(link), "/")
}

func linkParts(link string) []string {
	var parts []string
	for part := range strings.SplitSeq(filepath.ToSlash(link), "/") {
		if part != "" && part != "." {
			parts = append(parts, part)
		}
	}
	return parts
}

// spelled is name as the list has it, or in other case, as some disks find it too.
func (l backupList) spelled(name string) string {
	if _, ok := l.entries[name]; ok {
		return name
	}
	for other := range l.entries {
		if strings.EqualFold(other, name) {
			return other
		}
	}
	return name
}

// reaches reports whether the list holds in full what the managed link name leads to, now and
// through every link in there. One that leads nowhere has nothing to hold.
func (w *wholeCopy) reaches(list backupList, name string) bool {
	r := &reach{passed: map[string]bool{}, ends: map[string]bool{}}
	at := list.follow(name, r)
	if r.out {
		return false
	}
	for other, e := range list.entries {
		if e.why != "" && r.has(other) {
			return false
		}
	}
	// The disk has the last word on where a link leads.
	real, err := filepath.EvalSymlinks(filepath.Join(w.root, filepath.FromSlash(name)))
	if err != nil {
		return errors.Is(err, os.ErrNotExist)
	}
	rel, err := filepath.Rel(w.root, real)
	return err == nil && strings.EqualFold(filepath.ToSlash(rel), at)
}
