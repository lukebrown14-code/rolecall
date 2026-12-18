//go:build darwin

package desktop

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/lukebrown14-code/rolecall/internal/process"
)

const (
	// openProgram is macOS's open(1), which reveals files in Finder (-R) and opens URLs.
	openProgram = "open"

	// revealTimeout bounds `open -R`, which returns once Finder has the request.
	revealTimeout = 5 * time.Second
)

// RevealArgs is the open(1) argument vector that selects paths in Finder. Paths are made
// absolute, so none can be read as an option.
func RevealArgs(paths []string) ([]string, error) {
	args := []string{"-R"}
	for _, p := range paths {
		trimmed := strings.TrimSpace(p)
		if trimmed == "" {
			continue
		}
		abs, err := filepath.Abs(trimmed)
		if err != nil {
			return nil, fmt.Errorf("resolve reveal path: %w", err)
		}
		args = append(args, abs)
	}
	if len(args) == 1 {
		return nil, ErrNoRevealPaths
	}
	return args, nil
}

// RevealPaths selects one or more local files in Finder with `open -R`.
func RevealPaths(paths ...string) error {
	args, err := RevealArgs(paths)
	if err != nil {
		return err
	}
	res := process.Capture(context.Background(), revealTimeout, process.Job{Name: openProgram, Args: args})
	if res.Err != nil {
		if msg := strings.TrimSpace(res.Stderr); msg != "" {
			return fmt.Errorf("reveal in Finder: %s", msg)
		}
		return fmt.Errorf("reveal in Finder: %w", res.Err)
	}
	return nil
}
