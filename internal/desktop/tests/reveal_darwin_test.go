//go:build darwin

package desktop_test

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/desktop"
)

func TestRevealArgsSelectsAbsolutePathsInFinder(t *testing.T) {
	got, err := desktop.RevealArgs([]string{"/tmp/My Downloads/Sam #1.pdf", "  ", "-rf.pdf"})
	if err != nil {
		t.Fatal(err)
	}
	relative, err := filepath.Abs("-rf.pdf")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"-R", "/tmp/My Downloads/Sam #1.pdf", relative}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("RevealArgs = %q, want %q", got, want)
	}
}

func TestRevealArgsNeedsAPath(t *testing.T) {
	for _, paths := range [][]string{nil, {""}, {"  "}} {
		if _, err := desktop.RevealArgs(paths); !errors.Is(err, desktop.ErrNoRevealPaths) {
			t.Errorf("RevealArgs(%q) error = %v, want ErrNoRevealPaths", paths, err)
		}
	}
}
