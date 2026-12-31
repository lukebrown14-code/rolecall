//go:build windows

package pipe

import "testing"

func TestRevealWithNoPathsReturnsAnError(t *testing.T) {
	if err := (&Pipe{}).Reveal(); err == nil {
		t.Fatal("Reveal() succeeded without paths")
	}
}
