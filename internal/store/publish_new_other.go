//go:build !linux && !darwin && !windows

package store

// renameNew has no such operation to use here.
func renameNew(string, string) error { return errNoRenameNew }

func swapNames(string, string) error { return errNoSwap }
