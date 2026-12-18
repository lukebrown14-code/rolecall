//go:build !linux && !nogui

package desktop

import "context"

// Run returns ErrUnsupported on platforms that do not yet have a native window shell.
func Run(_ context.Context, opts Options) error {
	if _, _, err := normalizeOptions(opts); err != nil {
		return err
	}
	return ErrUnsupported
}
