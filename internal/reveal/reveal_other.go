//go:build !linux && !darwin && !windows

package reveal

import "errors"

// ErrUnsupported reports that this platform has no file manager integration.
var ErrUnsupported = errors.New("file reveal is not available on this platform")

func RevealPaths(...string) error { return ErrUnsupported }
