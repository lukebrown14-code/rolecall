package documents

import (
	"errors"
	"strings"
	"testing"

	"github.com/lukebrown14-code/rolecall/internal/store"
)

// A build that replaced the Resume PDF and not the Cover letter's says so.
func TestAHalfPublishedBuildSaysWhatWasReplaced(t *testing.T) {
	t.Parallel()
	failed := errors.New("injected I/O error")
	err := pdfPublishError(failed, true)
	if !strings.Contains(err.Error(), "the Resume PDF was replaced") || !strings.Contains(err.Error(), "Build again") || store.Made(err) {
		t.Errorf("a half published build gave %v", err)
	}
	if err := pdfPublishError(failed, false); !errors.Is(err, failed) {
		t.Errorf("a build that published nothing gave %v", err)
	}
}
