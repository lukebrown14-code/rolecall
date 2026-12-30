//go:build !windows

package process

import "os/exec"

// LookPath finds an executable without launching it.
func LookPath(name string) (string, error) { return exec.LookPath(name) }

func commandPath(name string) (string, error) { return name, nil }

func background(*exec.Cmd) {}
