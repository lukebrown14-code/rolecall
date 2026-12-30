package screens

import (
	"io/fs"
	"testing"
)

// The app must carry the Release notes itself, so they can be read offline.
func TestAppShipsReleaseNotes(t *testing.T) {
	notes, err := fs.ReadFile(templateFiles, "releasenotes/1.0.0.md")
	if err != nil || len(notes) == 0 {
		t.Fatalf("1.0.0 Release notes are not in the program: %d bytes, %v", len(notes), err)
	}
}
