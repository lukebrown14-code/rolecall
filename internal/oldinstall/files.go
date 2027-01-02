//go:build linux

package oldinstall

import (
	"cmp"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"golang.org/x/sys/unix"
)

// within reports whether path is folder or is in it. Both are clean full paths.
func within(path, folder string) bool {
	return path == folder || strings.HasPrefix(path, strings.TrimSuffix(folder, "/")+"/")
}

// maxLinks is how many links resolve follows before it gives up, as Linux does.
const maxLinks = 40

// resolve follows every link in the full path path, as far as it exists, and keeps the rest as
// written. A ".." goes up from where the links before it led, as the system reads it.
func resolve(path string) string {
	parts := strings.Split(path, "/")
	current, links := "/", 0
	for len(parts) != 0 {
		part := parts[0]
		parts = parts[1:]
		switch part {
		case "", ".":
			continue
		case "..":
			current = filepath.Dir(current)
			continue
		}
		next := filepath.Join(current, part)
		target, err := os.Readlink(next)
		if err != nil || links == maxLinks {
			current = next
			continue
		}
		links++
		if filepath.IsAbs(target) {
			current = "/"
		}
		parts = append(strings.Split(target, "/"), parts...)
	}
	return current
}

// linkError says that a folder on the way to a file is a link.
type linkError struct{ path string }

func (e *linkError) Error() string { return e.path + " is a link" }

// start splits a clean full path into the folder to start from and the names below it. The way
// to the home folder is the Owner's own, and is followed once; below it no link is.
func (r *runner) start(path string) (base, named string, below []string) {
	base, named = "/", "/"
	if r.home != "" && within(path, r.home) {
		base, named = r.realHome, r.home
	}
	rest := strings.Trim(strings.TrimPrefix(path, named), "/")
	if rest != "" {
		below = strings.Split(rest, "/")
	}
	return base, named, below
}

// openFolder opens the folder at path without following a link on the way, so that what is done
// in it cannot land anywhere else, whatever changes meanwhile.
func (r *runner) openFolder(path string) (int, error) {
	base, named, below := r.start(path)
	folder, err := unix.Open(base, unix.O_PATH|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	if err != nil {
		return -1, err
	}
	for _, name := range below {
		named = filepath.Join(named, name)
		next, err := unix.Openat(folder, name, unix.O_PATH|unix.O_NOFOLLOW|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
		if err != nil {
			var at unix.Stat_t
			if unix.Fstatat(folder, name, &at, unix.AT_SYMLINK_NOFOLLOW) == nil && at.Mode&unix.S_IFMT == unix.S_IFLNK {
				err = &linkError{named}
			}
			_ = unix.Close(folder)
			return -1, err
		}
		_ = unix.Close(folder)
		folder = next
	}
	return folder, nil
}

// firstLink is the first link on the way to path, path itself included, or "".
func (r *runner) firstLink(path string) string {
	_, named, below := r.start(path)
	for _, name := range below {
		named = filepath.Join(named, name)
		if info, err := os.Lstat(named); err == nil && info.Mode()&os.ModeSymlink != 0 {
			return named
		}
	}
	return ""
}

// same reports whether two looks at a name saw one file, unchanged.
func same(a, b unix.Stat_t) bool {
	return a.Dev == b.Dev && a.Ino == b.Ino && a.Size == b.Size && a.Mode == b.Mode && a.Mtim == b.Mtim && a.Ctim == b.Ctim
}

// readAt reads the plain file name in folder. It follows no link, waits on no pipe, and fails if
// the name stopped leading to what was read.
func readAt(folder int, name string, into io.Writer) (unix.Stat_t, error) {
	var before, after unix.Stat_t
	fd, err := unix.Openat(folder, name, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return before, err
	}
	file := os.NewFile(uintptr(fd), name)
	defer func() { _ = file.Close() }()
	if err := unix.Fstat(fd, &before); err != nil {
		return before, err
	}
	if before.Mode&unix.S_IFMT != unix.S_IFREG {
		return before, errors.New("not a plain file")
	}
	if _, err := io.Copy(into, file); err != nil {
		return before, err
	}
	if err := unix.Fstatat(folder, name, &after, unix.AT_SYMLINK_NOFOLLOW); err != nil {
		return before, err
	}
	if !same(before, after) {
		return before, errors.New("changed while it was read")
	}
	return before, nil
}

// hashAt is the SHA-256 of the plain file name in folder.
func hashAt(folder int, name string) (string, unix.Stat_t, error) {
	sum := sha256.New()
	at, err := readAt(folder, name, sum)
	return fmt.Sprintf("%x", sum.Sum(nil)), at, err
}

// hashFile is the SHA-256 of the plain file at path, with no link on the way.
func (r *runner) hashFile(path string) (string, unix.Stat_t, error) {
	folder, err := r.openFolder(filepath.Dir(path))
	if err != nil {
		return "", unix.Stat_t{}, err
	}
	defer func() { _ = unix.Close(folder) }()
	return hashAt(folder, filepath.Base(path))
}

// linkAt is where the link name in folder leads, or "" if it is no link.
func linkAt(folder int, name string) string {
	buffer := make([]byte, unix.PathMax)
	n, err := unix.Readlinkat(folder, name, buffer)
	if err != nil || n == len(buffer) {
		return ""
	}
	return string(buffer[:n])
}

// atRemoveDir makes a removal one of an empty folder.
const atRemoveDir = unix.AT_REMOVEDIR

// step runs do, which takes path away or replaces it.
func (r *runner) step(path string, do func() error) error {
	if r.env.Delete != nil {
		return r.env.Delete(path, do)
	}
	return do()
}

// removeIf deletes the file, link or empty folder (flags atRemoveDir) at path, if check
// still accepts it just before. It reports whether it did: not what was gone already or is no
// longer what check wants. Every deletion of this package is here, and nothing else decides that
// path may go: it must be in reach, with no link or mount on the way.
func (r *runner) removeIf(path string, flags int, check func(folder int, name string) bool) (bool, error) {
	folder, err := r.openFolder(filepath.Dir(path))
	if errors.Is(err, unix.ENOENT) || errors.Is(err, unix.ENOTDIR) {
		return false, nil
	} else if err != nil {
		return false, err
	}
	defer func() { _ = unix.Close(folder) }()
	name := filepath.Base(path)
	if !check(folder, name) {
		return false, nil
	}
	if !slices.ContainsFunc(r.reach, func(place string) bool { return within(path, place) }) {
		return false, errors.New("this is not part of an older Rolecall")
	}
	if at, err := r.mounted(); err != nil || at != "" {
		return false, cmp.Or(err, fmt.Errorf("something is mounted at %s", at))
	}
	err = r.step(path, func() error { return unix.Unlinkat(folder, name, flags) })
	// A folder that a file was just saved in stays.
	if errors.Is(err, unix.ENOENT) || flags == atRemoveDir && (errors.Is(err, unix.ENOTEMPTY) || errors.Is(err, unix.EEXIST)) {
		return false, nil
	}
	return err == nil, err
}
