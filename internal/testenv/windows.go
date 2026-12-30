package testenv

import (
	"runtime"
	"testing"
)

// HomeEnv makes dir the home folder of a child process. Windows reads USERPROFILE, not HOME.
func HomeEnv(dir string) []string { return []string{"HOME=" + dir, "USERPROFILE=" + dir} }

// SetHome makes dir the home folder for the length of the test.
func SetHome(t testing.TB, dir string) {
	t.Helper()
	t.Setenv("HOME", dir)
	t.Setenv("USERPROFILE", dir)
}

// Exe is the file name of a program that go build writes: Windows runs only one that
// ends in .exe.
func Exe(name string) string {
	if runtime.GOOS == "windows" {
		return name + ".exe"
	}
	return name
}
