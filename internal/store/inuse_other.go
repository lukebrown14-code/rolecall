//go:build !windows

package store

// whileInUse runs op once: elsewhere an open file can be renamed over and removed.
func whileInUse(op func() error) error { return op() }
