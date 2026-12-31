package pipe

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRevealPathsAreAbsoluteRegularFilesWithoutControlCharacters(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "file.pdf")
	if err := os.WriteFile(file, []byte("fictional"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := validateRevealPaths([]string{file}); err != nil {
		t.Fatalf("valid file: %v", err)
	}
	controlFile := filepath.Join(dir, "valid\nname.pdf")
	// Windows cannot hold such a name, so there the path is refused without a file.
	if err := os.WriteFile(controlFile, []byte("fictional"), 0o600); err != nil && runtime.GOOS != "windows" {
		t.Fatal(err)
	}
	if err := validateRevealPaths([]string{controlFile}); err == nil || err.Error() != "invalid reveal path" {
		t.Fatalf("path with a newline: %v, want refused as invalid", err)
	}
	for _, paths := range [][]string{
		nil,
		{filepath.Join(dir, "missing.pdf")},
		{dir},
		{"relative.pdf"},
	} {
		if err := validateRevealPaths(paths); err == nil {
			t.Errorf("validateRevealPaths(%q) succeeded, want refusal", paths)
		}
	}
}

func TestRevealPathValidationPreservesShellSpecialAndUnicodeNames(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "space , quote ' 中文 "+strings.Repeat("long", 35)+".pdf")
	if err := os.WriteFile(file, []byte("fictional"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := validateRevealPaths([]string{file}); err != nil {
		t.Fatalf("valid filename with shell punctuation and Unicode: %v", err)
	}
}
