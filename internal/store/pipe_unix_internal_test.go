//go:build linux || darwin

package store

import "syscall"

// plantPipe puts a pipe where a file should be.
func plantPipe(path string) error { return syscall.Mkfifo(path, uint32(privateFileMode)) }
