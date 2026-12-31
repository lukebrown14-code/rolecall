//go:build !linux && !darwin && !windows

package store

import "os"

// Rolecall is released for Linux, macOS and Windows only. Elsewhere it builds, without the lock.
const openOwn = 0

func tryLock(*os.File) error { return errNoLocks }

func unlock(*os.File) error { return nil }

func openPlace(*os.File) (try func() error, leave func()) {
	return func() error { return nil }, func() {}
}

func openElsewhere(error) bool { return false }
