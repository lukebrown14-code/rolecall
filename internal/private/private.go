// Package private keeps Rolecall's files readable by the Owner alone on Windows, which ignores the
// Unix modes that do it on Linux and macOS (#533).
//
// A private folder on Windows has an access list of its own, which takes nothing from the folder it
// is in. It names the Owner's account, the system and the administrators, whom
// Windows lets into every user's folders, and what is made in the folder inherits it. A
// file moved in from elsewhere keeps the list it had, so each needs a look as well.
package private

import (
	"errors"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

// Keeper makes files and folders private. Each change is of one file or folder, and in one step. A
// new list is written only once it is known to give the Owner full control. So one that stops part
// way leaves everything open to the Owner. What may be someone else's, or has rules that Rolecall
// would have to weigh, stays as it is and is an error.
type Keeper interface {
	// Folder makes the folder at path private, whatever the folder it is in allows. It does not
	// change what is in it already. closed names who could use it before and no longer can.
	Folder(path string) (closed []string, err error)
	// Inside makes a file or folder in a private folder private too, as if it had been made there.
	Inside(path string) (closed []string, err error)
	// File makes private a file that is in a folder which need not be.
	File(path string) error
	// NewFile and NewFolder make a file or folder that is private from its first moment, whatever
	// the folder it is in allows. path must not exist. exposed is why it is not private, or nil: it
	// is made all the same, as others allow in the folder. A link at path is not followed: it exists.
	NewFile(path string) (f *os.File, exposed, err error)
	NewFolder(path string) (exposed, err error)
	// Loose reports a file or folder that others can read, or may be able to.
	Loose(path string) (bool, error)
}

// Windows is the Keeper of this system, or nil on one where Unix modes do its work. Only a test
// sets it.
var Windows = system()

const (
	dirMode  = 0o700
	fileMode = 0o600
)

// CreateFile makes the file at path, which must not exist, readable by the Owner alone from its
// first moment. exposed is why others may read it, or nil. Every private file that Rolecall makes
// outside a private folder is made here or in CreateTemp, and every such folder in Mkdir or MkdirTemp.
func CreateFile(path string) (f *os.File, exposed, err error) {
	if Windows != nil {
		return Windows.NewFile(path)
	}
	f, err = os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, fileMode)
	return f, nil, err
}

// CreateTemp is os.CreateTemp for a file that is private as CreateFile's is.
func CreateTemp(dir, pattern string) (f *os.File, exposed, err error) {
	if Windows == nil {
		f, err = os.CreateTemp(dir, pattern)
		return f, nil, err
	}
	err = eachName(dir, pattern, func(path string) error {
		f, exposed, err = Windows.NewFile(path)
		return err
	})
	return f, exposed, err
}

// Mkdir is os.Mkdir for a folder that is private as CreateFile's file is, as is all that is made in it.
func Mkdir(path string) (exposed, err error) {
	if Windows != nil {
		return Windows.NewFolder(path)
	}
	return nil, os.Mkdir(path, dirMode)
}

// MkdirTemp is os.MkdirTemp for a folder that is private as Mkdir's is.
func MkdirTemp(dir, pattern string) (path string, exposed, err error) {
	if Windows == nil {
		path, err = os.MkdirTemp(dir, pattern)
		return path, nil, err
	}
	err = eachName(dir, pattern, func(name string) error {
		path = name
		exposed, err = Windows.NewFolder(name)
		return err
	})
	if err != nil {
		return "", nil, err
	}
	return path, exposed, nil
}

// eachName calls create with names of pattern in dir, as os.CreateTemp reads them, until one is free.
func eachName(dir, pattern string, create func(path string) error) error {
	if dir == "" {
		dir = os.TempDir()
	}
	before, after := pattern, ""
	if i := strings.LastIndexByte(pattern, '*'); i >= 0 {
		before, after = pattern[:i], pattern[i+1:]
	}
	const tries = 100
	var err error
	for range tries {
		if err = create(filepath.Join(dir, before+strconv.FormatUint(uint64(rand.Uint32()), 10)+after)); !errors.Is(err, fs.ErrExist) {
			break
		}
	}
	return err
}

// Moment is the error for what is private now and may not have been while Rolecall wrote it.
type Moment struct{ Err error }

func (m Moment) Error() string {
	return "it may have been open to others for a moment: " + m.Err.Error()
}

func (m Moment) Unwrap() error { return m.Err }

// These are reasons to leave a file or folder as it is. None stops Rolecall from using it.
var (
	// ErrNoPermissions is a disk that keeps no access lists, such as most USB sticks.
	ErrNoPermissions = errors.New("the disk cannot limit who reads a file")
	// ErrNetwork is a network drive. Its server knows the Owner by an account that may not be the
	// one Windows has here, so a list that names this one could lock the Owner out.
	ErrNetwork = errors.New("it is on a network drive")
	// ErrOtherAccount is a file that is or may be someone else's, whom a new list would lock out.
	ErrOtherAccount = errors.New("it belongs to another Windows account")
	// ErrLinked is a file with more than one name. The others may be outside the Workspace.
	ErrLinked = errors.New("the file has more than one name on the disk (a hard link), so changing it could change a file elsewhere")
	// ErrRules is a list with an entry that denies access, or of a kind Rolecall does not read. What a
	// new list would do to the Owner's access is then not certain.
	ErrRules = errors.New("it has a permission rule that Rolecall does not change, such as one that denies access")
	// ErrUnknownAccount is the one that comes after everyone else was shut out: an account that Windows
	// could not look up keeps its access, as it may be the Owner's on another computer.
	ErrUnknownAccount = errors.New("Windows could not look up an account that has access to it, so that account kept its access")
)

// CannotLimit reports an err that is about the disk, and so is not one to put right.
func CannotLimit(err error) bool {
	var moment Moment
	return !errors.As(err, &moment) && (errors.Is(err, ErrNoPermissions) || errors.Is(err, ErrNetwork))
}

// Note tells the Owner that what could not be made private because of err, or is "" without one.
// what starts a sentence, such as "This Workspace". The note names no file.
func Note(what string, err error) string {
	var moment Moment
	switch {
	case err == nil:
		return ""
	case errors.As(err, &moment):
		return fmt.Sprintf("%s could not be kept private while Rolecall was writing, so other Windows accounts on this computer may have been able to read it for a moment. It is private now. The reason: %s.", what, Reason(moment.Err))
	case errors.Is(err, ErrNoPermissions):
		return what + " is on a disk that cannot limit who reads it, such as a USB stick formatted as FAT or exFAT. Anyone who can use the disk can read it. To keep it private, move it to a disk formatted as NTFS."
	case errors.Is(err, ErrNetwork):
		return what + " is on a network drive, which decides for itself who can read it. Rolecall did not change that. Check who else can open the drive."
	case errors.Is(err, ErrOtherAccount):
		return what + " belongs to another Windows account, perhaps one from another computer, so Rolecall did not change who can read it. Use Rolecall from that account to make it private, or make this account its owner in Windows."
	case errors.Is(err, ErrUnknownAccount):
		return what + " could not be confirmed as private. Windows could not look up an account that has access to it, so that account kept its access. If you do not know it, remove it under Properties, Security in Windows."
	}
	return fmt.Sprintf("%s could not be made private, so other Windows accounts on this computer may be able to read it: %s.", what, Reason(err))
}

// Reason is err, or the first of several joined, without the path in it.
func Reason(err error) string {
	var at *os.PathError
	if errors.As(err, &at) {
		err = at.Err
	}
	first, _, _ := strings.Cut(err.Error(), "\n")
	return strings.TrimSuffix(first, ".")
}
