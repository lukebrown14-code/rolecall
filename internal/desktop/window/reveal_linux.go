//go:build linux

package window

import (
	"fmt"

	"github.com/lukebrown14-code/rolecall/internal/process"
	"github.com/lukebrown14-code/rolecall/internal/reveal"
	"github.com/lukebrown14-code/rolecall/internal/tracker"
)

func FileURI(path string) (string, error)      { return reveal.FileURI(path) }
func RevealFolder(path string) (string, error) { return reveal.RevealFolder(path) }
func ShowItemsArgs(uris []string) []string     { return reveal.ShowItemsArgs(uris) }
func RevealPaths(paths ...string) error        { return reveal.RevealPaths(paths...) }

// openWithDesktop opens a folder, web address or mailto link in the Owner's own program for
// it, with the opener tracker.Open picks: on WSL that is Windows' own when no other is
// installed.
func openWithDesktop(target string) error {
	open := tracker.Open(target, false)
	if !process.OnPath(open.Name) {
		return fmt.Errorf("cannot open %s: %s is not installed", target, open.Name)
	}
	return process.Start(open.Cmd())
}
