package testenv

import (
	"cmp"
	"os"
	"sync"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/private"
)

// Keeper stands in for Windows's access lists, so a test on any system sees what Rolecall does with
// them. It changes no permissions.
type Keeper struct {
	// Err answers every Folder and File, and InsideErr every Inside. NewErr, or else Err, is why
	// what is new is exposed.
	Err, InsideErr, NewErr error
	// Before, when it is set, runs before each Folder.
	Before func(path string)
	// Refuse, when it is set, is why Inside refuses a path, or nil.
	Refuse func(path string) error
	// Tight has Loose say that nobody else can read a path.
	Tight bool
	// Closed are the accounts that Folder and Inside say they shut out.
	Closed []string

	mu sync.Mutex
	// Folders, Files and Insides are the paths asked for, in order, NewFolders and NewFiles those
	// made, and Looked those that Loose was asked about.
	Folders, Files, Insides, NewFolders, NewFiles, Looked []string
}

// UseKeeper has Rolecall use k until the test ends. The test must not be parallel.
func UseKeeper(t testing.TB, k *Keeper) *Keeper {
	was := private.Windows
	private.Windows = k
	t.Cleanup(func() { private.Windows = was })
	return k
}

// Folder is private.Keeper's.
func (k *Keeper) Folder(path string) ([]string, error) {
	if k.Before != nil {
		k.Before(path)
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	k.Folders = append(k.Folders, path)
	return k.Closed, k.Err
}

// Inside is private.Keeper's.
func (k *Keeper) Inside(path string) ([]string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.Insides = append(k.Insides, path)
	if k.Refuse != nil {
		if err := k.Refuse(path); err != nil {
			return nil, err
		}
	}
	return k.Closed, k.InsideErr
}

// File is private.Keeper's.
func (k *Keeper) File(path string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.Files = append(k.Files, path)
	return k.Err
}

// NewFile is private.Keeper's.
func (k *Keeper) NewFile(path string) (f *os.File, exposed, err error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.NewFiles = append(k.NewFiles, path)
	f, err = os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0o600)
	return f, cmp.Or(k.NewErr, k.Err), err
}

// NewFolder is private.Keeper's.
func (k *Keeper) NewFolder(path string) (exposed, err error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.NewFolders = append(k.NewFolders, path)
	return cmp.Or(k.NewErr, k.Err), os.Mkdir(path, 0o700)
}

// Loose is private.Keeper's. Everything is loose unless Tight is set, but for what Err says of the disk.
func (k *Keeper) Loose(path string) (bool, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.Looked = append(k.Looked, path)
	return !k.Tight, k.Err
}
