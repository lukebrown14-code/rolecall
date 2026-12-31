//go:build darwin

package window

import "github.com/lukebrown14-code/rolecall/internal/reveal"

func RevealArgs(paths []string) ([]string, error) { return reveal.RevealArgs(paths) }
func RevealPaths(paths ...string) error           { return reveal.RevealPaths(paths...) }
