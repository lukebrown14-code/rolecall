package testenv

import (
	"os"
	"sync"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/private"
)

// Keeper stands in for Windows's access lists, so a test on any system sees what Rolecall does with
// them. It changes no permissions.
type Keeper struct {
	// Err answers every Folder and File, and InsideErr every Inside.
	Err, InsideErr error
	// Closed are the accounts that Folder and Inside say they shut out.
	Closed []string

	mu sync.Mutex
	// Folders, Files and Insides are the paths asked for, in order. Filled are the folders that
	// Rolecall had put something in before it asked for them as its own new ones.
	Folders, Files, Insides, Filled []string
}

// UseKeeper has Rolecall use k until the test ends. The test must not be parallel.
func UseKeeper(t testing.TB, k *Keeper) *Keeper {
	was := private.Windows
	private.Windows = k
	t.Cleanup(func() { private.Windows = was })
	return k
}

// Folder is private.Keeper's.
func (k *Keeper) Folder(path string, made bool) ([]string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.Folders = append(k.Folders, path)
	if entries, err := os.ReadDir(path); made && (err != nil || len(entries) > 0) {
		k.Filled = append(k.Filled, path)
	}
	return k.Closed, k.Err
}

// Inside is private.Keeper's.
func (k *Keeper) Inside(path string) ([]string, error) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.Insides = append(k.Insides, path)
	return k.Closed, k.InsideErr
}

// File is private.Keeper's.
func (k *Keeper) File(path string, _ bool) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.Files = append(k.Files, path)
	return k.Err
}

// Loose is private.Keeper's. Everything is loose, but for what Err says of the disk.
func (k *Keeper) Loose(string) (bool, error) { return true, k.Err }
