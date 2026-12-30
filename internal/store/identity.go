package store

import "os"

// pinned returns info with the file's identity read now. Windows otherwise reads it, by
// path, at the first os.SameFile, and so finds whatever holds the name by then: a file
// that replaced this one would pass for it, and be deleted as the old one.
func pinned(info os.FileInfo) os.FileInfo {
	_ = os.SameFile(info, info)
	return info
}
