// Package reveal selects saved files in the user's file manager.
package reveal

import "errors"

// ErrNoPaths is returned when no file paths are supplied.
var ErrNoPaths = errors.New("desktop: no paths to reveal")
