//go:build !windows

package store

import "golang.org/x/sys/unix"

// changeTime is when the file at path, or anything a stat says of it, was last changed. Unlike
// the modification time, no program can set it. known is false when the system does not say.
func changeTime(path string) (at int64, known bool) {
	var stat unix.Stat_t
	if err := unix.Lstat(path, &stat); err != nil {
		return 0, false
	}
	return stat.Ctim.Nano(), true
}
