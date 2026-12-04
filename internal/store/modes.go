package store

import "os"

// File modes the store uses. Private is Owner-only; shared is world-readable.
const (
	privateDirMode  os.FileMode = 0o700
	privateFileMode os.FileMode = 0o600
	sharedDirMode   os.FileMode = 0o755
	sharedFileMode  os.FileMode = 0o644
	// othersBits are the group and other permission bits: none of them belong on a
	// Workspace file, whatever umask the program that wrote it ran under.
	othersBits os.FileMode = 0o077
)
