//go:build (linux || darwin) && !nogui

package window

import (
	"errors"
	"slices"
	"testing"
)

// No folder dialog opens while an Editor question is up, so none can be closed to uncover it.
func TestNoFolderDialogOverAnEditorQuestion(t *testing.T) {
	// Not parallel: it holds the process-wide question.
	w := New()
	var during []error
	done := holdQuestion()
	_, _, err := w.PickFolder(t.Context(), "Pick", "")
	during = append(during, err)
	done()
	_, _, err = w.PickFolder(t.Context(), "Pick", "")
	during = append(during, err)
	if !slices.Equal([]bool{during[0] == errQuestionOpen, during[1] == errQuestionOpen}, []bool{true, false}) {
		t.Errorf("folder dialogs during and after a question: %v", during)
	}
}

// Nothing of the page's opens another window over an Editor question, as closing it would
// uncover a message already old enough to accept.
func TestNoOtherWindowOverAnEditorQuestion(t *testing.T) {
	// Not parallel: it holds the process-wide question.
	const origin, outside = "http://127.0.0.1:4321", "https://jobs.example.com/ad"
	done := holdQuestion()
	defer done()
	if got := navigationDuring(origin, outside); got != NavigationBlock {
		t.Errorf("an outside link during a question: %d", got)
	}
	if got := navigationDuring(origin, origin+"/settings"); got != NavigationAllow {
		t.Errorf("the app's own page during a question: %d", got)
	}
	w := New()
	if err := w.OpenExternal(outside); !errors.Is(err, errQuestionOpen) {
		t.Errorf("opening a link during a question: %v", err)
	}
	if err := w.Reveal("fictional.pdf"); !errors.Is(err, errQuestionOpen) {
		t.Errorf("showing a file during a question: %v", err)
	}
	done()
	if got := navigationDuring(origin, outside); got != NavigationOpenExternal {
		t.Errorf("an outside link after a question: %d", got)
	}
}
