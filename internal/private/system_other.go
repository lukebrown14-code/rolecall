//go:build !windows

package private

import (
	"errors"
	"fmt"
	"os"
	"syscall"
)

func system() Keeper { return nil }

// Fingerprint tells the file or folder at path from any other that has had its name, and changes
// with who may use it. A link at path is not followed.
func Fingerprint(path string) (string, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return "", err
	}
	stat, ok := info.Sys().(*syscall.Stat_t)
	if !ok {
		return "", errors.New("the file has no identity")
	}
	return fmt.Sprintf("%d:%d:%o:%d:%d", stat.Dev, stat.Ino, stat.Mode, stat.Uid, stat.Gid), nil
}

// OpenFolder opens the folder at path to list it. A link at path is not followed: it is an error.
func OpenFolder(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_RDONLY|syscall.O_DIRECTORY|syscall.O_NOFOLLOW, 0)
}
