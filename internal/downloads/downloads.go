// Package downloads saves files into the Owner's Downloads folder, for the Desktop app and
// the MCP server.
package downloads

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"unicode"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

const (
	tempPattern = ".rolecall-download-*"
	fileMode    = 0o600
	// firstNumber is the first copy of a name to carry a number.
	firstNumber = 2
)

// link is os.Link; a test stands in for a filesystem without hard links.
var link = os.Link

// Policy controls how Copy responds when the destination already exists.
type Policy int

const (
	// Ask stops with Clash if a file of the same name already exists.
	Ask Policy = iota
	// Replace atomically replaces any existing file of the same name.
	Replace
	// Skip leaves any existing file untouched and reports Skipped.
	Skip
)

// Outcome is the result of one Copy call.
type Outcome int

const (
	Saved Outcome = iota
	Replaced
	Skipped
	Clash
)

// DirError reports that the configured Downloads folder is missing, not a folder,
// or not writable.
type DirError struct {
	Dir        string
	Missing    bool
	NotDir     bool
	Unwritable bool
	Err        error
}

func (e *DirError) Error() string {
	switch {
	case e.Missing:
		return "The Downloads folder does not exist. Choose another folder to save downloads."
	case e.NotDir:
		return "The configured Downloads path is not a folder. Choose a folder to save downloads."
	case e.Unwritable:
		return "The Downloads folder is not writable. Check its permissions or choose another folder."
	default:
		return "The Downloads folder could not be used. Choose another folder to save downloads."
	}
}

func (e *DirError) Unwrap() error { return e.Err }

// SafeName turns any stored filename into a plain filename that cannot escape its
// folder, hide behind a leading dot, or smuggle control or bidi-override characters.
// Both browser downloads (attachmentHeader) and native Downloads copies use this rule.
func SafeName(name string) string {
	name = strings.Map(func(r rune) rune {
		if strings.ContainsRune(`/\:*?"<>|`, r) || unicode.Is(unicode.Cf, r) {
			return '_'
		}
		return r
	}, store.DisplayText(name))
	if name = strings.TrimLeft(name, ". "); name == "" {
		return "download"
	}
	return name
}

// Copy copies src into dir under SafeName(rawName). The write goes to a
// temp file in dir, syncs and closes it, and renames or links it into place so a failure
// never leaves a partial file.
func Copy(dir, rawName string, src io.Reader, policy Policy) (dst, safeName string, outcome Outcome, err error) {
	safeName = SafeName(rawName)
	dir = filepath.Clean(dir)

	info, statErr := os.Stat(dir)
	if statErr != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			return "", safeName, 0, &DirError{Dir: dir, Missing: true, Err: statErr}
		}
		return "", safeName, 0, &DirError{Dir: dir, Unwritable: isPermErr(statErr), Err: statErr}
	}
	if !info.IsDir() {
		return "", safeName, 0, &DirError{Dir: dir, NotDir: true}
	}

	dst = filepath.Join(dir, safeName)
	if filepath.Dir(dst) != dir || filepath.Base(dst) != safeName {
		return "", safeName, 0, errors.New("unsafe download filename")
	}

	_, lstatErr := os.Lstat(dst)
	exists := lstatErr == nil
	if lstatErr != nil && !errors.Is(lstatErr, os.ErrNotExist) {
		return "", safeName, 0, &DirError{Dir: dir, Unwritable: isPermErr(lstatErr), Err: lstatErr}
	}
	if exists {
		switch policy {
		case Ask:
			return dst, safeName, Clash, nil
		case Skip:
			return dst, safeName, Skipped, nil
		}
	}

	tmp, createErr := os.CreateTemp(dir, tempPattern)
	if createErr != nil {
		return "", safeName, 0, &DirError{Dir: dir, Unwritable: isPermErr(createErr), Err: createErr}
	}
	tmpPath := tmp.Name()
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(tmpPath)
		}
	}()

	if _, copyErr := io.Copy(tmp, src); copyErr != nil {
		_ = tmp.Close()
		return "", safeName, 0, copyErr
	}
	if syncErr := tmp.Sync(); syncErr != nil {
		_ = tmp.Close()
		return "", safeName, 0, syncErr
	}
	if closeErr := tmp.Close(); closeErr != nil {
		return "", safeName, 0, closeErr
	}

	if policy == Replace {
		if renameErr := os.Rename(tmpPath, dst); renameErr != nil {
			return "", safeName, 0, classifyDirErr(dir, renameErr)
		}
		committed = true
		if exists {
			return dst, safeName, Replaced, nil
		}
		return dst, safeName, Saved, nil
	}

	// Ask saw no file at dst; link atomically so a concurrent file is never clobbered.
	if linkErr := link(tmpPath, dst); linkErr == nil {
		_ = os.Remove(tmpPath)
		committed = true
		return dst, safeName, Saved, nil
	} else if errors.Is(linkErr, os.ErrExist) {
		return dst, safeName, Clash, nil
	}

	// No hard links here (Linux exFAT answers EPERM): create the name exclusively and write
	// into that file, so nothing is ever renamed over what another program put there.
	if err := writeNew(dst, tmpPath); errors.Is(err, os.ErrExist) {
		return dst, safeName, Clash, nil
	} else if err != nil {
		return "", safeName, 0, classifyDirErr(dir, err)
	}
	return dst, safeName, Saved, nil
}

// writeNew copies from into a file it makes at dst, which it removes if the copy fails.
func writeNew(dst, from string) (err error) {
	src, err := os.Open(from)
	if errors.Is(err, os.ErrNotExist) {
		return errors.New("the temporary copy was removed")
	}
	if err != nil {
		return err
	}
	defer func() { _ = src.Close() }()
	f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, fileMode)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			_ = os.Remove(dst)
		}
	}()
	_, err = io.Copy(f, src)
	if err == nil {
		err = f.Sync()
	}
	return errors.Join(err, f.Close())
}

func isPermErr(err error) bool {
	return errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.EROFS) || errors.Is(err, syscall.EACCES)
}

func classifyDirErr(dir string, err error) error {
	if isPermErr(err) {
		return &DirError{Dir: dir, Unwritable: true, Err: err}
	}
	return err
}

// Numbered is SafeName(name), with " (n)" before the extension when n is over 1.
func Numbered(name string, n int) string {
	name = SafeName(name)
	if n < firstNumber {
		return name
	}
	ext := filepath.Ext(name)
	return strings.TrimSuffix(name, ext) + " (" + strconv.Itoa(n) + ")" + ext
}
