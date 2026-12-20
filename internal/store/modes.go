package store

import "os"

// Workspace files and folders are private to the Owner.
const (
	privateDirMode  os.FileMode = 0o700
	privateFileMode os.FileMode = 0o600
	// othersBits are the group and other permission bits: none of them belong on a
	// Workspace file, whatever umask the program that wrote it ran under.
	othersBits os.FileMode = 0o077
)
