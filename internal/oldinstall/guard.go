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

// forbidden says why nothing of the install at p may be deleted, or "".
func (r *runner) forbidden(p places) string {
	if r.env.UID == 0 {
		return "an older Rolecall in a home folder is never removed as root. Run this again as yourself, without sudo."
	}
	if link := r.linked(p); link != "" {
		return show(link) + " is a link, so it may lead to shared files."
	}
	switch at, err := r.mounted(p); {
	case err != nil:
		return "it could not be checked what is mounted in the older Rolecall."
	case at != "":
		return "something is mounted at " + show(at) + "."
	}
	for _, path := range []string{p.share, p.bin, p.apps, p.icons} {
		if info, err := os.Stat(path); err == nil && info.IsDir() && unix.Access(path, unix.R_OK|unix.W_OK|unix.X_OK) != nil {
			return show(path) + " cannot be changed."
		}
	}
	for _, path := range p.everything() {
		if reason := r.notMine(path); reason != "" {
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
// user's, or nobody can tell what is behind it. Links are not followed.
func (r *runner) notMine(path string) string {
	unreadable := show(path) + " cannot be read or changed."
	var at unix.Stat_t
	if err := unix.Lstat(path, &at); errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ENOTDIR) {
		return ""
	} else if err != nil {
		return unreadable
	}
	if int(at.Uid) != r.env.UID {
		return show(path) + " belongs to another user. Only its owner can remove an older Rolecall. Run this again as yourself, without sudo."
	}
	switch at.Mode & unix.S_IFMT {
	case unix.S_IFREG:
		if unix.Access(path, unix.R_OK) != nil {
			return unreadable
		}
	case unix.S_IFDIR:
		entries, err := os.ReadDir(path)
		if err != nil || unix.Access(path, unix.R_OK|unix.W_OK|unix.X_OK) != nil {
			return unreadable
		}
		for _, entry := range entries {
			if reason := r.notMine(filepath.Join(path, entry.Name())); reason != "" {
				return reason
			}
		}
	}
	return ""
}
