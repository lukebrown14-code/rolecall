package config

import (
	"errors"
	"path/filepath"

	"github.com/lukebrown14-code/rolecall/internal/private"
)

// ClaimUpdateNotice records a single delivery in the machine's Settings directory.
// Creating the receipt exclusively lets separate Rolecall processes share it.
func ClaimUpdateNotice(settings, receipt string) bool {
	if settings == "" || !filepath.IsLocal(receipt) || filepath.Base(receipt) != receipt {
		return false
	}
	return MakeReceipt(filepath.Join(filepath.Dir(settings), "update-notices", receipt)) == nil
}

// MakeReceipt makes the empty file at path, in a folder beside Settings, or fails if it is there. Why
// others may read it is left out: its name is that of a public release, or a hash.
func MakeReceipt(path string) error {
	dir := filepath.Dir(path)
	if err := errors.Join(makeDir(filepath.Dir(dir)), makeDir(dir)); err != nil {
		return err
	}
	file, _, err := private.CreateFile(path)
	if err != nil {
		return err
	}
	return file.Close()
}
