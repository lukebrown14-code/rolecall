//go:build linux

package oldinstall

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// The fixed rule must hold every file that a release stages, or an update would keep it and say
// that it is not Rolecall's.
func TestEveryStagedFileIsEligible(t *testing.T) {
	const root = "../.."
	patterns, err := os.ReadFile(filepath.Join(root, "packaging", "plugin-files.txt"))
	if err != nil {
		t.Fatal(err)
	}
	staged := []string{program, "LICENSE", "README.md", appID + ".desktop", appID + ".svg", listName, manifestName}
	for _, line := range strings.Split(string(patterns), "\n") {
		if line = strings.TrimSpace(line); line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		folder, all := strings.CutSuffix(line, "/**")
		if !all {
			staged = append(staged, line)
			continue
		}
		before := len(staged)
		err := filepath.WalkDir(filepath.Join(root, folder), func(path string, entry fs.DirEntry, err error) error {
			if err == nil && entry.IsDir() && entry.Name() == "__pycache__" {
				return filepath.SkipDir
			}
			if err == nil && !entry.IsDir() {
				staged = append(staged, filepath.ToSlash(strings.TrimPrefix(path, root+string(filepath.Separator))))
			}
			return err
		})
		if err != nil || len(staged) == before {
			t.Fatalf("no files for %s: %v", line, err)
		}
	}
	for _, path := range staged {
		if !eligible(path) {
			t.Errorf("a release holds %s, which would never be removed", path)
		}
	}
}
