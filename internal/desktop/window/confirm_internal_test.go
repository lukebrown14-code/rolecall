package window

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"
)

// The Owner sees every character of a long command, and can approve only at its end.
func TestEditorQuestionsShowTheWholeCommand(t *testing.T) {
	t.Parallel()
	for _, command := range []string{`"code"`, strings.Repeat("a", questionCharacters), `"code ` + strings.Repeat("x", 500) + ` --end"`} {
		questions, err := editorQuestions(command)
		if err != nil {
			t.Fatal(err)
		}
		var shown strings.Builder
		for i, q := range questions {
			last := i == len(questions)-1
			if (q.accept == "Approve") != last || strings.Contains(q.message, "Allow Rolecall to run") != last {
				t.Errorf("message %d of %d offers %q: %s", i+1, len(questions), q.accept, q.message)
			}
			for _, line := range strings.Split(q.detail, "\n") {
				if len(line) > lineCharacters {
					t.Errorf("line of %d characters: %q", len(line), line)
				}
				shown.WriteString(line)
			}
			if len(q.detail) > questionCharacters+questionCharacters/lineCharacters {
				t.Errorf("message %d shows %d characters", i+1, len(q.detail))
			}
		}
		if shown.String() != command {
			t.Errorf("shown %q\nwant  %q", shown.String(), command)
		}
	}
}

func TestEditorQuestionsRefuseUnquotedText(t *testing.T) {
	t.Parallel()
	for _, command := range []string{"", "code\n--wait", "code \u202e", "code\x1b", "code\x7f"} {
		if _, err := editorQuestions(command); err == nil {
			t.Errorf("showed %q", command)
		}
	}
}

// A click already on its way when a message appears does not accept it. Refusing always works.
func TestAQuickClickDoesNotAccept(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name    string
		yes     []bool
		after   []time.Duration
		want    bool
		showing int
	}{
		{"read first", []bool{true}, []time.Duration{answerAfter}, true, 1},
		{"too quick, then read", []bool{true, true}, []time.Duration{answerAfter - time.Millisecond, answerAfter}, true, 2},
		{"too quick, then refused", []bool{true, false}, []time.Duration{0, 0}, false, 2},
		{"refused at once", []bool{false}, []time.Duration{0}, false, 1},
	} {
		var clock time.Time
		shown := 0
		yes, err := answeredInView(func() (bool, error) {
			i := shown
			shown++
			clock = clock.Add(c.after[i])
			return c.yes[i], nil
		}, func() time.Time { return clock })
		if err != nil || yes != c.want || shown != c.showing {
			t.Errorf("%s: %t after %d showings (%v), want %t after %d", c.name, yes, shown, err, c.want, c.showing)
		}
	}
}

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
