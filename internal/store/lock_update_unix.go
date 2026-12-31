//go:build linux || darwin

package store

import (
	"errors"
	"os"
	"syscall"
)

func lockUpdateUse(file *os.File, updating bool) error {
	mode := syscall.LOCK_SH
	if updating {
		mode = syscall.LOCK_EX
	}
	for {
		err := syscall.Flock(int(file.Fd()), mode|syscall.LOCK_NB)
		switch {
		case errors.Is(err, syscall.EINTR):
			continue
		case errors.Is(err, syscall.EWOULDBLOCK):
			return ErrUpdateInUse
		default:
			return err
		}
	}
}
