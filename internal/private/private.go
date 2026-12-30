// Package private keeps Rolecall's files readable by the Owner alone on Windows, which ignores the
// Unix modes that do it on Linux and macOS (#533).
//
// A private folder on Windows has an access list of its own, which takes nothing from the folder it
// is in. It names the Owner's account and the system, and what is made in the folder inherits it. A
// file moved in from elsewhere keeps the list it had, so each needs a look as well.
package private

import (
	"errors"
	"fmt"
	"os"
	"strings"
)

// Keeper makes files and folders private. Each change is of one file or folder, takes effect at
// once, and is taken back if the Owner could then no longer open it. So one that stops part way
// leaves everything open to the Owner.
type Keeper interface {
	// Folder makes the folder at path private, whatever the folder it is in allows. It does not
	// change what is in it already. made says that Rolecall has just made it. closed names the
	// accounts that someone had given access to this folder itself, and that no longer have it.
	Folder(path string, made bool) (closed []string, err error)
	// Inside makes a file or folder in a private folder private too, as if it had been made there.
	Inside(path string) error
	// File makes private a file that is in a folder which need not be.
	File(path string) error
	// Loose reports a file or folder that others can read.
	Loose(path string) (bool, error)
}

// Windows is the Keeper of this system, or nil on one where Unix modes do its work. Only a test
// sets it.
var Windows = system()

// These are reasons to leave a file or folder as it is. None stops Rolecall from using it.
var (
	// ErrNoPermissions is a disk that keeps no access lists, such as most USB sticks.
	ErrNoPermissions = errors.New("the disk cannot limit who reads a file")
	// ErrNetwork is a network drive. Its server knows the Owner by an account that may not be the
	// one Windows has here, so a list that names this one could lock the Owner out.
	ErrNetwork = errors.New("it is on a network drive")
	// ErrOtherAccount is a file that is someone else's, whom a list for this account would lock out.
	ErrOtherAccount = errors.New("it belongs to another Windows account")
)

// CannotLimit reports an err that is about the disk, and so is not one to put right.
func CannotLimit(err error) bool {
	return errors.Is(err, ErrNoPermissions) || errors.Is(err, ErrNetwork)
}

// Note tells the Owner that what could not be made private because of err, or is "" without one.
// what starts a sentence, such as "This Workspace". The note names no file.
func Note(what string, err error) string {
	switch {
	case err == nil:
		return ""
	case errors.Is(err, ErrNoPermissions):
		return what + " is on a disk that cannot limit who reads it, such as a USB stick formatted as FAT or exFAT. Anyone who can use the disk can read it. To keep it private, move it to a disk formatted as NTFS."
	case errors.Is(err, ErrNetwork):
		return what + " is on a network drive, which decides for itself who can read it. Rolecall did not change that. Check who else can open the drive."
	case errors.Is(err, ErrOtherAccount):
		return what + " belongs to another Windows account, so Rolecall did not change who can read it. Use Rolecall from that account to make it private."
	}
	return fmt.Sprintf("%s could not be made private, so other Windows accounts on this computer may be able to read it: %s.", what, Reason(err))
}

// Reason is err without the path in it.
func Reason(err error) string {
	var at *os.PathError
	if errors.As(err, &at) {
		err = at.Err
	}
	return strings.TrimSuffix(err.Error(), ".")
}
