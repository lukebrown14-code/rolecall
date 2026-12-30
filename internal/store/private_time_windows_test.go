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
	// CI took 55µs each, which is 2.2 s for 10,000 Applications. The rest is for a busy runner.
	const applications, perFile = 1000, 250 * time.Microsecond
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
	if again > looked*perFile {
		t.Errorf("too slow: %s", said)
	}
}
