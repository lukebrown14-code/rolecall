//go:build !windows

package store

import "os"

// Unix takes a file's identity with the rest of what it says about it.
func lstatIdentity(path string) (os.FileInfo, error) { return os.Lstat(path) }
