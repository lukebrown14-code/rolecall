//go:build linux

// What stops every deletion, whoever asks for it.

package oldinstall

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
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
	for _, folder := range p.replaced() {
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
// is not this user's. It puts p in reach.
func (r *runner) unfit(p places, folders ...string) string {
	r.reach, r.realReach = p.everything(), nil
	for _, path := range r.reach {
		r.realReach = append(r.realReach, filepath.Join(resolve(filepath.Dir(path)), filepath.Base(path)))
	}
	switch at, err := r.mounted(); {
	case err != nil:
		return fmt.Sprintf("it could not be checked what is mounted in the older Rolecall (%s).", show(err.Error()))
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

// mounted is the first place in reach where something is mounted, or "". A mount of the same disk
// counts too: it shows files that are somewhere else.
func (r *runner) mounted() (string, error) {
	table, err := readPlain(r.env.MountInfo)
	if err != nil {
		return "", err
	}
	points, err := mountPoints(string(table))
	if err != nil {
		return "", err
	}
	for _, at := range points {
		if slices.ContainsFunc(r.realReach, func(path string) bool { return within(at, path) }) {
			return at, nil
		}
	}
	return "", nil
}

// mountLine is one line of /proc/PID/mountinfo, as proc_pid_mountinfo(5) gives it: numbers of the
// mount, its parent and its device, the root in that file system, the place where it is mounted,
// options, any number of tags, a "-", the type, the source, which can be empty, and more options.
// One space parts them. Nothing else does, such as a no-break space, which a path can hold.
var mountLine = regexp.MustCompile(`^[0-9]+ [0-9]+ [0-9]+:[0-9]+ [^ ]+ (/[^ ]*) [^ ]+ (?:[^ ]+ )*?- [^ ]+ [^ ]* [^ ]+$`)

// numbered is a byte that the table writes as three octal digits, or a backslash that is not.
var numbered = regexp.MustCompile(`\\(?:[0-3][0-7][0-7])?`)

// mountPoints are the places in a mount table where something is mounted. If any line is not as
// the kernel writes it, none of it is trusted.
func mountPoints(table string) ([]string, error) {
	var points []string
	for _, line := range strings.Split(strings.TrimSuffix(table, "\n"), "\n") {
		part := mountLine.FindStringSubmatch(line)
		if part == nil {
			return nil, errors.New("the mount table is not as expected")
		}
		odd := false
		points = append(points, numbered.ReplaceAllStringFunc(part[1], func(found string) string {
			const octal, bits = 8, 8
			code, err := strconv.ParseUint(found[1:], octal, bits)
			odd = odd || err != nil
			return string([]byte{byte(code)})
		}))
		if odd {
			return nil, errors.New("the mount table has a path that cannot be read")
		}
	}
	return points, nil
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
