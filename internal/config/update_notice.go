package config

import (
	"path/filepath"

	"github.com/lukebrown14-code/rolecall/internal/private"
)

// ClaimUpdateNotice records a single delivery in the machine's Settings directory.
// Creating the receipt exclusively lets separate Rolecall processes share it.
func ClaimUpdateNotice(settings, receipt string) bool {
	if settings == "" || !filepath.IsLocal(receipt) || filepath.Base(receipt) != receipt {
		return false
	}
	dir := filepath.Join(filepath.Dir(settings), "update-notices")
	if makeDir(filepath.Dir(settings)) != nil || makeDir(dir) != nil {
		return false
	}
	// Why others may read it is left out: it is empty, and its name is that of a public release.
	file, _, err := private.CreateFile(filepath.Join(dir, receipt))
	if err != nil {
		return false
	}
	return file.Close() == nil
}
