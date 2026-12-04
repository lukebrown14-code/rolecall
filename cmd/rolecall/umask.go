//go:build unix

package main

import "syscall"

// privateUmask keeps group and other bits off everything this process creates and
// everything it starts: git, the Editor, the build and a Harness launched from the
// TUI. The Workspace holds personal data, so nothing in it should start out readable
// by other users, whatever umask the login shell set.
const privateUmask = 0o077

func restrictUmask() { syscall.Umask(privateUmask) }
