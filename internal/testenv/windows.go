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

// NoPrivateFiles is why a check of Unix permissions is skipped on Windows.
const NoPrivateFiles = "Windows ignores Unix permissions; the tests of its access lists are named TestWindows"

// NeedsPrivateFiles skips a test of who may read a file where Windows would answer wrongly.
func NeedsPrivateFiles(t testing.TB) { SkipOnWindows(t, NoPrivateFiles) }

// PrivateFiles runs check, which asserts Unix permissions, as a subtest of its own, so the
// rest of the test still runs on Windows and the report says what did not.
func PrivateFiles(t *testing.T, check func(t *testing.T)) {
	t.Helper()
	t.Run("private files", func(t *testing.T) {
		NeedsPrivateFiles(t)
		check(t)
	})
}

// SkipOnWindows skips the test on Windows, saying why.
func SkipOnWindows(t testing.TB, why string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip(why)
	}
}
