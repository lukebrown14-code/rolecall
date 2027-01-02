package window

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync/atomic"
	"time"
)

const (
	// questionCharacters is the most of a command one message shows, so a small screen never
	// cuts off its end.
	questionCharacters = 160
	// lineCharacters is where a message breaks a line, as a command may hold no spaces.
	lineCharacters = 32
	// answerAfter is how long a message must be up before it can be accepted, as a page can
	// time it so that a click meant for something else lands on it.
	answerAfter = time.Second
)

// asking is set while an Editor question is up. The process has one window.
var asking atomic.Bool

var errQuestionOpen = errors.New("answer the Editor question first")

// holdQuestion marks an Editor question as up until the returned function is called. No
// folder dialog, file chooser, browser or file manager opens meanwhile: closing it would
// uncover a message already old enough to accept.
func holdQuestion() func() {
	asking.Store(true)
	return func() { asking.Store(false) }
}

// navigationDuring is ClassifyNavigation, except that no link leaves the app while an Editor
// question is up: the browser would cover it.
func navigationDuring(origin, target string) NavigationAction {
	action := ClassifyNavigation(origin, target)
	if action == NavigationOpenExternal && asking.Load() {
		return NavigationBlock
	}
	return action
}

// answeredInView asks until the answer is a refusal, or an acceptance of a message that was
// up for answerAfter. A quicker acceptance asks the same thing again.
func answeredInView(ask func() (bool, error), now func() time.Time) (bool, error) {
	for {
		shown := now()
		yes, err := ask()
		if err != nil || !yes {
			return false, err
		}
		if now().Sub(shown) >= answerAfter {
			return true, nil
		}
	}
}

// question is one native message with two buttons: Cancel, the default, and accept.
type question struct {
	message, detail, accept string
}

// editorQuestions splits a quoted Editor command into the messages that show all of it, in
// order. Only the last one offers to approve it.
func editorQuestions(command string) ([]question, error) {
	if command == "" || strings.ContainsFunc(command, func(r rune) bool { return r < ' ' || r > '~' }) {
		return nil, errors.New("cannot show this Editor command")
	}
	parts := chunks(command, questionCharacters)
	questions := make([]question, len(parts))
	for i, part := range parts {
		q := question{message: "Review the entire command before approving.", accept: "Next"}
		if i == len(parts)-1 {
			q = question{message: "Allow Rolecall to run this command until it changes?", accept: "Approve"}
		}
		q.message = fmt.Sprintf("Editor command (%d of %d, escaped)\n%s", i+1, len(parts), q.message)
		q.detail = strings.Join(chunks(part, lineCharacters), "\n")
		questions[i] = q
	}
	return questions, nil
}

// chunks cuts ASCII text into pieces of at most size characters.
func chunks(text string, size int) []string {
	var out []string
	for len(text) > size {
		out = append(out, text[:size])
		text = text[size:]
	}
	return append(out, text)
}

// ConfirmEditor shows the Owner the whole Editor command, quoted by config.EditorPrompt, in
// native messages over the window, and reports whether they approved it. Cancel is the default
// button. Cancelling or closing any message refuses. An acceptance counts only once its
// message has been up for a second.
func (w *Window) ConfirmEditor(ctx context.Context, command string) (bool, error) {
	questions, err := editorQuestions(command)
	if err != nil {
		return false, err
	}
	defer holdQuestion()()
	for _, q := range questions {
		ask := func() (bool, error) { return w.confirm(ctx, q) }
		if yes, err := answeredInView(ask, time.Now); err != nil || !yes {
			return false, err
		}
	}
	return true, nil
}
