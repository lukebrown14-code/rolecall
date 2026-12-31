package config

import (
	"os"
	"path/filepath"
)

// ClaimUpdateNotice records a single delivery in the machine's Settings directory.
// Creating the receipt exclusively lets separate Rolecall processes share it.
func ClaimUpdateNotice(settings, receipt string) bool {
	if settings == "" || !filepath.IsLocal(receipt) || filepath.Base(receipt) != receipt {
		return false
	}
	dir := filepath.Join(filepath.Dir(settings), "update-notices")
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return false
	}
	file, err := os.OpenFile(filepath.Join(dir, receipt), os.O_WRONLY|os.O_CREATE|os.O_EXCL, fileMode)
	if err != nil {
		return false
	}
	return file.Close() == nil
}
