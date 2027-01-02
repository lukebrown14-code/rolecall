//go:build linux

package main

import (
	"fmt"
	"os"

	"github.com/lukebrown14-code/rolecall/internal/oldinstall"
)

// oldInstallCommand is `rolecall old-install`, which scripts/install.sh runs. It returns the exit
// status.
func oldInstallCommand(args []string) int {
	executable, err := os.Executable()
	if err != nil {
		fmt.Fprintln(os.Stderr, "Nothing was removed:", err)
		return 1
	}
	return oldinstall.Command(args, oldinstall.Env{
		Executable: executable, Getenv: os.Getenv, UID: os.Geteuid(), Root: "/", MountInfo: "/proc/self/mountinfo", Out: os.Stdout, Err: os.Stderr,
	})
}
