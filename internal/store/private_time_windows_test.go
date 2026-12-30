package store

import (
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Each open looks at every file that Rolecall keeps, so it has to be quick when all is right already.
func TestWindowsOpeningLooksAtEachFileQuickly(t *testing.T) {
	const applications, perFile = 1000, 100 * time.Microsecond
	s, err := openFolder(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := range applications {
		dir := filepath.Join(s.root, jobsSegment, "SWE", fmt.Sprintf("role-%d", i))
		if err := os.MkdirAll(dir, privateDirMode); err != nil {
			t.Fatal(err)
		}
		for _, name := range []string{jdFile, resumeFile, coverLetterFile} {
			if err := os.WriteFile(filepath.Join(dir, name), []byte("fictional"), privateFileMode); err != nil {
				t.Fatal(err)
			}
		}
	}
	const looked = applications*4 + 3
	start := time.Now()
	s.keepPrivate()
	first := time.Since(start)
	start = time.Now()
	s.keepPrivate()
	again := time.Since(start)
	said := fmt.Sprintf("%d files and folders: %v to make them private, %v (%v each) once they are", looked, first, again, again/looked)
	t.Log(said)
	if path := os.Getenv("GITHUB_STEP_SUMMARY"); path != "" { // go test shows a passing test's log only with -v
		if f, err := os.OpenFile(path, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
			_, _ = fmt.Fprintln(f, said)
			_ = f.Close()
		}
	}
	if again > looked*perFile {
		t.Errorf("too slow for a Workspace with 10,000 Applications: %s", said)
	}
}
