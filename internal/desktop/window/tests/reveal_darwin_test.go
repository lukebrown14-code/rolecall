//go:build darwin

package window_test

import (
	"errors"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/desktop/window"
)

func TestRevealArgsSelectsAbsolutePathsInFinder(t *testing.T) {
	got, err := window.RevealArgs([]string{"/tmp/My Downloads/Sam #1.pdf", "  ", "-rf.pdf"})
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
		if _, err := window.RevealArgs(paths); !errors.Is(err, window.ErrNoRevealPaths) {
			t.Errorf("RevealArgs(%q) error = %v, want ErrNoRevealPaths", paths, err)
		}
	}
}
