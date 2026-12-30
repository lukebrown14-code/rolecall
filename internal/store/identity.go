package store

import "os"

// identify is os.Lstat with the file's identity read now, so that os.SameFile still knows
// it after its name points at another file. A delete that depends on an identity is stopped
// by the error. A test makes it fail.
var identify = lstatIdentity

// pinned reads the identity of info now, for a caller that only compares and never deletes.
// Windows otherwise reads it, by path, at the first os.SameFile, and finds whatever holds
// the name by then.
func pinned(info os.FileInfo) os.FileInfo {
	_ = os.SameFile(info, info)
	return info
}
