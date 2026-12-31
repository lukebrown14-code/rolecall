//go:build !windows

package private

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

func system() Keeper { return nil }

// Identity tells the file or folder at path from any other that has had its name. A link at path is
// not followed.
func Identity(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "", errors.New("the file has no identity")
	}
	return fmt.Sprintf("%d:%d", stat.Dev, stat.Ino), nil
}
