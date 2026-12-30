package pipe

import (
	"os"
	"path/filepath"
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
	for _, paths := range [][]string{
		nil,
		{filepath.Join(dir, "missing.pdf")},
		{dir},
		{"relative.pdf"},
		{file + "\n"},
	} {
		if err := validateRevealPaths(paths); err == nil {
			t.Errorf("validateRevealPaths(%q) succeeded, want refusal", paths)
		}
	}
}
