//go:build !windows

package main

import (
	"context"
	"errors"
)

func windowsReminder(context.Context, string) error {
	return errors.New("Windows reminders unavailable on this system")
}
