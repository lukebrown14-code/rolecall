//go:build !linux

package main

import (
	"fmt"
	"os"
)

// oldInstallCommand has nothing to do here: only Linux had a home-folder install that a system
// package replaces.
func oldInstallCommand([]string) int {
	fmt.Fprintln(os.Stderr, "`rolecall old-install` is only for Linux")
	return usageErrorExitCode
}
