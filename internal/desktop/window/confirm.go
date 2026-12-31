package window

import (
	"context"
	"errors"
	"fmt"
	"strings"
)

const (
	// questionCharacters is the most of a command one message shows, so a small screen never
	// cuts off its end.
	questionCharacters = 160
	// lineCharacters is where a message breaks a line, as a command may hold no spaces.
	lineCharacters = 32
)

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
// button. Cancelling or closing any message refuses.
func (w *Window) ConfirmEditor(ctx context.Context, command string) (bool, error) {
	questions, err := editorQuestions(command)
	if err != nil {
		return false, err
	}
	for _, q := range questions {
		if yes, err := w.confirm(ctx, q); err != nil || !yes {
			return false, err
		}
	}
	return true, nil
}
