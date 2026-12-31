//go:build !linux && !darwin && !windows

package store

import (
	"errors"
	"os"
)

func lockUpdateUse(_ *os.File, updating bool) error {
	if updating {
		return errors.ErrUnsupported
	}
	return nil
}
