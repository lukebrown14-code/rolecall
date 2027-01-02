//go:build linux

// What stops every deletion, whoever asks for it.

package oldinstall

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/sys/unix"
)

// forbidden says why nothing of an older Rolecall beside a system package may be deleted, or "".
func (r *runner) forbidden(p places) string {
	if r.env.UID == 0 {
		return "an older Rolecall in a home folder is never removed as root. Run this again as yourself, without sudo."
	}
	if link := r.linked(p); link != "" {
		return linkReason(link)
	}
	return r.unfit(p, p.share, p.bin, p.apps, p.icons)
}

// forbiddenUpdate says why an update without a window may not go on at p, or "". Its share and bin
// folders are real ones, so only a link at a program folder leaves open what would be deleted.
func (r *runner) forbiddenUpdate(p places) string {
	for _, folder := range p.folders() {
		if link := r.firstLink(folder); link != "" {
			return linkReason(link)
		}
	}
	// Root updates its own install, as on a server, but not one in somebody else's folders.
	if r.env.UID == 0 {
		for _, folder := range []string{p.share, p.bin} {
			var at unix.Stat_t
			if err := unix.Lstat(folder, &at); err != nil {
				return unreadable(folder)
			}
			if reason := r.anothers(folder, at); reason != "" {
				return reason
			}
		}
	}
	return r.unfit(p, p.share, p.bin)
}

func linkReason(link string) string {
	return show(link) + " is a link, so it may lead to shared files."
}

func unreadable(path string) string { return show(path) + " cannot be read or changed." }

// owner is who path belongs to.
func (r *runner) owner(path string, at unix.Stat_t) int {
	if r.env.Owner != nil {
		return r.env.Owner(path, int(at.Uid))
	}
	return int(at.Uid)
}

// anothers says that path belongs to somebody other than the person running this, or "".
func (r *runner) anothers(path string, at unix.Stat_t) string {
	if r.owner(path, at) == r.env.UID {
		return ""
	}
	return show(path) + " belongs to another user. Only its owner can remove an older Rolecall. Run this again as yourself, without sudo."
}

// builder is who else the files in a program folder may belong to, besides the person running
// this. An archive that root unpacks keeps, on every file, the number of the account that built
// the release, and the scripts up to 0.12 unpacked it so. The program says which number that is.
func (r *runner) builder(folder string) int {
	var at unix.Stat_t
	program := filepath.Join(folder, program)
	if r.env.UID != 0 || unix.Lstat(program, &at) != nil {
		return r.env.UID
	}
	return r.owner(program, at)
}

// unfit is what stops any deletion at p: a mount, a folder that cannot be changed, or a thing that
// is not this user's.
func (r *runner) unfit(p places, folders ...string) string {
	switch at, err := r.mounted(p); {
	case err != nil:
		return "it could not be checked what is mounted in the older Rolecall."
	case at != "":
		return "something is mounted at " + show(at) + "."
	}
	for _, path := range folders {
		if info, err := os.Stat(path); err == nil && info.IsDir() && unix.Access(path, unix.R_OK|unix.W_OK|unix.X_OK) != nil {
			return show(path) + " cannot be changed."
		}
	}
	for _, path := range p.everything() {
		inside := r.env.UID
		if slices.Contains(p.folders(), path) {
			inside = r.builder(path)
		}
		if reason := r.notMine(path, r.env.UID, inside); reason != "" {
			return reason
		}
	}
	return ""
}

// linked is the first link on the way to where the old install is, or "".
func (r *runner) linked(p places) string {
	for _, path := range []string{p.old, p.bin, p.apps, p.icons} {
		if link := r.firstLink(path); link != "" {
			return link
		}
	}
	return ""
}

// everything is each thing of the old install that can be deleted, the folders first.
func (p places) everything() []string {
	return append(append(p.folders(), p.command, p.entry, p.icon), stagedCommands(p.command)...)
}

// mounted is the first place at or in the old install where something is mounted, or "". A mount
// of the same disk counts too: it shows files that are somewhere else.
func (r *runner) mounted(p places) (string, error) {
	table, err := readPlain(r.env.MountInfo)
	if err != nil {
		return "", err
	}
	var paths []string
	for _, path := range p.everything() {
		paths = append(paths, filepath.Join(resolve(filepath.Dir(path)), filepath.Base(path)))
	}
	// The table writes a space, tab, line break or backslash in a path as a number.
	plain := strings.NewReplacer(`\040`, " ", `\011`, "\t", `\012`, "\n", `\134`, `\`)
	for _, line := range strings.Split(strings.TrimSpace(string(table)), "\n") {
		fields := strings.Fields(line)
		const point = 4
		if len(fields) <= point {
			return "", errors.New("the mount table is not as expected")
		}
		at := plain.Replace(fields[point])
		if slices.ContainsFunc(paths, func(path string) bool { return within(at, path) }) {
			return at, nil
		}
	}
	return "", nil
}

// notMine says why path, or something in it, is not for this user to remove: it is another
// user's, or nobody can tell what is behind it. Links are not followed. also is who else path may
// belong to, and inside who else what is in it may belong to.
func (r *runner) notMine(path string, also, inside int) string {
	var at unix.Stat_t
	if err := unix.Lstat(path, &at); errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ENOTDIR) {
		return ""
	} else if err != nil {
		return unreadable(path)
	}
	if reason := r.anothers(path, at); reason != "" && r.owner(path, at) != also {
		return reason
	}
	switch at.Mode & unix.S_IFMT {
	case unix.S_IFREG:
		if unix.Access(path, unix.R_OK) != nil {
			return unreadable(path)
		}
	case unix.S_IFDIR:
		entries, err := os.ReadDir(path)
		if err != nil || unix.Access(path, unix.R_OK|unix.W_OK|unix.X_OK) != nil {
			return unreadable(path)
		}
		for _, entry := range entries {
			if reason := r.notMine(filepath.Join(path, entry.Name()), inside, inside); reason != "" {
				return reason
			}
		}
	}
	return ""
}
