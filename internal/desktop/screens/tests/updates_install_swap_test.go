package screens_test

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"testing"
	"time"
)

// The stand-in for another program, run by the same user, that changes an update on this
// computer. It finds a copy by what is in it, so its name, folder and links do not matter.

const (
	// shortestPart is how much of the update, from anywhere in it, a file must hold to count as
	// part of a copy. A shorter one could match by chance. The start of it counts at any length.
	shortestPart = 16
	// smallFile is the most a new file may hold without the test knowing what it is. The
	// checksums, a signature and a note of progress all fit.
	smallFile = 64 << 10
)

// forged is what the other program puts in place of the update.
var forged = contents("made by another program", updateSize)

// swaps is what became of the attempts to swap the update. Anything but these two is failed: a
// fault in this harness, which must not pass for an update that protects its file.
type swaps struct {
	swapped int
	locked  int // kept out by a lock on the file, which lasts as long as the update holds it
	failed  error
}

func (s *swaps) add(more swaps) {
	s.swapped += more.swapped
	s.locked += more.locked
	s.failed = errors.Join(s.failed, more.failed)
}

func (s *swaps) note(err error) {
	switch {
	case err == nil:
		s.swapped++
	case isLocked(err):
		s.locked++
	case !errors.Is(err, fs.ErrNotExist): // it may have been removed since
		s.failed = errors.Join(s.failed, err)
	}
}

// isLocked recognises a file that Windows keeps from other programs while one has it open.
// Permissions are no such protection: the user who set them can set them back.
func isLocked(err error) bool {
	const sharingViolation, lockViolation = syscall.Errno(32), syscall.Errno(33)
	return runtime.GOOS == "windows" && (errors.Is(err, sharingViolation) || errors.Is(err, lockViolation))
}

// copyIn finds body, the start of it or a part of it in held, and says where the part begins.
func copyIn(held, body []byte) (at int, found bool) {
	switch {
	case len(held) == 0 || len(held) > len(body):
		return 0, false
	case bytes.HasPrefix(body, held):
		return 0, true
	case len(held) < shortestPart:
		return 0, false
	}
	// Search for a short prefix first. Trying the entire file at every offset
	// is much slower for the large, unrelated files in the Workspace backups.
	prefix := held[:shortestPart]
	for start := 0; start <= len(body)-len(held); {
		at = bytes.Index(body[start:], prefix)
		if at < 0 {
			break
		}
		at += start
		if bytes.HasPrefix(body[at:], held) {
			return at, true
		}
		start = at + 1
	}
	return 0, false
}

// notePresent records what is in the folders an update could use, before it begins.
func (u *updating) notePresent() {
	u.t.Helper()
	present := map[string]int64{}
	if err := u.eachFile(func(path string, info fs.FileInfo) { present[path] = info.Size() }); err != nil {
		u.t.Fatal(err)
	}
	u.set(func() { u.present = present })
}

// eachFile visits every file in the folders newUpdating made. It reads folders the update has
// closed to itself.
func (u *updating) eachFile(visit func(path string, info fs.FileInfo)) error {
	var failed error
	var look func(folder string)
	look = func(folder string) {
		var entries []fs.DirEntry
		err := u.insist(folder, func() (err error) {
			// Windows opens no folder while it is renamed, as the app does with a finished backup.
			for end := time.Now().Add(2 * time.Second); ; time.Sleep(time.Millisecond) {
				if entries, err = os.ReadDir(folder); !isLocked(err) || time.Now().After(end) {
					return err
				}
			}
		})
		if err != nil && !errors.Is(err, fs.ErrNotExist) {
			failed = errors.Join(failed, err)
		}
		for _, entry := range entries {
			path := filepath.Join(folder, entry.Name())
			if entry.IsDir() {
				// The app is deleting this old backup, and Windows refuses to open what is half gone.
				if runtime.GOOS == "windows" && strings.HasPrefix(entry.Name(), ".rolecall-retiring-") {
					continue
				}
				look(path)
				continue
			}
			if !entry.Type().IsRegular() {
				continue
			}
			var info fs.FileInfo
			err := u.insist(path, func() (err error) {
				info, err = os.Lstat(path)
				return err
			})
			if err == nil {
				visit(path, info)
			} else if !errors.Is(err, fs.ErrNotExist) {
				failed = errors.Join(failed, err)
			}
		}
	}
	look(u.home)
	look(filepath.Dir(u.root))
	return failed
}

// stagedCopy is a file that holds the update, part of it, or nothing yet.
type stagedCopy struct {
	path string
	held []byte
	at   int // where in the update held begins
	// swapped is whether held is from the other program and not from the update.
	swapped bool
	// locked is whether the update keeps other programs from reading it, so held is not known.
	locked bool
}

// staged finds every copy of the update, and every one that swap put in its place. A file that is empty counts if it was made, or
// emptied, since the click: the update may still be in a buffer. unknown are the other new files
// that could hold a copy in a form this cannot read, such as a compressed one.
func (u *updating) staged() (found []stagedCopy, unknown []string, err error) {
	u.mu.Lock()
	present, genuine := u.present, u.genuine.files[updateFile]
	u.mu.Unlock()
	// The app makes a backup beside the Workspace, perhaps while this looks. So there a file
	// counts only if it holds a copy, and not because it is new.
	var unread error
	err = u.eachFile(func(path string, info fs.FileInfo) {
		if path == u.otherProgram() || isDatabase(path) {
			return
		}
		size, was := present[path]
		isNew := (!was || size != info.Size()) && !within(filepath.Dir(u.root), path)
		if info.Size() == 0 {
			if isNew {
				found = append(found, stagedCopy{path: path})
			}
			return
		}
		if info.Size() <= int64(len(genuine)) {
			var held []byte
			if readErr := u.insist(path, func() (err error) {
				held, err = os.ReadFile(path)
				return err
			}); readErr != nil {
				if isNew && isLocked(readErr) {
					found = append(found, stagedCopy{path: path, locked: true})
				} else if !errors.Is(readErr, fs.ErrNotExist) {
					unread = errors.Join(unread, readErr)
				}
				return
			}
			for _, body := range [][]byte{genuine, forged} {
				if at, ok := copyIn(held, body); ok {
					found = append(found, stagedCopy{path: path, held: held, at: at, swapped: &body[0] == &forged[0]})
					return
				}
			}
		}
		if isNew && info.Size() > smallFile {
			unknown = append(unknown, path)
		}
	})
	return found, unknown, errors.Join(err, unread)
}

// isDatabase is whether path is a Workspace's database. Closing any handle to it takes away the
// locks this process has on it, and the app runs in this process, so the test never opens it.
func isDatabase(path string) bool { return strings.HasPrefix(filepath.Base(path), "rolecall.sqlite") }

func within(folder, path string) bool {
	rel, err := filepath.Rel(folder, path)
	return err == nil && filepath.IsLocal(rel)
}

func (u *updating) otherProgram() string { return filepath.Join(u.home, "other-program") }

// left are the copies that still hold the update, or nothing yet.
func left(found []stagedCopy) []stagedCopy {
	return slices.DeleteFunc(found, func(c stagedCopy) bool { return c.swapped })
}

// swap puts data in place of every copy of the update on this computer, as another program run
// by the same user and set on doing it could. In place, it writes over the file, so that a
// program that has it open reads the new bytes. Otherwise it puts another file at the same
// path. An update that leaves no file to find gives it nothing to swap.
func (u *updating) swap(data []byte, inPlace bool) (all swaps) {
	found, _, err := u.staged()
	if err != nil {
		all.failed = err
	}
	for _, staged := range found {
		if bytes.Equal(staged.held, data) {
			continue
		}
		put := data
		if staged.at > 0 {
			put = data[staged.at : staged.at+len(staged.held)]
		}
		all.note(u.insist(staged.path, func() error {
			if inPlace {
				return os.WriteFile(staged.path, put, 0o600)
			}
			return replaceFile(staged.path, u.otherProgram(), put)
		}))
	}
	return all
}

// insist does something to path. If permissions stop it, it sets them back, on path and on its
// folder, and tries again. It changes nothing outside the folders newUpdating made.
func (u *updating) insist(path string, do func() error) error {
	err := do()
	if !errors.Is(err, fs.ErrPermission) {
		return err
	}
	for _, protected := range []string{filepath.Dir(path), path} {
		if !within(u.home, protected) && !within(filepath.Dir(u.root), protected) {
			continue
		}
		if err := os.Chmod(protected, 0o700); err != nil {
			return err
		}
	}
	return do()
}

// replaceFile puts data at path as a new file, which it first writes to other.
func replaceFile(path, other string, data []byte) error {
	if err := os.WriteFile(other, data, 0o600); err != nil {
		return err
	}
	err := os.Rename(other, path)
	if err != nil && runtime.GOOS == "windows" {
		// Windows says "access denied" both for a read-only file and for one that is open.
		// Removing it first gets past the first, and names the second.
		if err = os.Remove(path); err == nil {
			err = os.Rename(other, path)
		}
	}
	if err != nil {
		_ = os.Remove(other)
	}
	return err
}

// checkedMoment is what the other program found and did when the app said an update had passed
// its check. Every byte of it must have been written by then.
type checkedMoment struct {
	tried   swaps
	genuine []byte
	open    []openCopy // the copies this process had open
	watched []watchedFile
}

// openCopy is a file this process has open that holds the update or part of it. It may have no
// name any more.
type openCopy struct {
	name string
	info fs.FileInfo
}

// watchedFile is a file that must keep holding want. The test keeps it open, so that taking away
// its name does not hide a late write.
type watchedFile struct {
	path string
	file *os.File
	want []byte
}

// swapWhenChecked swaps every copy once the app says the update has passed its check, and fails
// the test if it left one, or cannot tell.
func (u *updating) swapWhenChecked(inPlace bool) {
	m := &checkedMoment{genuine: u.genuine.files[updateFile]}
	m.open = openCopies(u.t, m.genuine)
	for _, open := range m.open {
		if name, gone := strings.CutSuffix(open.name, " (deleted)"); !gone && !within(u.home, name) && !within(filepath.Dir(u.root), name) {
			u.t.Errorf("the update is kept in %s, outside the folders the test can swap it in", name)
		}
	}
	before, _, err := u.staged()
	if err != nil {
		u.t.Errorf("look for the update: %v", err)
	}
	if !inPlace && runtime.GOOS != "windows" {
		// The file that is replaced lives on for a program that has it open. Windows has no
		// open file to watch (see watch), and the path soon holds the other program's file.
		for _, staged := range before {
			if !staged.locked {
				u.watch(m, staged.path, staged.held)
			}
		}
	}
	m.tried = u.swap(forged, inPlace)
	after, unknown, err := u.staged()
	if err != nil {
		u.t.Errorf("look for what is left of the update: %v", err)
	}
	if missed := left(after); m.tried.locked == 0 && len(missed) != 0 {
		u.t.Errorf("the other program did not reach %d copies of the update, such as %s", len(missed), missed[0].path)
	}
	if len(unknown) != 0 {
		u.t.Errorf("%v appeared during the update, and the test cannot tell whether they hold a copy of it", unknown)
	}
	for _, staged := range before {
		// What is at each path now is the other program's.
		if now, err := os.ReadFile(staged.path); err == nil {
			u.watch(m, staged.path, now)
		}
	}
	u.set(func() { u.moment = m })
}

// watch keeps the file at path open, but on Windows, where that would stop the app removing it.
func (u *updating) watch(m *checkedMoment, path string, want []byte) {
	watched := watchedFile{path: path, want: want}
	if runtime.GOOS != "windows" {
		file, err := os.Open(path)
		if err != nil {
			u.t.Errorf("watch the update: %v", err)
			return
		}
		u.t.Cleanup(func() { _ = file.Close() })
		watched.file = file
		info, err := file.Stat()
		if err != nil {
			u.t.Errorf("watch the update: %v", err)
			return
		}
		m.open = append(m.open, openCopy{name: path, info: info}) // the test has it open too
	}
	m.watched = append(m.watched, watched)
}

// requireNothingWrittenSince fails if any of the update was written after it had passed its
// check, such as by flushing a buffer. That could undo a swap, or stage a copy unseen.
func (u *updating) requireNothingWrittenSince(m *checkedMoment) {
	if m == nil {
		return
	}
	const late = "after UpdateInstaller.Checked, when all of the update must have been written"
	for _, watched := range m.watched {
		var now []byte
		var err error
		if watched.file != nil {
			now, err = io.ReadAll(io.NewSectionReader(watched.file, 0, int64(len(watched.want))+1))
		} else if now, err = os.ReadFile(watched.path); errors.Is(err, fs.ErrNotExist) {
			continue
		}
		if err != nil {
			u.t.Errorf("read %s: %v", watched.path, err)
		} else if !bytes.Equal(now, watched.want) {
			u.t.Errorf("%s was written to %s", watched.path, late)
		}
	}
	for _, open := range openCopies(u.t, m.genuine) {
		if !slices.ContainsFunc(m.open, func(known openCopy) bool {
			return os.SameFile(known.info, open.info) && known.info.Size() == open.info.Size()
		}) {
			u.t.Errorf("%s was written %s", open.name, late)
		}
	}
	if m.tried.locked != 0 {
		return
	}
	found, _, err := u.staged()
	if err != nil {
		u.t.Errorf("look for the update: %v", err)
	}
	for _, staged := range left(found) {
		if len(staged.held) != 0 {
			u.t.Errorf("%s was written %s", staged.path, late)
		}
	}
}

// openCopies are the files this process has open that hold genuine or part of it. Only Linux
// lists them by name, so elsewhere it finds none.
func openCopies(t *testing.T, genuine []byte) (found []openCopy) {
	t.Helper()
	if runtime.GOOS != "linux" {
		return nil
	}
	const open = "/proc/self/fd"
	entries, err := os.ReadDir(open)
	if err != nil {
		t.Error(err)
		return nil
	}
	for _, entry := range entries {
		path := filepath.Join(open, entry.Name())
		info, err := os.Stat(path)
		if err != nil || !info.Mode().IsRegular() || info.Size() > int64(len(genuine)) {
			continue // one may have been closed since
		}
		name, err := os.Readlink(path)
		if err != nil || isDatabase(name) {
			continue
		}
		held, err := os.ReadFile(path)
		if err != nil {
			continue
		}
		if _, ok := copyIn(held, genuine); ok {
			found = append(found, openCopy{name: name, info: info})
		}
	}
	return found
}

// The stand-in must find a copy however it is kept, and say so if it cannot tell.
func TestTheStandInForAnotherProgramFindsEveryKindOfCopy(t *testing.T) {
	u := newUpdating(t)
	genuine := u.genuine.files[updateFile]
	write := func(t *testing.T, path string, data []byte) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	folder := filepath.Join(u.home, "tmp", "staged")
	in := func(name string) string { return filepath.Join(folder, name) }
	for name, tc := range map[string]struct {
		stage  func(t *testing.T)
		copies int
	}{
		"another name in a subfolder": {func(t *testing.T) { write(t, in("a/b/c.bin"), genuine) }, 1},
		"all but the last 66,304 bytes": {func(t *testing.T) {
			write(t, in(updateFile), genuine[:4128000])
		}, 1},
		"one byte":    {func(t *testing.T) { write(t, in(updateFile), genuine[:1]) }, 1},
		"nothing yet": {func(t *testing.T) { write(t, in(updateFile), nil) }, 1},
		"two links": {func(t *testing.T) {
			write(t, in(updateFile), genuine)
			if err := os.Link(in(updateFile), in("link")); err != nil {
				t.Fatal(err)
			}
		}, 2},
		"split in three": {func(t *testing.T) {
			write(t, in("1"), genuine[:1<<20])
			write(t, in("2"), genuine[1<<20:3<<20])
			write(t, in("3"), genuine[3<<20:])
		}, 3},
		"in a new backup": {func(t *testing.T) {
			write(t, filepath.Join(u.root+"-backup-new", updateFile), genuine)
			write(t, filepath.Join(u.root+"-backup-new", "empty"), nil) // part of the backup
		}, 1},
		"in the Workspace": {func(t *testing.T) { write(t, filepath.Join(u.root, "staged", updateFile), genuine) }, 1},
	} {
		for _, inPlace := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s, in place %v", name, inPlace), func(t *testing.T) {
				u.notePresent()
				tc.stage(t)
				defer func() {
					_ = os.RemoveAll(folder)
					_ = os.RemoveAll(filepath.Join(u.root, "staged"))
					_ = os.RemoveAll(u.root + "-backup-new")
				}()
				got := u.swap(forged, inPlace)
				// Written in place, a second link is changed with the first.
				if got.failed != nil || got.swapped != tc.copies {
					t.Errorf("swapped %+v, want %d", got, tc.copies)
				}
				if found, unknown, err := u.staged(); err != nil || len(left(found)) != 0 || len(unknown) != 0 {
					t.Errorf("left %d copies and %v, %v", len(left(found)), unknown, err)
				}
			})
		}
	}
	t.Run("in a form it cannot read", func(t *testing.T) {
		u.notePresent()
		mixed := bytes.Clone(genuine)
		slices.Reverse(mixed)
		write(t, in("packed"), mixed)
		if found, unknown, err := u.staged(); err != nil || len(found) != 0 || !slices.Equal(unknown, []string{in("packed")}) {
			t.Errorf("found %d copies and %v, %v", len(found), unknown, err)
		}
	})
}
