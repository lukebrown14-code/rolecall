package screens

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode"

	configfile "github.com/lukebrown14-code/rolecall/internal/config"
	"github.com/lukebrown14-code/rolecall/internal/store"
)

// downloadPolicy controls how copyToDownloads responds when the destination already exists.
type downloadPolicy int

const (
	// downloadAsk stops with copyClash if a file of the same name already exists.
	downloadAsk downloadPolicy = iota
	// downloadReplace atomically replaces any existing file of the same name.
	downloadReplace
	// downloadSkip leaves any existing file untouched and reports copySkipped.
	downloadSkip
)

// copyOutcome is the result of one copyToDownloads call.
type copyOutcome int

const (
	copySaved copyOutcome = iota
	copyReplaced
	copySkipped
	copyClash
)

// downloadDirError reports that the configured Downloads folder is missing, not a folder,
// or not writable.
type downloadDirError struct {
	Dir        string
	Missing    bool
	NotDir     bool
	Unwritable bool
	Err        error
}

func (e *downloadDirError) Error() string {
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

func (e *downloadDirError) Unwrap() error { return e.Err }

// safeDownloadName turns any stored filename into a plain filename that cannot escape its
// folder, hide behind a leading dot, or smuggle control or bidi-override characters.
// Both browser downloads (attachmentHeader) and native Downloads copies use this rule.
func safeDownloadName(name string) string {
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

// defaultDownloadsDir is the operating system's default Downloads folder (~/Downloads).
func defaultDownloadsDir() string {
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return ""
	}
	return filepath.Join(home, "Downloads")
}

// effectiveDownloads returns the Downloads folder path and its origin ("config.toml" or
// "default").
func (a *app) effectiveDownloads(cfg configfile.Config) (dir, source string) {
	dir = strings.TrimSpace(cfg.Downloads)
	source = cfg.DownloadsSource
	if dir == "" {
		dir = defaultDownloadsDir()
		source = configfile.SourceDefault
	}
	if source == "" {
		source = configfile.SourceDefault
	}
	return filepath.Clean(dir), source
}

// downloadsFolder reads the current Downloads folder from config.toml (or the OS default
// when unset). A broken config.toml returns its load error.
func (a *app) downloadsFolder() (string, error) {
	cfg, err := a.machineConfig()
	if err != nil {
		return "", err
	}
	dir, _ := a.effectiveDownloads(cfg)
	if dir == "" || dir == "." {
		return "", &downloadDirError{Missing: true}
	}
	return dir, nil
}

// copyToDownloads copies src into dir under safeDownloadName(rawName). The write goes to a
// temp file in dir, syncs and closes it, and renames or links it into place so a failure
// never leaves a partial file.
func copyToDownloads(dir, rawName string, src io.Reader, policy downloadPolicy) (dst, safeName string, outcome copyOutcome, err error) {
	safeName = safeDownloadName(rawName)
	dir = filepath.Clean(dir)

	info, statErr := os.Stat(dir)
	if statErr != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			return "", safeName, 0, &downloadDirError{Dir: dir, Missing: true, Err: statErr}
		}
		return "", safeName, 0, &downloadDirError{Dir: dir, Unwritable: isPermErr(statErr), Err: statErr}
	}
	if !info.IsDir() {
		return "", safeName, 0, &downloadDirError{Dir: dir, NotDir: true}
	}

	dst = filepath.Join(dir, safeName)
	if filepath.Dir(dst) != dir || filepath.Base(dst) != safeName {
		return "", safeName, 0, errors.New("unsafe download filename")
	}

	_, lstatErr := os.Lstat(dst)
	exists := lstatErr == nil
	if lstatErr != nil && !errors.Is(lstatErr, os.ErrNotExist) {
		return "", safeName, 0, &downloadDirError{Dir: dir, Unwritable: isPermErr(lstatErr), Err: lstatErr}
	}
	if exists {
		switch policy {
		case downloadAsk:
			return dst, safeName, copyClash, nil
		case downloadSkip:
			return dst, safeName, copySkipped, nil
		}
	}

	tmp, createErr := os.CreateTemp(dir, downloadTempPattern)
	if createErr != nil {
		return "", safeName, 0, &downloadDirError{Dir: dir, Unwritable: isPermErr(createErr), Err: createErr}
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

	if policy == downloadReplace {
		if renameErr := os.Rename(tmpPath, dst); renameErr != nil {
			return "", safeName, 0, classifyDirErr(dir, renameErr)
		}
		committed = true
		if exists {
			return dst, safeName, copyReplaced, nil
		}
		return dst, safeName, copySaved, nil
	}

	// downloadAsk saw no file at dst; link atomically so a concurrent file is never clobbered.
	if linkErr := os.Link(tmpPath, dst); linkErr == nil {
		_ = os.Remove(tmpPath)
		committed = true
		return dst, safeName, copySaved, nil
	} else if errors.Is(linkErr, os.ErrExist) {
		return dst, safeName, copyClash, nil
	} else if isPermErr(linkErr) {
		return "", safeName, 0, &downloadDirError{Dir: dir, Unwritable: true, Err: linkErr}
	}

	// Filesystem without hardlink support: re-check and rename.
	if _, checkErr := os.Lstat(dst); checkErr == nil {
		return dst, safeName, copyClash, nil
	}
	if renameErr := os.Rename(tmpPath, dst); renameErr != nil {
		return "", safeName, 0, classifyDirErr(dir, renameErr)
	}
	committed = true
	return dst, safeName, copySaved, nil
}

func isPermErr(err error) bool {
	return errors.Is(err, os.ErrPermission) || errors.Is(err, syscall.EROFS) || errors.Is(err, syscall.EACCES)
}

func classifyDirErr(dir string, err error) error {
	if isPermErr(err) {
		return &downloadDirError{Dir: dir, Unwritable: true, Err: err}
	}
	return err
}
