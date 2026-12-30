//go:build !linux && !darwin

package store

import "errors"

// plantPipe cannot make a pipe in a folder on this system.
func plantPipe(string) error { return errors.ErrUnsupported }
