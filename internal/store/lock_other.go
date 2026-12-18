//go:build !linux && !darwin

package store

import "os"

// Rolecall is released for Linux and macOS only. Elsewhere it builds, without the lock.
const openOwn = 0

func tryLock(*os.File) error { return errNoLocks }

func unlock(*os.File) error { return nil }
